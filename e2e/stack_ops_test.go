//go:build e2e

package e2e

import (
	"archive/tar"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	ck "github.com/aptstacks/containerkit"
)

func TestStackOperations(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	proj := ck.NewProject(unique("ckops")).
		Service(ck.NewContainer("web").
			Image(busybox).
			Command("sh", "-c", "echo hi > /srv/index.html; exec httpd -f -p 80 -h /srv").
			Port(0, 80).
			Volume("srv", "/srv")).
		Service(ck.NewContainer("worker").
			Image(alpine).
			Command("sleep", "300")).
		Service(ck.NewContainer("job").
			Image(alpine).
			Command("sh", "-c", "sleep 1; exit 5").
			Profiles("batch"))
	stack, err := cli.Stacks().Bind(proj)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stack.Down(context.Background(), ck.StackDownOptions{RemoveVolumes: true}) })

	// Create makes containers without starting them.
	if err := stack.Create(ctx, ck.StackCreateOptions{}); err != nil {
		t.Fatal(err)
	}
	all, err := stack.Ps(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	running, _ := stack.Ps(ctx, false)
	if len(all) != 2 || len(running) != 0 {
		t.Fatalf("after create: %d containers, %d running", len(all), len(running))
	}
	if err := stack.Start(ctx); err != nil {
		t.Fatal(err)
	}

	t.Run("events", func(t *testing.T) {
		ectx, cancel := context.WithCancel(ctx)
		var mu sync.Mutex
		var seen []ck.StackEvent
		done := make(chan error, 1)
		go func() {
			done <- stack.Events(ectx, ck.StackEventsOptions{Services: []string{"worker"}, Consumer: func(e ck.StackEvent) error {
				mu.Lock()
				seen = append(seen, e)
				mu.Unlock()
				return nil
			}})
		}()
		time.Sleep(500 * time.Millisecond)
		if err := stack.Restart(ctx, "worker"); err != nil {
			t.Fatal(err)
		}
		waitFor(t, 15*time.Second, "worker restart event", func() (bool, error) {
			mu.Lock()
			defer mu.Unlock()
			for _, e := range seen {
				if e.Service == "worker" && (e.Status == "restart" || e.Status == "start") {
					return true, nil
				}
			}
			return false, nil
		})
		cancel()
		<-done
	})

	t.Run("top images volumes", func(t *testing.T) {
		top, err := stack.Top(ctx, "worker")
		if err != nil {
			t.Fatal(err)
		}
		if len(top) != 1 || !strings.Contains(strings.Join(top[0].Processes[0], " "), "sleep") {
			t.Fatalf("top: %+v", top)
		}
		imgs, err := stack.Images(ctx)
		if err != nil {
			t.Fatal(err)
		}
		repos := map[string]bool{}
		for _, im := range imgs {
			repos[im.Repository+":"+im.Tag] = true
		}
		if !repos[alpine] || !repos[busybox] {
			t.Fatalf("images: %v", repos)
		}
		vols, err := stack.Volumes(ctx, "web")
		if err != nil {
			t.Fatal(err)
		}
		if len(vols) != 1 || !strings.HasSuffix(vols[0].Name, "_srv") {
			t.Fatalf("volumes: %+v", vols)
		}
		if _, _, err := stack.Port(ctx, "worker", 80, ck.StackPortOptions{}); !ck.IsNotFoundError(err) {
			t.Fatalf("unpublished port: want not found, got %v", err)
		}
	})

	t.Run("exec and run", func(t *testing.T) {
		code, err := stack.Exec(ctx, ck.StackRunOptions{Service: "worker", Command: []string{"sh", "-c", "exit 3"}, Index: 1})
		if code != 3 {
			t.Fatalf("exec exit %d (%v)", code, err)
		}
		code, err = stack.Run(ctx, ck.StackRunOptions{Service: "worker", Command: []string{"sh", "-c", "exit 4"}, AutoRemove: true})
		if code != 4 {
			t.Fatalf("run exit %d (%v)", code, err)
		}
	})

	t.Run("copy export commit", func(t *testing.T) {
		dir := t.TempDir()
		if err := stack.Copy(ctx, ck.StackCopyOptions{Source: "web:/srv/index.html", Destination: dir}); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(dir, "index.html"))
		if err != nil || string(b) != "hi\n" {
			t.Fatalf("copied %q %v", b, err)
		}
		os.WriteFile(filepath.Join(dir, "up.txt"), []byte("uploaded"), 0o644)
		if err := stack.Copy(ctx, ck.StackCopyOptions{Source: filepath.Join(dir, "up.txt"), Destination: "worker:/tmp/up.txt"}); err != nil {
			t.Fatal(err)
		}
		w, _ := stack.Container(ctx, "worker")
		if res, err := w.Exec(ctx, "cat", "/tmp/up.txt"); err != nil || res.Stdout != "uploaded" {
			t.Fatalf("upload: %q %v", res.Stdout, err)
		}

		out := filepath.Join(dir, "worker.tar")
		if err := stack.Export(ctx, ck.StackExportOptions{Service: "worker", Output: out}); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(out)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		tr := tar.NewReader(f)
		found := false
		for {
			h, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			found = found || h.Name == "tmp/up.txt"
		}
		if !found {
			t.Fatal("export misses tmp/up.txt")
		}

		ref := unique("ck-stackcommit") + ":v1"
		if err := stack.Commit(ctx, ck.StackCommitOptions{Service: "worker", Reference: ref}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cli.Images().Remove(context.Background(), ref, ck.ImageRemoveOptions{Force: true}) })
		if ok, _ := cli.Images().Exists(ctx, ref); !ok {
			t.Fatal("commit made no image")
		}
	})

	t.Run("scale", func(t *testing.T) {
		if err := stack.Scale(ctx, ck.StackScaleOptions{Replicas: map[string]int{"worker": 3}}); err != nil {
			t.Fatal(err)
		}
		rows, _ := stack.Ps(ctx, false)
		n := 0
		for _, r := range rows {
			if r.Service == "worker" {
				n++
			}
		}
		if n != 3 {
			all, _ := stack.Ps(ctx, true)
			for _, r := range all {
				t.Logf("%s %s %s", r.Name, r.State, r.Status)
			}
			t.Fatalf("scaled to %d workers", n)
		}
		code, err := stack.Exec(ctx, ck.StackRunOptions{Service: "worker", Command: []string{"true"}, Index: 3})
		if err != nil || code != 0 {
			t.Fatalf("exec in replica 3: %d %v", code, err)
		}
	})

	t.Run("pause kill remove", func(t *testing.T) {
		if err := stack.Pause(ctx, "web"); err != nil {
			t.Fatal(err)
		}
		web, _ := stack.Container(ctx, "web")
		if s := state(t, web); s != "paused" {
			t.Fatalf("after pause: %s", s)
		}
		if err := stack.Unpause(ctx, "web"); err != nil {
			t.Fatal(err)
		}
		if err := stack.Kill(ctx, ck.StackKillOptions{Services: []string{"worker"}}); err != nil {
			t.Fatal(err)
		}
		if err := stack.Remove(ctx, ck.StackRemoveOptions{Services: []string{"worker"}, Force: true}); err != nil {
			t.Fatal(err)
		}
		rows, _ := stack.Ps(ctx, true)
		for _, r := range rows {
			if r.Service == "worker" {
				t.Fatalf("worker survived remove: %s", r.Name)
			}
		}
	})

	t.Run("wait for a profile job", func(t *testing.T) {
		batch, err := cli.Stacks().Bind(proj)
		if err != nil {
			t.Fatal(err)
		}
		if err := batch.Up(ctx, ck.StackUpOptions{Services: []string{"job"}}); err != nil {
			t.Fatal(err)
		}
		wctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		code, err := batch.Wait(wctx, ck.StackWaitOptions{Services: []string{"job"}})
		if err != nil || code != 5 {
			t.Fatalf("wait: %d %v", code, err)
		}
	})

	t.Run("viz", func(t *testing.T) {
		dot, err := stack.Viz(ctx, ck.StackVizOptions{IncludePorts: true, IncludeImageName: true, Indentation: "  "})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(dot, "digraph") || !strings.Contains(dot, `"web"`) || !strings.Contains(dot, busybox) {
			t.Fatalf("viz: %s", dot)
		}
	})
}

// TestStackPushAndPublish pushes a built service image and the project
// itself to a throwaway local registry.
func TestStackPushAndPublish(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	if err := ensureImage(ctx, cli, "registry:3"); err != nil {
		t.Skipf("registry image: %v", err)
	}
	port := freePort(t)
	reg, err := cli.Containers().Run(ctx, ck.NewContainer(unique("ck-reg")).Image("registry:3").PortOnIP("127.0.0.1", port, 5000))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reg.Remove(context.Background(), true) })
	registry := "127.0.0.1:" + itoa(int(port))
	ref := registry + "/ck/app:v1"

	proj := ck.NewProject(unique("ckpush")).Service(ck.NewContainer("app").
		Image(ref).
		Build(ck.NewImageBuild("").Dockerfile(ck.NewDockerfile().From(alpine).Cmd("echo", "pushed"))))
	stack, err := cli.Stacks().Bind(proj)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stack.Down(context.Background(), ck.StackDownOptions{RemoveImages: true}) })
	if err := stack.Build(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 20*time.Second, "push", func() (bool, error) {
		err := stack.Push(ctx, ck.StackPushOptions{})
		return err == nil, err
	})
	remote, err := cli.Images().InspectRemote(ctx, ref, ck.DistributionInspectOptions{})
	if err != nil {
		t.Fatalf("pushed image not in registry: %v", err)
	}
	if remote.Descriptor.Digest == "" {
		t.Fatal("registry returned no digest")
	}

	if err := stack.Publish(ctx, registry+"/ck/project:v1", ck.StackPublishOptions{InsecureRegistry: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.Images().InspectRemote(ctx, registry+"/ck/project:v1", ck.DistributionInspectOptions{}); err != nil {
		t.Fatalf("published project not in registry: %v", err)
	}
}

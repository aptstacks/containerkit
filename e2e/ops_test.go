//go:build e2e

package e2e

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	ck "github.com/aptstacks/containerkit"
)

func tarOf(t *testing.T, files map[string]string) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(body))
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func untarOne(t *testing.T, r io.Reader) (string, string) {
	t.Helper()
	tr := tar.NewReader(r)
	h, err := tr.Next()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(tr)
	return h.Name, string(b)
}

func state(t *testing.T, ctr *ck.Container) string {
	t.Helper()
	info, err := ctr.Inspect(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return string(info.State.Status)
}

func TestContainerOperations(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	name := unique("ck-ops")
	ctr, err := cli.Containers().Create(ctx, ck.NewContainer(name).Image(alpine).
		Command("sh", "-c", "trap 'echo got-usr1' USR1; while :; do sleep 0.2; done").
		Label("ck.ops", name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ctr.Remove(context.Background(), true) })
	if s := state(t, ctr); s != "created" {
		t.Fatalf("after create: %s", s)
	}
	if err := ctr.Start(ctx); err != nil {
		t.Fatal(err)
	}

	t.Run("pause and unpause", func(t *testing.T) {
		if err := ctr.Pause(ctx); err != nil {
			t.Fatal(err)
		}
		if s := state(t, ctr); s != "paused" {
			t.Fatalf("after pause: %s", s)
		}
		// Exec into a paused container is refused.
		if _, err := ctr.Exec(ctx, "true"); !ck.IsConflictError(err) {
			t.Fatalf("exec while paused: want conflict, got %v", err)
		}
		if err := ctr.Unpause(ctx); err != nil {
			t.Fatal(err)
		}
		if s := state(t, ctr); s != "running" {
			t.Fatalf("after unpause: %s", s)
		}
	})

	t.Run("kill with a signal", func(t *testing.T) {
		if err := ctr.Kill(ctx, "USR1"); err != nil {
			t.Fatal(err)
		}
		waitFor(t, 10*time.Second, "trap output", func() (bool, error) {
			var out bytes.Buffer
			err := ctr.Logs(ctx, &out, io.Discard, ck.ContainerLogsOptions{})
			return strings.Contains(out.String(), "got-usr1"), err
		})
	})

	t.Run("copy in and out", func(t *testing.T) {
		if err := ctr.CopyTo(ctx, "/tmp", tarOf(t, map[string]string{"note.txt": "from the host"})); err != nil {
			t.Fatal(err)
		}
		st, err := ctr.StatPath(ctx, "/tmp/note.txt")
		if err != nil {
			t.Fatal(err)
		}
		if st.Stat.Size != int64(len("from the host")) {
			t.Fatalf("stat size %d", st.Stat.Size)
		}
		res, err := ctr.CopyFrom(ctx, "/tmp/note.txt")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Content.Close()
		if n, body := untarOne(t, res.Content); n != "note.txt" || body != "from the host" {
			t.Fatalf("copied back %q = %q", n, body)
		}
		if _, err := ctr.StatPath(ctx, "/tmp/missing"); !ck.IsNotFoundError(err) {
			t.Fatalf("stat missing path: want not found, got %v", err)
		}
	})

	t.Run("diff and commit", func(t *testing.T) {
		diff, err := ctr.Diff(ctx)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, ch := range diff.Changes {
			found = found || ch.Path == "/tmp/note.txt"
		}
		if !found {
			t.Fatalf("diff misses /tmp/note.txt: %+v", diff.Changes)
		}
		ref := unique("ck-commit") + ":v1"
		if _, err := ctr.Commit(ctx, ck.ContainerCommitOptions{Reference: ref, Changes: []string{"ENV COMMITTED=yes"}}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cli.Images().Remove(context.Background(), ref, ck.ImageRemoveOptions{Force: true}) })
		child, err := cli.Containers().Run(ctx, ck.NewContainer("").Image(ref).Command("sh", "-c", "cat /tmp/note.txt; echo -$COMMITTED"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { child.Remove(context.Background(), true) })
		child.Wait(ctx)
		var out bytes.Buffer
		child.Logs(ctx, &out, io.Discard, ck.ContainerLogsOptions{})
		if out.String() != "from the host-yes\n" {
			t.Fatalf("committed image output %q", out.String())
		}
	})

	t.Run("export", func(t *testing.T) {
		rc, err := ctr.Export(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer rc.Close()
		tr := tar.NewReader(rc)
		for {
			h, err := tr.Next()
			if err != nil {
				t.Fatalf("exported filesystem has no /tmp/note.txt: %v", err)
			}
			if h.Name == "tmp/note.txt" {
				return
			}
		}
	})

	t.Run("stats", func(t *testing.T) {
		res, err := ctr.Stats(ctx, ck.ContainerStatsOptions{Stream: false})
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var s struct {
			PidsStats struct{ Current uint64 } `json:"pids_stats"`
		}
		if err := json.NewDecoder(res.Body).Decode(&s); err != nil {
			t.Fatal(err)
		}
		if s.PidsStats.Current == 0 {
			t.Fatal("stats report no processes")
		}
	})

	t.Run("update resources", func(t *testing.T) {
		if _, err := ctr.Update(ctx, ck.ContainerUpdateOptions{Resources: &ck.ContainerResources{Memory: 64 * ck.MiB, MemorySwap: 128 * ck.MiB}}); err != nil {
			t.Fatal(err)
		}
		info, err := ctr.Inspect(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if info.HostConfig.Memory != 64*ck.MiB {
			t.Fatalf("memory = %d", info.HostConfig.Memory)
		}
		spec, err := ctr.Spec(ctx)
		if err != nil {
			t.Fatal(err)
		}
		svc, err := spec.ServiceConfig("")
		if err != nil {
			t.Fatal(err)
		}
		if int64(svc.MemLimit) != 64*ck.MiB {
			t.Fatalf("updated limit lost in spec: %d", svc.MemLimit)
		}
	})

	t.Run("rename and restart", func(t *testing.T) {
		newName := name + "-renamed"
		if err := ctr.Rename(ctx, newName); err != nil {
			t.Fatal(err)
		}
		if _, err := cli.Container(newName).Inspect(ctx); err != nil {
			t.Fatalf("renamed container not found: %v", err)
		}
		before, _ := ctr.Inspect(ctx)
		if err := ctr.Restart(ctx); err != nil {
			t.Fatal(err)
		}
		after, _ := ctr.Inspect(ctx)
		if after.State.StartedAt == before.State.StartedAt {
			t.Fatal("restart did not start a new process")
		}
	})

	t.Run("exec handle", func(t *testing.T) {
		ex, err := ctr.CreateExec(ctx, ck.ExecCreateOptions{Cmd: []string{"sh", "-c", "exit 7"}})
		if err != nil {
			t.Fatal(err)
		}
		if ex.ID() == "" {
			t.Fatal("exec has no id")
		}
		if err := ex.Start(ctx, ck.ExecStartOptions{}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, 10*time.Second, "exec exit", func() (bool, error) {
			info, err := ex.Inspect(ctx)
			return err == nil && !info.Running && info.ExitCode == 7, err
		})
	})

	t.Run("list and filters", func(t *testing.T) {
		list, err := cli.Containers().List(ctx, ck.ContainerListOptions{Filters: ck.Filters{}.Add("label", "ck.ops="+name)})
		if err != nil {
			t.Fatal(err)
		}
		if len(list.Items) != 1 || list.Items[0].ID != ctr.ID() {
			t.Fatalf("label filter found %d", len(list.Items))
		}
	})

	t.Run("checkpoints need CRIU", func(t *testing.T) {
		list, err := ctr.ListCheckpoints(ctx, ck.CheckpointListOptions{})
		if err != nil {
			return // daemon without experimental features: the call is rejected and wrapped
		}
		if len(list.Items) != 0 {
			t.Fatalf("fresh container has %d checkpoints", len(list.Items))
		}
		if err := ctr.CreateCheckpoint(ctx, ck.CheckpointCreateOptions{CheckpointID: "cp1", Exit: false}); err == nil {
			ctr.RemoveCheckpoint(ctx, ck.CheckpointRemoveOptions{CheckpointID: "cp1"})
		}
	})

	t.Run("prune skips running containers", func(t *testing.T) {
		stopped, err := cli.Containers().Create(ctx, ck.NewContainer(unique("ck-prune")).Image(alpine).Label("ck.prune", name))
		if err != nil {
			t.Fatal(err)
		}
		res, err := cli.Containers().Prune(ctx, ck.ContainerPruneOptions{Filters: ck.Filters{}.Add("label", "ck.prune="+name)})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Report.ContainersDeleted) != 1 || res.Report.ContainersDeleted[0] != stopped.ID() {
			t.Fatalf("prune deleted %v", res.Report.ContainersDeleted)
		}
		if s := state(t, ctr); s != "running" {
			t.Fatalf("running container affected by prune: %s", s)
		}
	})
}

func TestImageOperations(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	img := cli.Images()
	if err := ensureImage(ctx, cli, "registry:3"); err != nil {
		t.Skipf("registry image: %v", err)
	}
	port := freePort(t)
	reg, err := cli.Containers().Run(ctx, ck.NewContainer(unique("ck-reg")).Image("registry:3").PortOnIP("127.0.0.1", port, 5000))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reg.Remove(context.Background(), true) })
	repo := "127.0.0.1:" + itoa(int(port)) + "/ck/alpine"

	t.Run("tag push inspect remote pull", func(t *testing.T) {
		if err := img.Tag(ctx, alpine, repo+":v1"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { img.Remove(context.Background(), repo+":v1", ck.ImageRemoveOptions{Force: true}) })
		var progress bytes.Buffer
		waitFor(t, 20*time.Second, "push to local registry", func() (bool, error) {
			err := img.Push(ctx, repo+":v1", ck.ImagePushOptions{RegistryAuth: "e30="}, &progress)
			return err == nil, err
		})
		if !strings.Contains(progress.String(), "v1") {
			t.Fatalf("push progress: %q", progress.String())
		}
		remote, err := img.InspectRemote(ctx, repo+":v1", ck.DistributionInspectOptions{})
		if err != nil {
			t.Fatal(err)
		}
		local, err := img.Inspect(ctx, repo+":v1")
		if err != nil {
			t.Fatal(err)
		}
		pushed := false
		for _, d := range local.RepoDigests {
			pushed = pushed || strings.HasPrefix(d, repo+"@sha256:")
		}
		if !pushed || remote.Descriptor.Digest == "" || remote.Descriptor.MediaType == "" {
			t.Fatalf("registry has no manifest: remote %+v, local %v", remote.Descriptor, local.RepoDigests)
		}
		if _, err := img.Remove(ctx, repo+":v1", ck.ImageRemoveOptions{}); err != nil {
			t.Fatal(err)
		}
		if ok, _ := img.Exists(ctx, repo+":v1"); ok {
			t.Fatal("tag survived remove")
		}
		if err := img.Pull(ctx, repo+":v1", ck.ImagePullOptions{}, nil); err != nil {
			t.Fatal(err)
		}
		if ok, _ := img.Exists(ctx, repo+":v1"); !ok {
			t.Fatal("pull did not restore the tag")
		}
		if err := img.Pull(ctx, repo+":missing", ck.ImagePullOptions{}, nil); !ck.IsNotFoundError(err) {
			t.Fatalf("pull missing tag: want not found, got %v", err)
		}
	})

	t.Run("history", func(t *testing.T) {
		h, err := img.History(ctx, alpine)
		if err != nil {
			t.Fatal(err)
		}
		if len(h.Items) == 0 || !strings.Contains(h.Items[len(h.Items)-1].CreatedBy, "ADD") {
			t.Fatalf("history has no base layer: %+v", h.Items)
		}
	})

	t.Run("save and load round trip", func(t *testing.T) {
		ref := unique("ck-saved") + ":v1"
		if err := img.Tag(ctx, alpine, ref); err != nil {
			t.Fatal(err)
		}
		rc, err := img.Save(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		archive, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := img.Remove(ctx, ref, ck.ImageRemoveOptions{}); err != nil {
			t.Fatal(err)
		}
		if err := img.Load(ctx, bytes.NewReader(archive)); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { img.Remove(context.Background(), ref, ck.ImageRemoveOptions{Force: true}) })
		if ok, _ := img.Exists(ctx, ref); !ok {
			t.Fatal("loaded image missing")
		}
		if err := img.Load(ctx, strings.NewReader("not a tarball")); err == nil {
			t.Fatal("loading garbage succeeded")
		}
	})

	t.Run("import a filesystem", func(t *testing.T) {
		ref := unique("ck-import") + ":v1"
		src := tarOf(t, map[string]string{"hello.txt": "imported"})
		if err := img.Import(ctx, ck.ImageImportSource{Source: src, SourceName: "-"}, ref, ck.ImageImportOptions{Changes: []string{`LABEL origin=import`}}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { img.Remove(context.Background(), ref, ck.ImageRemoveOptions{Force: true}) })
		info, err := img.Inspect(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		if info.Config.Labels["origin"] != "import" {
			t.Fatalf("labels %v", info.Config.Labels)
		}
		rc, err := img.Save(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		rc.Close()
	})

	t.Run("list and prune dangling", func(t *testing.T) {
		tag := unique("ck-dangle") + ":v1"
		df := ck.NewDockerfile().From(alpine).Label("ck.dangle", tag).Run("echo one > /f")
		if err := img.Build(ctx, ck.NewImageBuild("").Dockerfile(df).Tag(tag), io.Discard); err != nil {
			t.Fatal(err)
		}
		first, _ := img.Inspect(ctx, tag)
		df2 := ck.NewDockerfile().From(alpine).Label("ck.dangle", tag).Run("echo two > /f")
		if err := img.Build(ctx, ck.NewImageBuild("").Dockerfile(df2).Tag(tag), io.Discard); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { img.Remove(context.Background(), tag, ck.ImageRemoveOptions{Force: true}) })
		byLabel := ck.Filters{}.Add("label", "ck.dangle="+tag)
		list, err := img.List(ctx, ck.ImageListOptions{All: true, Filters: byLabel})
		if err != nil {
			t.Fatal(err)
		}
		ids := map[string]bool{}
		for _, it := range list.Items {
			ids[it.ID] = true
		}
		second, _ := img.Inspect(ctx, tag)
		if !ids[first.ID] || !ids[second.ID] || first.ID == second.ID {
			t.Fatalf("list misses the old or new image: %v", ids)
		}
		res, err := img.Prune(ctx, ck.ImagePruneOptions{Filters: byLabel.Clone().Add("dangling", "true")})
		if err != nil {
			t.Fatal(err)
		}
		deleted := false
		for _, d := range res.Report.ImagesDeleted {
			deleted = deleted || d.Deleted == first.ID
		}
		if !deleted {
			t.Fatalf("prune kept the replaced image: %+v", res.Report.ImagesDeleted)
		}
		if ok, _ := img.Exists(ctx, tag); !ok {
			t.Fatal("prune removed the tagged image")
		}
		if _, err := img.PruneBuildCache(ctx, ck.BuildCachePruneOptions{Filters: ck.Filters{}.Add("until", "1h")}); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("attestations", func(t *testing.T) {
		// Daemons older than API 1.55 can't serve attestations; that is a
		// typed error, not an unknown one.
		if _, err := img.Attestations(ctx, alpine); err != nil && !ck.IsAPIVersionError(err) && !ck.IsNotFoundError(err) {
			t.Fatalf("attestations: unexpected error kind %v: %v", ck.KindOf(err), err)
		}
		old, err := ck.NewDialer().APIVersion("1.44").Connect()
		if err != nil {
			t.Fatal(err)
		}
		defer old.Close()
		_, err = old.Images().Attestations(ctx, alpine)
		if !ck.IsAPIVersionError(err) || ck.KindOf(err) != ck.KindAPIVersion {
			t.Fatalf("attestations on API 1.44: want api version error, got %v (kind %v)", err, ck.KindOf(err))
		}
	})
}

func TestNetworkOperations(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	nets := cli.Networks()
	name := unique("ck-netops")
	if _, err := nets.Create(ctx, name, ck.NetworkCreateOptions{Internal: true, Labels: map[string]string{"ck.net": name}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { nets.Remove(context.Background(), name) })
	if _, err := nets.Create(ctx, name, ck.NetworkCreateOptions{}); !ck.IsConflictError(err) {
		t.Fatalf("duplicate network: want conflict, got %v", err)
	}
	// Ensure is a no-op on an existing network.
	if err := nets.Ensure(ctx, name); err != nil {
		t.Fatal(err)
	}

	ctr, err := cli.Containers().Run(ctx, ck.NewContainer(unique("ck-netc")).Image(alpine).Command("sleep", "300"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ctr.Remove(context.Background(), true) })
	if err := nets.Connect(ctx, name, ck.NetworkConnectOptions{Container: ctr.ID()}); err != nil {
		t.Fatal(err)
	}
	info, err := nets.Inspect(ctx, name, ck.NetworkInspectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !info.Network.Internal {
		t.Fatal("network lost Internal")
	}
	if _, ok := info.Network.Containers[ctr.ID()]; !ok {
		t.Fatal("connected container not listed on the network")
	}
	// The container now resolves through the network, and Spec sees it.
	spec, err := ctr.Spec(ctx)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := spec.ServiceConfig("")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.Networks[name]; !ok {
		t.Fatalf("spec networks %v", svc.Networks)
	}
	// The daemon reports this as forbidden (HTTP 403).
	if err := nets.Remove(ctx, name); !ck.IsPermissionDeniedError(err) {
		t.Fatalf("remove in-use network: want permission denied, got %v (kind %v)", err, ck.KindOf(err))
	}
	if err := nets.Disconnect(ctx, name, ck.NetworkDisconnectOptions{Container: ctr.ID()}); err != nil {
		t.Fatal(err)
	}
	list, err := nets.List(ctx, ck.NetworkListOptions{Filters: ck.Filters{}.Add("label", "ck.net="+name)})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 {
		t.Fatalf("label filter found %d networks", len(list.Items))
	}
	res, err := nets.Prune(ctx, ck.NetworkPruneOptions{Filters: ck.Filters{}.Add("label", "ck.net="+name)})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Report.NetworksDeleted) != 1 {
		t.Fatalf("prune removed %v", res.Report.NetworksDeleted)
	}
	if _, err := nets.Inspect(ctx, name, ck.NetworkInspectOptions{}); !ck.IsNotFoundError(err) {
		t.Fatalf("pruned network: want not found, got %v", err)
	}
}

func TestVolumeOperations(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	vols := cli.Volumes()
	name := unique("ck-volops")
	if _, err := vols.Create(ctx, ck.VolumeCreateOptions{Name: name, Labels: map[string]string{"ck.vol": name}}); err != nil {
		t.Fatal(err)
	}
	got, err := vols.Inspect(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	if got.Volume.Labels["ck.vol"] != name {
		t.Fatalf("labels %v", got.Volume.Labels)
	}
	ctr, err := cli.Containers().Create(ctx, ck.NewContainer(unique("ck-volc")).Image(alpine).Volume(name, "/data"))
	if err != nil {
		t.Fatal(err)
	}
	if err := vols.Remove(ctx, name, false); !ck.IsConflictError(err) {
		t.Fatalf("remove in-use volume: want conflict, got %v", err)
	}
	ctr.Remove(ctx, true)
	// Cluster volume updates only work in swarm.
	if err := vols.Update(ctx, name, ck.VolumeUpdateOptions{}); err == nil {
		t.Fatal("update of a local volume succeeded")
	}
	list, err := vols.List(ctx, ck.VolumeListOptions{Filters: ck.Filters{}.Add("label", "ck.vol="+name)})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 {
		t.Fatalf("label filter found %d", len(list.Items))
	}
	res, err := vols.Prune(ctx, ck.VolumePruneOptions{Filters: ck.Filters{}.Add("label", "ck.vol="+name).Add("all", "true")})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Report.VolumesDeleted) != 1 {
		t.Fatalf("prune removed %v", res.Report.VolumesDeleted)
	}
	if _, err := vols.Inspect(ctx, name); !ck.IsNotFoundError(err) {
		t.Fatalf("pruned volume: want not found, got %v", err)
	}
}

func TestSystemEventsAndDiskUsage(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	ectx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	name := unique("ck-evt")
	ev := cli.System().Events(ectx, ck.EventsListOptions{Filters: ck.Filters{}.Add("container", name).Add("event", "start")})
	ctr, err := cli.Containers().Run(ctx, ck.NewContainer(name).Image(alpine).Command("true"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ctr.Remove(context.Background(), true) })
	select {
	case msg := <-ev.Messages:
		if msg.Actor.Attributes["name"] != name {
			t.Fatalf("event for %q", msg.Actor.Attributes["name"])
		}
	case err := <-ev.Err:
		t.Fatal(err)
	case <-ectx.Done():
		t.Fatal("no start event")
	}

	du, err := cli.System().DiskUsage(ctx, ck.DiskUsageOptions{Images: true, Containers: true})
	if err != nil {
		t.Fatal(err)
	}
	if du.Images.ActiveCount == 0 && len(du.Images.Items) == 0 {
		t.Fatal("disk usage reports no images")
	}

	if _, err := cli.System().Login(ctx, ck.RegistryLoginOptions{ServerAddress: "127.0.0.1:1", Username: "u", Password: "p"}); err == nil {
		t.Fatal("login to a closed port succeeded")
	}
	if _, err := cli.Images().Search(ctx, "alpine", ck.ImageSearchOptions{Limit: 1}); err != nil && !ck.IsUnavailableError(err) && !ck.IsInternalError(err) && !ck.IsUnknownError(err) {
		t.Fatalf("search: unexpected kind %v: %v", ck.KindOf(err), err)
	}
}

//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ck "github.com/aptstacks/containerkit"
)

// TestProjectResources runs a stack that uses every kind of secret, config,
// volume and network declaration and checks each one from inside a
// container.
func TestProjectResources(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "db-pass"), []byte("from-file"), 0o600)
	os.WriteFile(filepath.Join(dir, "app.conf"), []byte("mode=file"), 0o644)
	t.Setenv("CK_API_KEY", "from-env")
	t.Setenv("CK_FLAGS", "flags-from-env")

	extVol, extNet := unique("ck-extvol"), unique("ck-extnet")
	if _, err := cli.Volumes().Create(ctx, ck.VolumeCreateOptions{Name: extVol}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cli.Volumes().Remove(context.Background(), extVol, true) })
	seed, err := cli.Containers().Run(ctx, ck.NewContainer("").Image(alpine).Volume(extVol, "/v").Command("sh", "-c", "echo pre-existing > /v/f"))
	if err != nil {
		t.Fatal(err)
	}
	seed.Wait(ctx)
	seed.Remove(ctx, true)
	if _, err := cli.Networks().Create(ctx, extNet, ck.NetworkCreateOptions{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cli.Networks().Remove(context.Background(), extNet) })

	app := ck.NewContainer("app").
		Image(alpine).
		Command("sleep", "300").
		UseSecret("db_pass", "").
		UseSecret("api_key", "/run/secrets/key").
		UseConfig("app_conf", "/etc/app.conf").
		UseConfig("inline", "/etc/inline.conf").
		UseConfig("flags", "/etc/flags").
		Volume("tuned", "/tuned").
		Volume(extVol, "/ext").
		Network("private").
		Network(extNet)
	proj := ck.NewProject(unique("ckres")).
		WorkingDir(dir).
		SecretFile("db_pass", "db-pass").
		SecretEnv("api_key", "CK_API_KEY").
		ConfigFromFile("app_conf", "app.conf").
		ConfigContent("inline", "mode=inline").
		ConfigEnv("flags", "CK_FLAGS").
		NamedVolume("tuned", "local", map[string]string{"type": "tmpfs", "device": "tmpfs", "o": "size=8m"}).
		ExternalVolume(extVol).
		NamedNetwork("private", "bridge", true).
		ExternalNetwork(extNet).
		Service(app)
	if err := proj.Validate(); err != nil {
		t.Fatal(err)
	}
	stack, err := cli.Stacks().Bind(proj)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stack.Down(context.Background(), ck.StackDownOptions{RemoveVolumes: true}) })
	if err := stack.Up(ctx, ck.StackUpOptions{Wait: true, WaitTimeout: time.Minute}); err != nil {
		t.Fatal(err)
	}
	ctr, err := stack.Container(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	res, err := ctr.Exec(ctx, "sh", "-c",
		"cat /run/secrets/db_pass /run/secrets/key /etc/app.conf /etc/inline.conf /etc/flags /ext/f; echo; mount | grep ' /tuned '")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"from-file", "from-env", "mode=file", "mode=inline", "flags-from-env", "pre-existing", "tmpfs"} {
		if !strings.Contains(res.Stdout, want) {
			t.Errorf("container lacks %q:\n%s%s", want, res.Stdout, res.Stderr)
		}
	}

	// The private network is internal; the external one is shared with the host's network list.
	info, err := ctr.Inspect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := info.NetworkSettings.Networks[extNet]; !ok {
		t.Errorf("not attached to external network %s: %v", extNet, keys(info.NetworkSettings.Networks))
	}
	privName := stack.Name() + "_private"
	priv, err := cli.Networks().Inspect(ctx, privName, ck.NetworkInspectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !priv.Network.Internal {
		t.Error("private network is not internal")
	}

	// Down with volumes removes the project's own volume but never the external one.
	if err := stack.Down(ctx, ck.StackDownOptions{RemoveVolumes: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.Volumes().Inspect(ctx, extVol); err != nil {
		t.Fatalf("external volume removed by down: %v", err)
	}
	if _, err := cli.Volumes().Inspect(ctx, stack.Name()+"_tuned"); !ck.IsNotFoundError(err) {
		t.Fatalf("project volume survived down: %v", err)
	}

	// The project reads back from Compose with the same declarations.
	back := stack.Project()
	yaml, err := back.YAML()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"db_pass:", "api_key:", "environment: CK_API_KEY", "external: true", "internal: true", "content: mode=inline"} {
		if !bytes.Contains(yaml, []byte(want)) {
			t.Errorf("round-tripped YAML lacks %q:\n%s", want, yaml)
		}
	}
}

func keys[V any](m map[string]V) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestDialerOptions checks each Dialer setting against a live daemon.
func TestDialerOptions(t *testing.T) {
	ctx := t.Context()
	host := connect(t)

	t.Run("dry run touches nothing", func(t *testing.T) {
		var out bytes.Buffer
		dry, err := ck.NewDialer().DryRun().ComposeOutput(&out).MaxConcurrency(1).Connect()
		if err != nil {
			t.Fatal(err)
		}
		defer dry.Close()
		name := unique("ckdry")
		stack, err := dry.Stacks().Bind(ck.NewProject(name).Service(ck.NewContainer("a").Image(alpine).Command("true")))
		if err != nil {
			t.Fatal(err)
		}
		if err := stack.Up(ctx, ck.StackUpOptions{}); err != nil {
			t.Fatal(err)
		}
		list, err := host.Containers().List(ctx, ck.ContainerListOptions{All: true, Filters: ck.Filters{}.Add("label", "com.docker.compose.project="+name)})
		if err != nil {
			t.Fatal(err)
		}
		if len(list.Items) != 0 {
			t.Fatalf("dry run created %d containers", len(list.Items))
		}
	})

	t.Run("pinned API version", func(t *testing.T) {
		old, err := ck.NewDialer().APIVersion("1.44").Connect()
		if err != nil {
			t.Fatal(err)
		}
		defer old.Close()
		if v := old.Engine().ClientVersion(); v != "1.44" {
			t.Fatalf("client version %s", v)
		}
		if _, err := old.System().Version(ctx); err != nil {
			t.Fatal(err)
		}
		if old.Compose() == nil {
			t.Fatal("no compose service")
		}
	})

	t.Run("bad TLS files", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "nope.pem")
		if _, err := ck.NewDialer().Host("tcp://127.0.0.1:2376").TLS(missing, missing, missing).Connect(); err == nil {
			t.Fatal("missing TLS files accepted")
		}
	})
}

// TestContainerStopAndResize covers a TTY container's resize and a plain stop.
func TestContainerStopAndResize(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	ctr, err := cli.Containers().Run(ctx, ck.NewContainer(unique("ck-tty2")).Image(alpine).TTY().StdinOpen().Command("sh"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ctr.Remove(context.Background(), true) })
	if err := ctr.Resize(ctx, 40, 132); err != nil {
		t.Fatal(err)
	}
	res, err := ctr.Exec(ctx, "sh", "-c", "stty size < /proc/1/fd/0")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(res.Stdout) != "40 132" {
		t.Fatalf("tty size %q %q", res.Stdout, res.Stderr)
	}
	ex, err := ctr.CreateExec(ctx, ck.ExecCreateOptions{Cmd: []string{"sleep", "5"}, TTY: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := ex.Start(ctx, ck.ExecStartOptions{Detach: true, TTY: true}); err != nil {
		t.Fatal(err)
	}
	if err := ex.Resize(ctx, 10, 20); err != nil {
		t.Fatal(err)
	}
	if err := ctr.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if s := state(t, ctr); s != "exited" {
		t.Fatalf("after stop: %s", s)
	}
	if err := ctr.Resize(ctx, 10, 10); !ck.IsConflictError(err) && !ck.IsFailedPreconditionError(err) && !ck.IsInternalError(err) {
		t.Fatalf("resize of a stopped container: %v (kind %v)", err, ck.KindOf(err))
	}
}

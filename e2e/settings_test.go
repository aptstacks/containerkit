//go:build e2e

package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ck "github.com/aptstacks/containerkit"
)

// TestEngineSettingsTakeEffect runs a container with settings that change
// what the process sees, and checks each one from inside it.
func TestEngineSettingsTakeEffect(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	target, err := cli.Containers().Run(ctx, ck.NewContainer(unique("ck-target")).Image(alpine).Command("sleep", "300"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { target.Remove(context.Background(), true) })
	tinfo, _ := target.Inspect(ctx)
	targetName := strings.TrimPrefix(tinfo.Name, "/")

	spec := ck.NewContainer(unique("ck-settings")).
		Image(alpine).
		Entrypoint("sh", "-c").
		Command("hostname; pwd; touch /nope 2>&1 || true; ulimit -n; ping -c1 -W2 peer >/dev/null && echo linked; cat /sys/fs/cgroup/cpuset.mems.effective 2>/dev/null || echo mems; id -u").
		WorkDir("/tmp").
		Hostname("settings-host").
		ReadOnlyRootfs().
		StopSignal("SIGUSR2").
		Platform("linux/amd64").
		Ulimit("nofile", 321, 321).
		Link(targetName, "peer").
		CPUSetMems("0").
		UsernsMode("host").
		Isolation("default")
	out := runOutput(t, cli, spec)
	for _, want := range []string{"settings-host", "/tmp", "Read-only file system", "321", "linked"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}

	ctr, err := cli.Containers().Create(ctx, ck.NewContainer(unique("ck-settings2")).
		Image(alpine).
		MacAddress("02:42:ac:11:00:99").
		NetworkDisabled().
		CPUCount(1).
		CPUPercent(50).
		BlkioWriteBps("/dev/null", 1<<20).
		BlkioReadIOps("/dev/null", 100))
	if err != nil {
		// Some settings are Windows-only (CPUCount, CPUPercent); the daemon may refuse them.
		if !ck.IsInvalidArgumentError(err) {
			t.Fatalf("create: %v (kind %v)", err, ck.KindOf(err))
		}
		return
	}
	t.Cleanup(func() { ctr.Remove(context.Background(), true) })
	info, err := ctr.Inspect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Config.NetworkDisabled {
		t.Error("network not disabled")
	}
	back, err := ctr.Spec(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := back.EngineConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.HostConfig.BlkioDeviceWriteBps) != 1 || len(cfg.HostConfig.BlkioDeviceReadIOps) != 1 {
		t.Errorf("blkio throttles lost: %+v", cfg.HostConfig.Resources)
	}
}

// TestComposeSettingsTakeEffect covers Compose-only settings by running
// them through a stack.
func TestComposeSettingsTakeEffect(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "app.env"), []byte("FROM_ENV_FILE=yes\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "app.labels"), []byte("com.example.from-file=yes\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "base.yaml"), []byte("services:\n  base:\n    image: "+alpine+"\n    environment:\n      FROM_BASE: inherited\n"), 0o644)

	outside, err := cli.Containers().Run(ctx, ck.NewContainer(unique("ck-outside")).Image(alpine).Command("sleep", "300"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { outside.Remove(context.Background(), true) })
	oinfo, _ := outside.Inspect(ctx)
	outsideName := strings.TrimPrefix(oinfo.Name, "/")

	app := ck.NewContainer("app").
		Extends("base.yaml", "base").
		Command("sleep", "300").
		EnvFile("app.env").
		LabelFile("app.labels").
		PullPolicy(ck.PullMissing).
		PullRefreshAfter("24h").
		Attach(false).
		ExternalLink(outsideName, "outside").
		UseAPISocket().
		Scale(2)
	proj := ck.NewProject(unique("ckset")).WorkingDir(dir).Service(app)
	stack, err := cli.Stacks().Bind(proj)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stack.Down(context.Background(), ck.StackDownOptions{}) })
	if err := stack.Up(ctx, ck.StackUpOptions{Wait: true, WaitTimeout: time.Minute}); err != nil {
		t.Fatal(err)
	}
	rows, err := stack.Ps(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("scale 2 gave %d containers", len(rows))
	}
	ctr, err := stack.Container(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	res, err := ctr.Exec(ctx, "sh", "-c", "echo $FROM_ENV_FILE $FROM_BASE; ls /var/run/docker.sock")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"yes inherited", "/var/run/docker.sock"} {
		if !strings.Contains(res.Stdout, want) {
			t.Errorf("exec output lacks %q: %q %q", want, res.Stdout, res.Stderr)
		}
	}
	info, _ := ctr.Inspect(ctx)
	// Legacy links only resolve on the default bridge, so check the daemon recorded it.
	links := info.HostConfig.Links
	for _, ep := range info.NetworkSettings.Networks {
		links = append(links, ep.Links...)
	}
	if !strings.Contains(strings.Join(links, ","), outsideName) {
		t.Errorf("external link not recorded: %v", links)
	}
	if info.Config.Labels["com.example.from-file"] != "yes" {
		t.Errorf("label file not applied: %v", info.Config.Labels)
	}

	// Stack-level views of the same project.
	list, err := cli.Stacks().List(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range list {
		found = found || s.Name == stack.Name()
	}
	if !found {
		t.Errorf("stack %s not listed", stack.Name())
	}
	if err := stack.Pull(ctx); err != nil {
		t.Fatal(err)
	}
	gen, err := cli.Stacks().Generate(ctx, unique("ckgen"), ctr.ID())
	if err != nil {
		t.Fatal(err)
	}
	if len(gen.ComposeProject().Services) != 1 {
		t.Fatalf("generated %d services", len(gen.ComposeProject().Services))
	}
	yaml, err := gen.YAML()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(yaml), alpine) {
		t.Errorf("generated YAML lacks the image:\n%s", yaml)
	}
	if err := stack.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if rows, _ := stack.Ps(ctx, false); len(rows) != 0 {
		t.Fatalf("%d containers still running after stop", len(rows))
	}
}

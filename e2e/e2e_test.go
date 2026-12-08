//go:build e2e

// Package e2e runs containerkit against a live Docker daemon:
//
//	go test -tags e2e ./e2e/
package e2e

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	ck "github.com/aptstacks/containerkit"
)

const (
	alpine  = "alpine:3.22"
	busybox = "busybox:1.37" // ships httpd
)

func connect(t *testing.T) *ck.Client {
	t.Helper()
	cli, err := ck.Connect()
	if err != nil {
		t.Fatal(err)
	}
	if err := cli.Ping(t.Context()); err != nil {
		t.Skipf("no daemon: %v", err)
	}
	t.Cleanup(func() { cli.Close() })
	return cli
}

func unique(prefix string) string { return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano()) }

func TestContainerLifecycle(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	name := unique("ck-life")
	spec := ck.NewContainer(name).
		Image(alpine).
		Command("sh", "-c", "echo out; echo err >&2; sleep 300").
		Env("HELLO", "world").
		Label("ck.test", "1").
		Init()
	ctr, err := cli.Containers().Run(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ctr.Remove(context.Background(), true) })

	res, err := ctr.Exec(ctx, "sh", "-c", "echo $HELLO; exit 3")
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 3 || strings.TrimSpace(res.Stdout) != "world" {
		t.Fatalf("exec: %+v", res)
	}

	var out, errOut bytes.Buffer
	time.Sleep(500 * time.Millisecond)
	if err := ctr.Logs(ctx, &out, &errOut, ck.ContainerLogsOptions{}); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out.String()) != "out" || strings.TrimSpace(errOut.String()) != "err" {
		t.Fatalf("logs: %q %q", out.String(), errOut.String())
	}

	top, err := ctr.Top(ctx)
	if err != nil || len(top.Processes) == 0 {
		t.Fatalf("top: %v %+v", err, top)
	}

	// The live container reads back into a spec that converts to a service.
	back, err := ctr.Spec(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if back.Name() != name {
		t.Errorf("spec name %q", back.Name())
	}
	if _, err := back.ServiceConfig(""); err != nil {
		t.Fatalf("live container as service: %v", err)
	}

	if err := ctr.StopWithin(ctx, time.Second); err != nil {
		t.Fatal(err)
	}
	code, err := ctr.Wait(ctx)
	if err != nil || code == 0 {
		t.Fatalf("wait: %d %v", code, err)
	}
}

func TestBuildDockerfileOnEngine(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	tag := unique("ck-build") + ":test"
	df := ck.NewDockerfile().
		From(alpine).
		Env("GREETING", "hi there").
		Run("echo built > /built").
		Cmd("sh", "-c", "cat /built; echo $GREETING")
	var logs bytes.Buffer
	if err := cli.Images().Build(ctx, ck.NewImageBuild("").Dockerfile(df).Tag(tag), &logs); err != nil {
		t.Fatalf("%v\n%s", err, logs.String())
	}
	t.Cleanup(func() { cli.Images().Remove(context.Background(), tag, ck.ImageRemoveOptions{Force: true}) })

	ctr, err := cli.Containers().Run(ctx, ck.NewContainer("").Image(tag))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ctr.Remove(context.Background(), true) })
	if code, err := ctr.Wait(ctx); err != nil || code != 0 {
		t.Fatalf("wait %d %v", code, err)
	}
	var out bytes.Buffer
	ctr.Logs(ctx, &out, nil, ck.ContainerLogsOptions{})
	if out.String() != "built\nhi there\n" {
		t.Fatalf("output %q", out.String())
	}
}

func TestNetworkAndVolume(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	net, vol := unique("ck-net"), unique("ck-vol")
	if err := cli.Networks().Ensure(ctx, net); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cli.Networks().Remove(context.Background(), net) })
	if _, err := cli.Volumes().Create(ctx, ck.VolumeCreateOptions{Name: vol}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cli.Volumes().Remove(context.Background(), vol, true) })

	writer, err := cli.Containers().Run(ctx, ck.NewContainer(unique("ck-w")).Image(alpine).
		Volume(vol, "/data").Network(net, "writer").
		Command("sh", "-c", "echo shared > /data/f"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { writer.Remove(context.Background(), true) })
	if code, _ := writer.Wait(ctx); code != 0 {
		t.Fatalf("writer exit %d", code)
	}
	reader, err := cli.Containers().Run(ctx, ck.NewContainer(unique("ck-r")).Image(alpine).
		VolumeReadOnly(vol, "/data").Command("cat", "/data/f"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reader.Remove(context.Background(), true) })
	reader.Wait(ctx)
	var out bytes.Buffer
	reader.Logs(ctx, &out, nil, ck.ContainerLogsOptions{})
	if out.String() != "shared\n" {
		t.Fatalf("got %q", out.String())
	}
}

func TestStackUpDown(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	web := ck.NewContainer("web").
		Image(busybox).
		Command("sh", "-c", "mkdir -p /www && echo stack-ok > /www/index.html && exec httpd -f -p 80 -h /www").
		Port(0, 80).
		Healthcheck(ck.HealthCheck{Cmd: []string{"wget", "-q", "-O-", "localhost"}, Interval: time.Second, Retries: 10}).
		DependsOnCompleted("init")
	initJob := ck.NewContainer("init").Image(alpine).Command("true")
	proj := ck.NewProject(unique("ckstack")).Service(web).Service(initJob)

	stack, err := cli.Stacks().Bind(proj)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stack.Down(context.Background(), ck.StackDownOptions{RemoveVolumes: true}) })
	if err := stack.Up(ctx, ck.StackUpOptions{Wait: true, WaitTimeout: time.Minute}); err != nil {
		t.Fatal(err)
	}

	rows, err := stack.Ps(ctx, false)
	if err != nil || len(rows) != 1 || rows[0].Service != "web" {
		t.Fatalf("ps: %v %+v", err, rows)
	}
	_, port, err := stack.Port(ctx, "web", 80, ck.StackPortOptions{})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/", port))
	if err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	body.ReadFrom(resp.Body)
	resp.Body.Close()
	if body.String() != "stack-ok\n" {
		t.Fatalf("http body %q", body.String())
	}

	// Compose service to Engine handle.
	ctr, err := stack.Container(ctx, "web")
	if err != nil {
		t.Fatal(err)
	}
	if res, err := ctr.Exec(ctx, "cat", "/www/index.html"); err != nil || res.Stdout != "stack-ok\n" {
		t.Fatalf("exec in service: %v %+v", err, res)
	}

	if err := stack.Restart(ctx, "web"); err != nil {
		t.Fatal(err)
	}
	if err := stack.Down(ctx, ck.StackDownOptions{}); err != nil {
		t.Fatal(err)
	}
	rows, _ = stack.Ps(ctx, true)
	if len(rows) != 0 {
		t.Fatalf("containers left after down: %+v", rows)
	}
}

func TestStackBuildsInlineDockerfile(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	name := unique("ckbuild")
	app := ck.NewContainer("app").
		Image(name + "/app:dev").
		Build(ck.NewImageBuild("").Dockerfile(ck.NewDockerfile().From(alpine).Run("echo compose-built > /msg").Cmd("cat", "/msg")))
	stack, err := cli.Stacks().Bind(ck.NewProject(name).Service(app))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stack.Down(context.Background(), ck.StackDownOptions{RemoveImages: true}) })
	if err := stack.Up(ctx, ck.StackUpOptions{Build: true}); err != nil {
		t.Fatal(err)
	}
	code, err := stack.Wait(ctx, ck.StackWaitOptions{Services: []string{"app"}})
	if err != nil || code != 0 {
		t.Fatalf("wait %d %v", code, err)
	}
	var out bytes.Buffer
	if err := stack.Logs(ctx, &out, nil, ck.StackLogOptions{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "compose-built") {
		t.Fatalf("logs %q", out.String())
	}
}

func TestLoadComposeFileAndRunServiceOnEngine(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	dir := t.TempDir()
	proj := ck.NewProject("ckload").WorkingDir(dir).Service(
		ck.NewContainer("hello").Image(alpine).Command("echo", "from-file").Env("X", "1"))
	if err := proj.WriteYAML(dir + "/compose.yaml"); err != nil {
		t.Fatal(err)
	}
	stack, err := cli.Stacks().Load(ctx, ck.LoadOptions{Files: []string{dir + "/compose.yaml"}})
	if err != nil {
		t.Fatal(err)
	}
	spec, err := stack.ServiceSpec("hello")
	if err != nil {
		t.Fatal(err)
	}
	ctr, err := cli.Containers().Run(ctx, spec.AutoRemove())
	if err != nil {
		t.Fatal(err)
	}
	code, err := ctr.Wait(ctx)
	if err != nil || code != 0 {
		t.Fatalf("%d %v", code, err)
	}
}

func TestSystem(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	info, err := cli.System().Info(ctx)
	if err != nil || info.Info.ID == "" {
		t.Fatalf("info: %v", err)
	}
	if _, err := cli.System().Version(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := cli.Images().List(ctx, ck.ImageListOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestSwarmService(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	if _, err := cli.Swarm().Init(ctx, ck.SwarmInitOptions{ListenAddr: "127.0.0.1"}); err != nil {
		t.Skipf("swarm init: %v", err)
	}
	t.Cleanup(func() { cli.Swarm().Leave(context.Background(), true) })
	spec, err := ck.NewContainer(unique("cksvc")).Image(alpine).Command("sleep", "300").Replicas(1).SwarmServiceSpec()
	if err != nil {
		t.Fatal(err)
	}
	created, err := cli.Swarm().Services().Create(ctx, ck.ServiceCreateOptions{Spec: spec})
	if err != nil {
		t.Fatal(err)
	}
	got, err := cli.Swarm().Services().Inspect(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	back := ck.ContainerSpecFromSwarm(got.Service.Spec)
	if _, err := back.EngineConfig(); err == nil {
		t.Fatal("replicas should block Engine run")
	}
	if err := cli.Swarm().Services().Remove(ctx, created.ID); err != nil {
		t.Fatal(err)
	}
}

func TestDaemonErrorsAreTyped(t *testing.T) {
	cli, ctx := connect(t), t.Context()

	_, err := cli.Container("ck-does-not-exist").Inspect(ctx)
	if !ck.IsNotFoundError(err) || ck.KindOf(err) != ck.KindNotFound {
		t.Errorf("missing container: %v (kind %v)", err, ck.KindOf(err))
	}
	if _, err := cli.Images().Inspect(ctx, "ck/none:missing"); !ck.IsNotFoundError(err) {
		t.Errorf("missing image: %v", err)
	}

	name := unique("ck-dup")
	ctr, err := cli.Containers().Create(ctx, ck.NewContainer(name).Image(alpine).Command("true"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ctr.Remove(context.Background(), true) })
	_, err = cli.Containers().Create(ctx, ck.NewContainer(name).Image(alpine))
	if !ck.IsConflictError(err) {
		t.Errorf("duplicate name: %v (kind %v)", err, ck.KindOf(err))
	}

	if _, err := cli.Swarm().Nodes().List(ctx, ck.NodeListOptions{}); err != nil && !ck.IsUnavailableError(err) {
		t.Errorf("swarm call outside swarm: %v (kind %v)", err, ck.KindOf(err))
	}

	bad, err := ck.NewDialer().Host("tcp://127.0.0.1:1").Connect()
	if err != nil {
		t.Fatal(err)
	}
	defer bad.Close()
	if err := bad.Ping(ctx); !ck.IsConnectionFailedError(err) {
		t.Errorf("unreachable daemon: %v (kind %v)", err, ck.KindOf(err))
	}

	stack, err := cli.Stacks().Bind(ck.NewProject(unique("ckerr")).Service(ck.NewContainer("a").Image(alpine)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stack.ServiceSpec("ghost"); !ck.IsComposeNotFoundError(err) {
		t.Errorf("missing service: %v", err)
	}
	if err := stack.Up(ctx, ck.StackUpOptions{Services: []string{"ghost"}}); !ck.IsComposeNotFoundError(err) {
		t.Errorf("up unknown service: %v (kind %v)", err, ck.KindOf(err))
	}
}

func TestExtraSettingsOnEngine(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	spec := ck.NewContainer(unique("ck-extra")).Image(alpine).
		Command("sleep", "300").
		DNS("9.9.9.9").DNSSearch("ck.test").
		Ulimit("nofile", 1111, 2222).
		PidsLimit(64).
		ShmSize(32*ck.MiB).
		TmpfsWithOptions("/scratch", "size=8m").
		Sysctl("net.ipv4.ip_unprivileged_port_start", "0").
		Logging("json-file", map[string]string{"max-size": "1m"}).
		SecurityOpt("no-new-privileges:true").
		DomainName("example.test").
		CapDrop("NET_RAW")
	ctr, err := cli.Containers().Run(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ctr.Remove(context.Background(), true) })

	checks := map[string]string{
		"ulimit -n":            "1111",
		"cat /etc/resolv.conf": "nameserver 9.9.9.9",
		"df -k /dev/shm":       "32768",
		"df -k /scratch":       "8192",
		"sysctl -n net.ipv4.ip_unprivileged_port_start": "0",
		"hostname -d": "example.test",
	}
	for cmd, want := range checks {
		res, err := ctr.Exec(ctx, "sh", "-c", cmd)
		if err != nil || !strings.Contains(res.Stdout, want) {
			t.Errorf("%s: want %q, got %q %q (%v)", cmd, want, res.Stdout, res.Stderr, err)
		}
	}

	// Read the live container back and compare the extras.
	back, err := ctr.Spec(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := back.EngineConfig()
	if err != nil {
		t.Fatal(err)
	}
	h := cfg.HostConfig
	if *h.PidsLimit != 64 || h.Ulimits[0].Soft != 1111 || h.ShmSize != 32*ck.MiB || h.LogConfig.Config["max-size"] != "1m" {
		t.Fatalf("live round trip lost extras: %+v", h)
	}
}

func TestStackSecretsConfigsBuildSecret(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/token", []byte("tok-123"), 0o600); err != nil {
		t.Fatal(err)
	}
	name := unique("cksec")
	app := ck.NewContainer("app").
		Image(name+"/app:dev").
		Build(ck.NewImageBuild("").
			BuildSecret("buildtok", "token").
			Dockerfile(ck.NewDockerfile().
				Syntax("docker/dockerfile:1").
				From(alpine).
				RunWithMount("type=secret,id=buildtok", "cp /run/secrets/buildtok /baked"))).
		Command("sh", "-c", "cat /baked /run/secrets/token /etc/app.conf; echo; sleep 300").
		UseSecret("token", "").
		UseConfig("appconf", "/etc/app.conf").
		Ulimit("nofile", 4096, 4096)
	proj := ck.NewProject(name).WorkingDir(dir).
		SecretFile("token", "token").
		ConfigContent("appconf", "|conf-ok").
		Service(app)
	stack, err := cli.Stacks().Bind(proj)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stack.Down(context.Background(), ck.StackDownOptions{RemoveImages: true}) })
	if err := stack.Up(ctx, ck.StackUpOptions{Build: true, Wait: true, WaitTimeout: time.Minute}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	var out, errOut bytes.Buffer
	if err := stack.Logs(ctx, &out, &errOut, ck.StackLogOptions{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "tok-123tok-123|conf-ok") {
		t.Fatalf("logs %q, stderr %q", out.String(), errOut.String())
	}
	ctr, err := stack.Container(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if res, _ := ctr.Exec(ctx, "sh", "-c", "ulimit -n"); strings.TrimSpace(res.Stdout) != "4096" {
		t.Fatalf("ulimit in service: %q", res.Stdout)
	}
}

func TestShellAndAttachTerminal(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	ctr, err := cli.Containers().Run(ctx, ck.NewContainer(unique("ck-tty")).Image(alpine).
		Command("sh").TTY().StdinOpen())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ctr.Remove(context.Background(), true) })

	in, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	// Keep stdin open until the shell exits: a TTY exec ends on stdin EOF.
	defer w.Close()
	go w.WriteString("echo tty-$((40+2))\nexit 3\n")
	var out bytes.Buffer
	tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	code, err := ctr.Shell(tctx, in, &out)
	if err != nil {
		t.Fatal(err)
	}
	if code != 3 || !strings.Contains(out.String(), "tty-42") {
		t.Fatalf("shell: code=%d out=%q", code, out.String())
	}

	in2, w2, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in2.Close()
	defer w2.Close()
	go w2.WriteString("echo attached-$((1+1))\nexit 0\n")
	var out2 bytes.Buffer
	if err := ctr.AttachTerminal(tctx, in2, &out2); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out2.String(), "attached-2") {
		t.Fatalf("attach: out=%q", out2.String())
	}
}

//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	ck "github.com/aptstacks/containerkit"
)

const dindImage = "docker:29-dind"

// dindNode is a Docker daemon running in a privileged container, reachable
// from the test through a published port and from other nodes by address.
type dindNode struct {
	cli  *ck.Client
	ctr  *ck.Container
	addr string // address on the shared network
}

func freePort(t *testing.T) uint16 {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return uint16(l.Addr().(*net.TCPAddr).Port)
}

func startDinD(t *testing.T, host *ck.Client, network, name string) *dindNode {
	t.Helper()
	ctx := t.Context()
	port := freePort(t)
	ctr, err := host.Containers().Run(ctx, ck.NewContainer(name).
		Image(dindImage).
		Privileged().
		Env("DOCKER_TLS_CERTDIR", "").
		Command("--host=tcp://0.0.0.0:2375", "--tls=false").
		PortOnIP("127.0.0.1", port, 2375).
		Network(network))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ctr.Remove(context.Background(), true) })

	cli, err := ck.NewDialer().Host("tcp://127.0.0.1:" + itoa(int(port))).Connect()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cli.Close() })
	deadline := time.Now().Add(90 * time.Second)
	for {
		if err = cli.Ping(ctx); err == nil {
			break
		}
		if time.Now().After(deadline) {
			var logs bytes.Buffer
			ctr.Logs(context.Background(), &logs, &logs, ck.ContainerLogsOptions{ShowStdout: true, ShowStderr: true, Tail: "30"})
			t.Fatalf("dind %s never answered: %v\n%s", name, err, logs.String())
		}
		time.Sleep(500 * time.Millisecond)
	}
	info, err := ctr.Inspect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ep := info.NetworkSettings.Networks[network]
	if ep == nil {
		t.Fatalf("dind %s is not on %s", name, network)
	}
	return &dindNode{cli: cli, ctr: ctr, addr: ep.IPAddress.String()}
}

// ensureImage pulls ref unless the daemon already has it, which keeps
// repeated runs clear of registry rate limits.
func ensureImage(ctx context.Context, cli *ck.Client, ref string) error {
	if ok, err := cli.Images().Exists(ctx, ref); err != nil || ok {
		return err
	}
	return cli.Images().Pull(ctx, ref, ck.ImagePullOptions{}, nil)
}

func itoa(n int) string {
	var b [20]byte
	i := len(b)
	for n >= 10 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	i--
	b[i] = byte('0' + n)
	return string(b[i:])
}

// seedImage copies an image from the host daemon into a node with Save and
// Load, so the node needs no registry access for it.
func seedImage(t *testing.T, host *ck.Client, node *ck.Client, ref string) {
	t.Helper()
	ctx := t.Context()
	if err := ensureImage(ctx, host, ref); err != nil {
		t.Fatal(err)
	}
	r, err := host.Images().Save(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := node.Images().Load(ctx, r); err != nil {
		t.Fatal(err)
	}
	if ok, err := node.Images().Exists(ctx, ref); err != nil || !ok {
		t.Fatalf("%s not loaded into node: %v", ref, err)
	}
}

// waitFor polls cond until it returns true or the timeout passes.
func waitFor(t *testing.T, timeout time.Duration, what string, cond func() (bool, error)) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		ok, err := cond()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s (last error: %v)", what, err)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// TestSwarmInDinD runs a two-node swarm inside Docker-in-Docker, so the host
// daemon never joins a swarm.
func TestSwarmInDinD(t *testing.T) {
	host := connect(t)
	ctx := t.Context()
	if err := ensureImage(ctx, host, dindImage); err != nil {
		t.Skipf("cannot pull %s: %v", dindImage, err)
	}
	netName := unique("ck-dind")
	if _, err := host.Networks().Create(ctx, netName, ck.NetworkCreateOptions{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { host.Networks().Remove(context.Background(), netName) })

	mgr := startDinD(t, host, netName, unique("ck-mgr"))
	wrk := startDinD(t, host, netName, unique("ck-wrk"))
	seedImage(t, host, mgr.cli, alpine)
	seedImage(t, host, wrk.cli, alpine)
	sw := mgr.cli.Swarm()

	// Before init, swarm calls fail with a typed error.
	if _, err := sw.Inspect(ctx); !ck.IsUnavailableError(err) {
		t.Fatalf("inspect before init: want unavailable, got %v", err)
	}

	if _, err := sw.Init(ctx, ck.SwarmInitOptions{ListenAddr: "0.0.0.0:2377", AdvertiseAddr: mgr.addr}); err != nil {
		t.Fatal(err)
	}
	cluster, err := sw.Inspect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cluster.Swarm.JoinTokens.Worker == "" {
		t.Fatal("no worker join token")
	}

	t.Run("join", func(t *testing.T) {
		if err := wrk.cli.Swarm().Join(ctx, ck.SwarmJoinOptions{
			ListenAddr:  "0.0.0.0:2377",
			RemoteAddrs: []string{mgr.addr + ":2377"},
			JoinToken:   cluster.Swarm.JoinTokens.Worker,
		}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, 30*time.Second, "two ready nodes", func() (bool, error) {
			nodes, err := sw.Nodes().List(ctx, ck.NodeListOptions{})
			if err != nil {
				return false, err
			}
			ready := 0
			for _, n := range nodes.Items {
				if n.Status.State == "ready" {
					ready++
				}
			}
			return ready == 2, nil
		})
		// A worker can't run manager-only calls.
		if _, err := wrk.cli.Swarm().Nodes().List(ctx, ck.NodeListOptions{}); !ck.IsUnavailableError(err) {
			t.Fatalf("worker node list: want unavailable, got %v", err)
		}
	})

	t.Run("update and autolock", func(t *testing.T) {
		before, err := sw.Inspect(ctx)
		if err != nil {
			t.Fatal(err)
		}
		spec := before.Swarm.Spec
		spec.EncryptionConfig.AutoLockManagers = true
		if err := sw.Update(ctx, ck.SwarmUpdateOptions{Version: before.Swarm.Version, Spec: spec, RotateWorkerToken: true}); err != nil {
			t.Fatal(err)
		}
		after, err := sw.Inspect(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if after.Swarm.JoinTokens.Worker == before.Swarm.JoinTokens.Worker {
			t.Fatal("worker token was not rotated")
		}
		key, err := sw.UnlockKey(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if key.Key == "" {
			t.Fatal("autolock enabled but no unlock key")
		}
		// The swarm is not locked, so unlocking is refused.
		if err := sw.Unlock(ctx, key.Key); err == nil {
			t.Fatal("unlock of an unlocked swarm succeeded")
		}
		// A stale version is a conflict-style error from the daemon.
		if err := sw.Update(ctx, ck.SwarmUpdateOptions{Version: before.Swarm.Version, Spec: spec}); err == nil {
			t.Fatal("update with a stale version succeeded")
		}
	})

	t.Run("nodes", func(t *testing.T) {
		nodes, err := sw.Nodes().List(ctx, ck.NodeListOptions{Filters: ck.Filters{}.Add("role", "worker")})
		if err != nil {
			t.Fatal(err)
		}
		if len(nodes.Items) != 1 {
			t.Fatalf("want 1 worker, got %d", len(nodes.Items))
		}
		id := nodes.Items[0].ID
		n, err := sw.Nodes().Inspect(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		spec := n.Node.Spec
		spec.Labels = map[string]string{"tier": "batch"}
		if err := sw.Nodes().Update(ctx, id, ck.NodeUpdateOptions{Version: n.Node.Version, Spec: spec}); err != nil {
			t.Fatal(err)
		}
		labelled, err := sw.Nodes().List(ctx, ck.NodeListOptions{Filters: ck.Filters{}.Add("node.label", "tier=batch")})
		if err != nil {
			t.Fatal(err)
		}
		if len(labelled.Items) != 1 || labelled.Items[0].ID != id {
			t.Fatalf("label filter found %d nodes", len(labelled.Items))
		}
		// A live node can't be removed without force.
		if err := sw.Nodes().Remove(ctx, id, false); err == nil {
			t.Fatal("removed a live node without force")
		}
	})

	t.Run("secrets and configs", func(t *testing.T) {
		sec, err := sw.Secrets().Create(ctx, ck.SecretCreateOptions{Spec: ck.SecretSpec{
			Annotations: ck.SwarmAnnotations{Name: "db-pass", Labels: map[string]string{"app": "shop"}},
			Data:        []byte("hunter2"),
		}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sw.Secrets().Create(ctx, ck.SecretCreateOptions{Spec: ck.SecretSpec{
			Annotations: ck.SwarmAnnotations{Name: "db-pass"}, Data: []byte("x"),
		}}); !ck.IsConflictError(err) {
			t.Fatalf("duplicate secret: want conflict, got %v", err)
		}
		got, err := sw.Secrets().Inspect(ctx, sec.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Secret.Spec.Data != nil {
			t.Fatal("daemon returned secret data")
		}
		spec := got.Secret.Spec
		spec.Labels = map[string]string{"app": "shop", "rotated": "no"}
		if err := sw.Secrets().Update(ctx, sec.ID, ck.SecretUpdateOptions{Version: got.Secret.Version, Spec: spec}); err != nil {
			t.Fatal(err)
		}
		list, err := sw.Secrets().List(ctx, ck.SecretListOptions{Filters: ck.Filters{}.Add("label", "rotated=no")})
		if err != nil {
			t.Fatal(err)
		}
		if len(list.Items) != 1 {
			t.Fatalf("secret label filter found %d", len(list.Items))
		}

		cfg, err := sw.Configs().Create(ctx, ck.ConfigCreateOptions{Spec: ck.ConfigSpec{
			Annotations: ck.SwarmAnnotations{Name: "app-conf"},
			Data:        []byte("mode=prod\n"),
		}})
		if err != nil {
			t.Fatal(err)
		}
		gotCfg, err := sw.Configs().Inspect(ctx, cfg.ID)
		if err != nil {
			t.Fatal(err)
		}
		if string(gotCfg.Config.Spec.Data) != "mode=prod\n" {
			t.Fatalf("config data = %q", gotCfg.Config.Spec.Data)
		}
		cspec := gotCfg.Config.Spec
		cspec.Labels = map[string]string{"env": "prod"}
		if err := sw.Configs().Update(ctx, cfg.ID, ck.ConfigUpdateOptions{Version: gotCfg.Config.Version, Spec: cspec}); err != nil {
			t.Fatal(err)
		}
		clist, err := sw.Configs().List(ctx, ck.ConfigListOptions{Filters: ck.Filters{}.Add("label", "env=prod")})
		if err != nil {
			t.Fatal(err)
		}
		if len(clist.Items) != 1 {
			t.Fatalf("config label filter found %d", len(clist.Items))
		}

		if err := sw.Secrets().Remove(ctx, sec.ID); err != nil {
			t.Fatal(err)
		}
		if err := sw.Configs().Remove(ctx, cfg.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := sw.Secrets().Inspect(ctx, sec.ID); !ck.IsNotFoundError(err) {
			t.Fatalf("removed secret: want not found, got %v", err)
		}
		if _, err := sw.Configs().Inspect(ctx, cfg.ID); !ck.IsNotFoundError(err) {
			t.Fatalf("removed config: want not found, got %v", err)
		}
	})

	t.Run("services and tasks", func(t *testing.T) {
		spec := ck.NewContainer("ticker").
			Image(alpine).
			Command("sh", "-c", "echo ready-$HOSTNAME; sleep 300").
			Env("MODE", "swarm").
			Label("app", "shop").
			Replicas(2)
		svcSpec, err := spec.SwarmServiceSpec()
		if err != nil {
			t.Fatal(err)
		}
		created, err := sw.Services().Create(ctx, ck.ServiceCreateOptions{Spec: svcSpec})
		if err != nil {
			t.Fatal(err)
		}
		byService := ck.TaskListOptions{Filters: ck.Filters{}.Add("service", created.ID).Add("desired-state", "running")}
		var tasks ck.TaskListResult
		waitFor(t, 60*time.Second, "two running tasks", func() (bool, error) {
			tasks, err = sw.Tasks().List(ctx, byService)
			if err != nil {
				return false, err
			}
			running := 0
			for _, tk := range tasks.Items {
				if tk.Status.State == "running" {
					running++
				}
			}
			return running == 2, nil
		})
		nodesUsed := map[string]bool{}
		for _, tk := range tasks.Items {
			nodesUsed[tk.NodeID] = true
		}
		if len(nodesUsed) != 2 {
			t.Fatalf("replicas landed on %d nodes, want both", len(nodesUsed))
		}

		tk, err := sw.Tasks().Inspect(ctx, tasks.Items[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		if tk.Task.ServiceID != created.ID {
			t.Fatal("task belongs to another service")
		}

		logs := readAllLogs(t, func() (io.ReadCloser, error) {
			return sw.Services().Logs(ctx, created.ID, ck.ServiceLogsOptions{ShowStdout: true})
		}, "ready-")
		if strings.Count(logs, "ready-") < 2 {
			t.Fatalf("service logs: %q", logs)
		}
		tlogs := readAllLogs(t, func() (io.ReadCloser, error) {
			return sw.Tasks().Logs(ctx, tasks.Items[0].ID, ck.TaskLogsOptions{ShowStdout: true})
		}, "ready-")
		if strings.Count(tlogs, "ready-") != 1 {
			t.Fatalf("task logs: %q", tlogs)
		}

		// The daemon's copy maps back to the spec that created it.
		svc, err := sw.Services().Inspect(ctx, created.ID)
		if err != nil {
			t.Fatal(err)
		}
		back := ck.ContainerSpecFromSwarm(svc.Service.Spec)
		backSvc, err := back.ServiceConfig("")
		if err != nil {
			t.Fatal(err)
		}
		if backSvc.Image != alpine || backSvc.Environment["MODE"] == nil || *backSvc.Environment["MODE"] != "swarm" ||
			backSvc.Deploy == nil || backSvc.Deploy.Replicas == nil || *backSvc.Deploy.Replicas != 2 {
			t.Fatalf("round trip lost settings: %+v", backSvc)
		}

		// Scale down through Update and watch a task go away.
		upd, err := back.Replicas(1).SwarmServiceSpec()
		if err != nil {
			t.Fatal(err)
		}
		upd.Name = svc.Service.Spec.Name
		if _, err := sw.Services().Update(ctx, created.ID, ck.ServiceUpdateOptions{Version: svc.Service.Version, Spec: upd}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, 60*time.Second, "one running task", func() (bool, error) {
			tasks, err := sw.Tasks().List(ctx, byService)
			return err == nil && len(tasks.Items) == 1, err
		})

		list, err := sw.Services().List(ctx, ck.ServiceListOptions{Filters: ck.Filters{}.Add("name", "ticker")})
		if err != nil {
			t.Fatal(err)
		}
		if len(list.Items) != 1 {
			t.Fatalf("service name filter found %d", len(list.Items))
		}
		if err := sw.Services().Remove(ctx, created.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := sw.Services().Inspect(ctx, created.ID); !ck.IsNotFoundError(err) {
			t.Fatalf("removed service: want not found, got %v", err)
		}
	})

	t.Run("leave", func(t *testing.T) {
		if err := wrk.cli.Swarm().Leave(ctx, false); err != nil {
			t.Fatal(err)
		}
		// The last manager can't leave without force.
		if err := sw.Leave(ctx, false); err == nil {
			t.Fatal("last manager left without force")
		}
		if err := sw.Leave(ctx, true); err != nil {
			t.Fatal(err)
		}
		if _, err := sw.Inspect(ctx); !ck.IsUnavailableError(err) {
			t.Fatalf("inspect after leave: want unavailable, got %v", err)
		}
	})
}

// readAllLogs reads a finite log stream, retrying until it contains want.
func readAllLogs(t *testing.T, open func() (io.ReadCloser, error), want string) string {
	t.Helper()
	var out string
	waitFor(t, 30*time.Second, "logs containing "+want, func() (bool, error) {
		rc, err := open()
		if err != nil {
			return false, err
		}
		defer rc.Close()
		var stdout, stderr bytes.Buffer
		if err := ck.Demux(&stdout, &stderr, rc); err != nil {
			return false, err
		}
		out = stdout.String()
		return strings.Contains(out, want), nil
	})
	return out
}

// TestPluginsInDinD installs a managed plugin inside Docker-in-Docker so the
// host daemon is left untouched.
func TestPluginsInDinD(t *testing.T) {
	host := connect(t)
	ctx := t.Context()
	if err := ensureImage(ctx, host, dindImage); err != nil {
		t.Skipf("cannot pull %s: %v", dindImage, err)
	}
	netName := unique("ck-dindp")
	if _, err := host.Networks().Create(ctx, netName, ck.NetworkCreateOptions{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { host.Networks().Remove(context.Background(), netName) })
	node := startDinD(t, host, netName, unique("ck-plug"))
	pl := node.cli.Plugins()

	const ref = "vieux/sshfs:latest"
	if err := pl.Install(ctx, ref, ck.PluginInstallOptions{RemoteRef: ref, AcceptAllPermissions: true, Disabled: true}); err != nil {
		t.Skipf("plugin install needs Docker Hub: %v", err)
	}
	got, err := pl.Inspect(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	if got.Plugin.Enabled {
		t.Fatal("installed disabled but plugin is enabled")
	}
	if err := pl.Set(ctx, ref, "DEBUG=1"); err != nil {
		t.Fatal(err)
	}
	got, err = pl.Inspect(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	if !containsString(got.Plugin.Settings.Env, "DEBUG=1") {
		t.Fatalf("setting not applied: %v", got.Plugin.Settings.Env)
	}
	if err := pl.Upgrade(ctx, ref, ck.PluginUpgradeOptions{RemoteRef: ref, AcceptAllPermissions: true}); err != nil {
		t.Fatal(err)
	}
	if err := pl.Enable(ctx, ref, ck.PluginEnableOptions{}); err != nil {
		t.Fatal(err)
	}
	enabled, err := pl.List(ctx, ck.PluginListOptions{Filters: ck.Filters{}.Add("enabled", "true")})
	if err != nil {
		t.Fatal(err)
	}
	if len(enabled.Items) != 1 {
		t.Fatalf("want 1 enabled plugin, got %d", len(enabled.Items))
	}
	// An enabled plugin can't be removed or upgraded.
	if err := pl.Remove(ctx, ref, ck.PluginRemoveOptions{}); err == nil {
		t.Fatal("removed an enabled plugin")
	}
	if err := pl.Upgrade(ctx, ref, ck.PluginUpgradeOptions{RemoteRef: ref, AcceptAllPermissions: true}); err == nil {
		t.Fatal("upgraded an enabled plugin")
	}
	if err := pl.Disable(ctx, ref, ck.PluginDisableOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := pl.Remove(ctx, ref, ck.PluginRemoveOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := pl.Inspect(ctx, ref); !ck.IsNotFoundError(err) {
		t.Fatalf("removed plugin: want not found, got %v", err)
	}
	// Pushing to a registry that doesn't resolve fails, and the error is wrapped.
	if err := pl.Push(ctx, "nope.invalid/x:1", ck.PluginPushOptions{}); err == nil || ck.KindOf(err) == ck.KindUnknown {
		t.Fatalf("push: want typed error, got %v", err)
	}
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

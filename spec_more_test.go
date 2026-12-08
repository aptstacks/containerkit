package containerkit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"
)

func fullSpec() *ContainerSpec {
	return NewContainer("full").Image("alpine").
		DomainName("example.test").
		VolumesFrom("data:ro").
		DNS("1.1.1.1").DNSOption("ndots:2").DNSSearch("svc.local").
		GroupAdd("audio").
		Logging("json-file", map[string]string{"max-size": "10m"}).
		ShmSize(128*MiB).MemoryReservation(64*MiB).MemorySwap(512*MiB).MemorySwappiness(10).
		CPUShares(512).CPUPeriod(100000).CPUQuota(50000).CPUSet("0").
		PidsLimit(100).OOMScoreAdj(-100).OOMKillDisable().
		BlkioWeight(300).BlkioWeightDevice("/dev/sda", 200).BlkioReadBps("/dev/sda", 1<<20).BlkioWriteIOps("/dev/sda", 100).
		Ulimit("nofile", 1024, 2048).
		Sysctl("net.core.somaxconn", "1024").
		SecurityOpt("no-new-privileges:true").
		Device("/dev/fuse", "", "").DeviceCgroupRule("c 10:229 rwm").
		GPUs(-1).
		IpcMode("shareable").PidMode("host").UTSMode("host").CgroupnsMode("host").CgroupParent("/ck").
		Runtime("runc-alt").
		Annotation("org.test", "1").
		Umask(0o022).
		TmpfsWithOptions("/scratch", "size=64m,mode=1777")
}

func TestExtraEngineRoundTrip(t *testing.T) {
	cfg, err := fullSpec().EngineConfig()
	if err != nil {
		t.Fatal(err)
	}
	h := cfg.HostConfig
	if h.ShmSize != 128*MiB || *h.PidsLimit != 100 || h.Ulimits[0].Hard != 2048 || h.DNS[0].String() != "1.1.1.1" ||
		h.LogConfig.Type != "json-file" || h.DeviceRequests[0].Count != -1 || h.Tmpfs["/scratch"] != "size=64m,mode=1777" ||
		h.BlkioDeviceReadBps[0].Rate != 1<<20 || h.Sysctls["net.core.somaxconn"] != "1024" || cfg.Config.Domainname != "example.test" {
		t.Fatalf("engine extras missing: %+v", h)
	}
	back := ContainerSpecFromEngine("full", cfg.Config, cfg.HostConfig, cfg.NetworkingConfig)
	again, err := back.EngineConfig()
	if err != nil {
		t.Fatal(err)
	}
	if again.HostConfig.ShmSize != h.ShmSize || *again.HostConfig.PidsLimit != 100 || len(again.HostConfig.Devices) != 1 ||
		again.HostConfig.Runtime != "runc-alt" || again.HostConfig.PidMode != "host" {
		t.Fatalf("engine round trip lost extras: %+v", again.HostConfig)
	}
}

func TestExtraComposeRoundTripAndLoad(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "token.txt"), []byte("s3cret"), 0o600)
	svc := fullSpec().
		UseSecret("token", "").UseConfig("app", "/etc/app.conf").
		PullPolicy(PullMissing).ContainerName("full-1").
		PostStart("root", "echo", "hi").PreStop("", "sync").
		Watch("./src", WatchSync, "/app/src", "node_modules").
		Reserve(0.25, 64*MiB).PlacementConstraint("node.role==manager").
		UseModel("llm").
		Build(NewImageBuild(".").Dockerfile(NewDockerfile().From("alpine")).
			BuildSecret("npmrc", "token.txt").SSH("default", "").CacheFrom("type=local,src=/tmp/c").AdditionalContext("assets", "./assets"))
	p := NewProject("extras").WorkingDir(dir).
		SecretFile("token", "token.txt").
		ConfigContent("app", "debug=true").
		Model("llm", "ai/smollm2").
		Service(NewContainer("data").Image("alpine")).
		Service(svc)
	out, err := p.YAML()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "compose.yaml")
	os.WriteFile(path, out, 0o644)
	loaded, err := loader.LoadWithContext(t.Context(), types.ConfigDetails{
		WorkingDir: dir, ConfigFiles: []types.ConfigFile{{Filename: path}}, Environment: types.Mapping{},
	}, func(o *loader.Options) { o.SetProjectName("extras", true); o.SkipResolveEnvironment = true })
	if err != nil {
		t.Fatalf("compose-go rejected YAML: %v\n%s", err, out)
	}
	got := loaded.Services["full"]
	if got.ContainerName != "full-1" || got.ShmSize != types.UnitBytes(128*MiB) || got.Ulimits["nofile"].Hard != 2048 ||
		len(got.Secrets) != 1 || got.Configs[0].Target != "/etc/app.conf" || got.Develop == nil ||
		got.Deploy.Resources.Reservations.MemoryBytes != types.UnitBytes(64*MiB) || len(got.Build.Secrets) != 1 ||
		got.Logging.Driver != "json-file" || got.PidsLimit != 100 {
		t.Fatalf("loaded service lost extras:\n%s", out)
	}
	if _, ok := loaded.Secrets["npmrc"]; !ok {
		t.Error("build secret not declared on project")
	}
	if !strings.Contains(string(out), "smollm2") {
		t.Error("model missing")
	}

	// Loaded service back to a spec and to YAML again: same service.
	back := ContainerSpecFromService(got)
	svc2, err := back.ServiceConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := yamlOf(got)
	b, _ := yamlOf(svc2)
	if a != b {
		t.Fatalf("compose round trip differs:\n%s\n---\n%s", a, b)
	}
}

func TestExtraRuntimeChecks(t *testing.T) {
	if _, err := NewContainer("a").Image("x").UseSecret("s", "").EngineConfig(); err == nil || !strings.Contains(err.Error(), "UseSecret is Compose only") {
		t.Errorf("got %v", err)
	}
	if _, err := NewContainer("a").Image("x").ConsoleSize(10, 10).ServiceConfig(""); err == nil || !strings.Contains(err.Error(), "ConsoleSize is Engine only") {
		t.Errorf("got %v", err)
	}
	if _, err := NewContainer("a").Image("x").NetworkMode("host").Network("n").EngineConfig(); err == nil {
		t.Error("NetworkMode with Network should fail")
	}
	if _, err := NewContainer("a").Image("x").Device("/dev/fuse", "", "").SwarmServiceSpec(); err == nil {
		t.Error("Device should fail for swarm")
	}
	if _, err := NewContainer("a").Image("x").MemoryReservation(MiB).Reserve(0, 2*MiB).ServiceConfig(""); err == nil {
		t.Error("conflicting memory reservations should fail")
	}
	if _, err := NewProject("p").Service(NewContainer("a").Image("x").UseSecret("ghost", "")).YAML(); err == nil || !strings.Contains(err.Error(), "undeclared secret") {
		t.Errorf("got %v", err)
	}
	spec, err := NewContainer("a").Image("x").DeployGlobal().PidsLimit(5).Reserve(1, GiB).PlacementConstraint("node.role==worker").SwarmServiceSpec()
	if err != nil {
		t.Fatal(err)
	}
	if spec.Mode.Global == nil || spec.TaskTemplate.Resources.Limits.Pids != 5 || spec.TaskTemplate.Placement.Constraints[0] != "node.role==worker" {
		t.Fatalf("swarm extras: %+v", spec)
	}
	if b := ContainerSpecFromSwarm(spec); b.x.deployMode != "global" || *b.x.pidsLimit != 5 {
		t.Fatal("swarm round trip")
	}
}

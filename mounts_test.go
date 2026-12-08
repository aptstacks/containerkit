package containerkit

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/moby/moby/api/types/mount"
)

func mountSpecFixture() *ContainerSpec {
	return NewContainer("m").Image("alpine").
		BindMount(NewBindMount("/srv/site", "/site").ReadOnly().Relabel(RelabelPrivate)).
		VolumeMount(NewVolumeMount("shared", "/shared").Relabel(RelabelShared)).
		BindMount(NewBindMount("/srv/logs", "/logs").Propagation(PropagateRShared).CreateHostPath()).
		BindMount(NewBindMount("/srv/ro", "/ro").ReadOnlyNonRecursive()).
		VolumeMount(NewVolumeMount("data", "/data").NoCopy().Subpath("app").Label("team", "web")).
		TmpfsMount(NewTmpfsMount("/tmp").Size(64 * MiB).Mode(0o1777)).
		ImageMount(NewImageMount("busybox:latest", "/tools").Subpath("bin"))
}

func TestMountsEngine(t *testing.T) {
	spec := mountSpecFixture().
		VolumeMount(NewVolumeMount("nfs", "/nfs").Driver("local").DriverOpt("type", "nfs")).
		TmpfsMount(NewTmpfsMount("/run/x").Flag("noexec").Option("nr_inodes", "1k"))
	cfg, err := spec.EngineConfig()
	if err != nil {
		t.Fatal(err)
	}
	wantBinds := []string{"/srv/site:/site:ro,Z", "shared:/shared:rw,z"}
	if !slices.Equal(cfg.HostConfig.Binds, wantBinds) {
		t.Errorf("binds = %v, want %v", cfg.HostConfig.Binds, wantBinds)
	}
	byTarget := map[string]mount.Mount{}
	for _, m := range cfg.HostConfig.Mounts {
		byTarget[m.Target] = m
	}
	if o := byTarget["/logs"].BindOptions; o == nil || o.Propagation != mount.PropagationRShared || !o.CreateMountpoint {
		t.Errorf("/logs bind options: %+v", o)
	}
	if m := byTarget["/ro"]; !m.ReadOnly || m.BindOptions == nil || !m.BindOptions.ReadOnlyNonRecursive {
		t.Errorf("/ro: %+v", m)
	}
	if o := byTarget["/data"].VolumeOptions; o == nil || !o.NoCopy || o.Subpath != "app" || o.Labels["team"] != "web" {
		t.Errorf("/data volume options: %+v", o)
	}
	if o := byTarget["/nfs"].VolumeOptions; o == nil || o.DriverConfig == nil || o.DriverConfig.Options["type"] != "nfs" {
		t.Errorf("/nfs driver: %+v", o)
	}
	if o := byTarget["/tmp"].TmpfsOptions; o == nil || o.SizeBytes != 64*MiB || o.Mode != 0o1777 {
		t.Errorf("/tmp tmpfs options: %+v", o)
	}
	if o := byTarget["/run/x"].TmpfsOptions; o == nil || !reflect.DeepEqual(o.Options, [][]string{{"noexec"}, {"nr_inodes", "1k"}}) {
		t.Errorf("/run/x tmpfs flags: %+v", o)
	}
	if m := byTarget["/tools"]; m.Type != mount.TypeImage || m.Source != "busybox:latest" || m.ImageOptions.Subpath != "bin" {
		t.Errorf("/tools image mount: %+v", m)
	}

	back := ContainerSpecFromEngine("m", cfg.Config, cfg.HostConfig, cfg.NetworkingConfig)
	if err := back.Validate(); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sortedMounts(back.mounts), sortedMounts(spec.mounts)) {
		t.Errorf("engine round trip:\n got %+v\nwant %+v", sortedMounts(back.mounts), sortedMounts(spec.mounts))
	}
}

func TestMountsComposeRoundTripAndLoad(t *testing.T) {
	dir := t.TempDir()
	spec := mountSpecFixture()
	svc, err := spec.ServiceConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	back := ContainerSpecFromService(svc)
	// Compose has no CreateHostPath switch (it always creates) and keeps
	// tmpfs size and mode as Engine tmpfs options.
	want := slices.DeleteFunc(slices.Clone(spec.mounts), func(m mountSpec) bool { return m.kind == mountTmpfs })
	for i := range want {
		want[i].createHostPath = false
	}
	if !reflect.DeepEqual(sortedMounts(back.mounts), sortedMounts(want)) {
		t.Errorf("compose round trip:\n got %+v\nwant %+v", sortedMounts(back.mounts), sortedMounts(want))
	}
	if back.x.tmpfsOpts["/tmp"] != "size=67108864,mode=1777" {
		t.Errorf("tmpfs options: %q", back.x.tmpfsOpts["/tmp"])
	}

	out, err := NewProject("mnt").WorkingDir(dir).Service(spec).YAML()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "compose.yaml")
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := loader.LoadWithContext(t.Context(), types.ConfigDetails{
		WorkingDir:  dir,
		ConfigFiles: []types.ConfigFile{{Filename: path}},
		Environment: types.Mapping{},
	}, func(o *loader.Options) { o.SetProjectName("mnt", true); o.SkipResolveEnvironment = true })
	if err != nil {
		t.Fatalf("compose-go rejected our YAML: %v\n%s", err, out)
	}
	selinux := map[string]string{}
	for _, v := range loaded.Services["m"].Volumes {
		if v.Bind != nil {
			selinux[v.Target] = v.Bind.SELinux
		}
	}
	if selinux["/site"] != "Z" || selinux["/shared"] != "z" {
		t.Errorf("selinux after load: %v\n%s", selinux, out)
	}
}

func TestMountsSwarm(t *testing.T) {
	plain := NewContainer("svc").Image("alpine").
		BindMount(NewBindMount("/srv", "/srv").Propagation(PropagateRSlave)).
		VolumeMount(NewVolumeMount("data", "/data").NoCopy())
	ss, err := plain.SwarmServiceSpec()
	if err != nil {
		t.Fatal(err)
	}
	back := ContainerSpecFromSwarm(ss)
	if !reflect.DeepEqual(sortedMounts(back.mounts), sortedMounts(plain.mounts)) {
		t.Errorf("swarm round trip:\n got %+v\nwant %+v", back.mounts, plain.mounts)
	}

	_, err = NewContainer("svc").Image("alpine").
		BindMount(NewBindMount("/srv", "/srv").Relabel(RelabelShared)).
		SwarmServiceSpec()
	if err == nil || !strings.Contains(err.Error(), "Relabel") {
		t.Errorf("swarm relabel: %v", err)
	}
}

func TestMountErrors(t *testing.T) {
	spec := NewContainer("bad").Image("alpine").
		BindMount(NewBindMount("/a", "/a").Relabel("q")).
		VolumeMount(NewVolumeMount("v", "/v").Relabel(RelabelShared).Subpath("x")).
		BindMount(NewBindMount("/b", "/b").Relabel(RelabelPrivate).NonRecursive()).
		BindMount(NewBindMount("/c", "/c").Propagation("sideways")).
		BindMount(NewBindMount("/d", "/d").ReadOnlyNonRecursive().ReadOnlyForceRecursive()).
		TmpfsMount(NewTmpfsMount("relative")).
		ImageMount(NewImageMount("", "/img")).
		BindMount(nil)
	err := spec.Validate()
	if err == nil {
		t.Fatal("want errors")
	}
	for _, want := range []string{
		`unknown SELinux relabel "q"`,
		"Relabel cannot be combined with Subpath",
		"Relabel cannot be combined with the non-recursive options",
		`unknown propagation "sideways"`,
		"ReadOnlyNonRecursive and ReadOnlyForceRecursive cannot be combined",
		`target "relative" must be an absolute container path`,
		"source is empty",
		"BindMount: nil mount",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%v", want, err)
		}
	}

	for name, spec := range map[string]*ContainerSpec{
		"Compose cannot combine Relabel with Propagation": NewContainer("c").Image("alpine").
			BindMount(NewBindMount("/a", "/a").Relabel(RelabelShared).Propagation(PropagateShared)),
		"Compose cannot combine Relabel with NoCopy": NewContainer("c").Image("alpine").
			VolumeMount(NewVolumeMount("v", "/v").Relabel(RelabelShared).NoCopy()),
		"Driver is Engine only": NewContainer("c").Image("alpine").
			VolumeMount(NewVolumeMount("v", "/v").Driver("local")),
		"Flag and Option are Engine only": NewContainer("c").Image("alpine").
			TmpfsMount(NewTmpfsMount("/t").Flag("noexec")),
	} {
		if _, err := spec.ServiceConfig(""); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("compose: want %q, got %v", name, err)
		}
	}
}

func TestMountBuilderIsCopied(t *testing.T) {
	b := NewVolumeMount("v", "/v").Label("a", "1")
	spec := NewContainer("c").Image("alpine").VolumeMount(b)
	b.Label("a", "2").ReadOnly()
	if m := spec.mounts[0]; m.labels["a"] != "1" || m.readOnly {
		t.Errorf("spec changed with the builder: %+v", m)
	}
}

func TestCapabilities(t *testing.T) {
	spec := NewContainer("c").Image("alpine").
		CapDrop(CapAll).
		CapAdd(CapNetBindService, CapChown, "cap_sys_time")
	cfg, err := spec.EngineConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.HostConfig.CapAdd, []string{"NET_BIND_SERVICE", "CHOWN", "cap_sys_time"}) ||
		!slices.Equal(cfg.HostConfig.CapDrop, []string{"ALL"}) {
		t.Errorf("caps: add %v drop %v", cfg.HostConfig.CapAdd, cfg.HostConfig.CapDrop)
	}
	err = NewContainer("c").Image("alpine").CapAdd("NET ADMIN", "").Validate()
	if err == nil || !strings.Contains(err.Error(), `CapAdd: invalid capability "NET ADMIN"`) ||
		!strings.Contains(err.Error(), `CapAdd: invalid capability ""`) {
		t.Errorf("invalid caps: %v", err)
	}
}

func TestEnvMap(t *testing.T) {
	spec := NewContainer("c").Image("alpine").
		Env("FIRST", "1").
		EnvMap(map[string]string{"B": "2", "A": "1", "FIRST": "override"})
	if got := spec.envList(); !slices.Equal(got, []string{"FIRST=override", "A=1", "B=2"}) {
		t.Errorf("env = %v", got)
	}
}

func sortedMounts(ms []mountSpec) []mountSpec {
	out := slices.Clone(ms)
	slices.SortFunc(out, func(a, b mountSpec) int { return strings.Compare(a.target, b.target) })
	return out
}

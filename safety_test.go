package containerkit

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/swarm"
)

// scribble overwrites every value reachable through v's slices, maps and
// pointers. A spec that shares memory with a struct it produced or read
// would see these writes; one that copies at the boundary would not.
func scribble(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			scribble(v.Elem())
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if f := v.Field(i); f.CanSet() {
				scribble(f)
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			scribble(v.Index(i))
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			e := reflect.New(v.Type().Elem()).Elem()
			e.Set(v.MapIndex(k))
			scribble(e)
			v.SetMapIndex(k, e)
		}
		if v.Type().Key().Kind() == reflect.String && !v.IsNil() {
			v.SetMapIndex(reflect.ValueOf("scribbled").Convert(v.Type().Key()), reflect.Zero(v.Type().Elem()))
		}
	case reflect.String:
		if v.CanSet() {
			v.SetString("scribbled")
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if v.CanSet() {
			v.SetInt(v.Int() + 7)
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if v.CanSet() {
			v.SetUint(v.Uint() + 7)
		}
	case reflect.Bool:
		if v.CanSet() {
			v.SetBool(!v.Bool())
		}
	}
}

// snapshot captures v by value. A result that still shared memory with the
// spec would change along with it, so comparisons go through this.
func snapshot(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func scribbleAll(ptrs ...any) {
	for _, p := range ptrs {
		scribble(reflect.ValueOf(p))
	}
}

// aliasSpec sets the slice, map and pointer settings that cross the
// conversion boundaries.
func aliasSpec() *ContainerSpec {
	return fullSpec().
		Command("serve", "--port", "80").Entrypoint("/bin/app").
		Label("tier", "web").Env("MODE", "prod").
		CapAdd(CapNetAdmin).CapDrop(CapMknod).
		ExtraHost("db.local", "10.0.0.2").
		Network("front", "web", "www").
		Healthcheck(HealthCheck{Cmd: []string{"curl", "-f", "http://localhost"}, Retries: 3}).
		StopTimeout(5*time.Second).
		Port(8080, 80).
		DeviceRequest("nvidia", 1, []string{"GPU-1"}, "gpu", "utility").
		Link("db", "database")
}

func TestEngineConfigDoesNotShareSpecMemory(t *testing.T) {
	spec := aliasSpec()
	want, err := spec.EngineConfig()
	if err != nil {
		t.Fatal(err)
	}
	wantJSON := snapshot(t, want)
	given, _ := spec.EngineConfig()
	scribbleAll(given.Config, given.HostConfig, given.NetworkingConfig)

	got, _ := spec.EngineConfig()
	if snapshot(t, got) != wantJSON {
		t.Fatalf("editing an EngineConfig result changed the spec:\n got %+v\nwant %+v", got.HostConfig, want.HostConfig)
	}
}

func TestContainerSpecFromEngineCopiesInput(t *testing.T) {
	in, err := aliasSpec().EngineConfig()
	if err != nil {
		t.Fatal(err)
	}
	spec := ContainerSpecFromEngine("full", in.Config, in.HostConfig, in.NetworkingConfig)
	want, err := spec.EngineConfig()
	if err != nil {
		t.Fatal(err)
	}
	wantJSON := snapshot(t, want)
	scribbleAll(in.Config, in.HostConfig, in.NetworkingConfig)

	got, _ := spec.EngineConfig()
	if snapshot(t, got) != wantJSON {
		t.Fatalf("editing the Engine input changed the spec read from it:\n got %+v\nwant %+v", got.HostConfig, want.HostConfig)
	}
}

func composeAliasSpec() *ContainerSpec {
	return aliasSpec().
		PostStart("root", "echo", "hi").PreStop("", "sync").
		Watch("./src", WatchSync, "/app/src", "node_modules").
		PlacementConstraint("node.role==manager").
		Profiles("debug").Attach(false).Scale(2).
		ExternalLink("legacy", "old").LabelFile("labels.env")
}

func TestServiceConfigDoesNotShareSpecMemory(t *testing.T) {
	spec := composeAliasSpec()
	want, err := spec.ServiceConfig("/work")
	if err != nil {
		t.Fatal(err)
	}
	wantJSON := snapshot(t, want)
	given, _ := spec.ServiceConfig("/work")
	scribbleAll(&given)

	got, _ := spec.ServiceConfig("/work")
	if snapshot(t, got) != wantJSON {
		t.Fatalf("editing a ServiceConfig result changed the spec:\n got %+v\nwant %+v", got, want)
	}
}

func TestContainerSpecFromServiceCopiesInput(t *testing.T) {
	in, err := composeAliasSpec().ServiceConfig("/work")
	if err != nil {
		t.Fatal(err)
	}
	spec := ContainerSpecFromService(in)
	want, err := spec.ServiceConfig("/work")
	if err != nil {
		t.Fatal(err)
	}
	wantJSON := snapshot(t, want)
	scribbleAll(&in)

	got, _ := spec.ServiceConfig("/work")
	if snapshot(t, got) != wantJSON {
		t.Fatalf("editing the compose input changed the spec read from it:\n got %+v\nwant %+v", got, want)
	}
}

func swarmAliasSpec() *ContainerSpec {
	return NewContainer("web").Image("nginx:alpine").
		Command("serve").Entrypoint("/bin/app").
		Label("tier", "web").CapAdd(CapNetAdmin).
		Network("front", "web").StopTimeout(5*time.Second).
		Port(8080, 80).Replicas(2).
		GroupAdd("audio").Sysctl("net.core.somaxconn", "1024").
		DNSSearch("svc.local").DNSOption("ndots:2").
		Logging("json-file", map[string]string{"max-size": "10m"}).
		PlacementConstraint("node.role==worker")
}

func TestSwarmServiceSpecDoesNotShareSpecMemory(t *testing.T) {
	spec := swarmAliasSpec()
	want, err := spec.SwarmServiceSpec()
	if err != nil {
		t.Fatal(err)
	}
	wantJSON := snapshot(t, want)
	given, _ := spec.SwarmServiceSpec()
	scribbleAll(&given)

	got, _ := spec.SwarmServiceSpec()
	if snapshot(t, got) != wantJSON {
		t.Fatalf("editing a SwarmServiceSpec result changed the spec:\n got %+v\nwant %+v", got.TaskTemplate.ContainerSpec, want.TaskTemplate.ContainerSpec)
	}
}

func TestContainerSpecFromSwarmCopiesInput(t *testing.T) {
	in, err := swarmAliasSpec().SwarmServiceSpec()
	if err != nil {
		t.Fatal(err)
	}
	spec := ContainerSpecFromSwarm(in)
	want, err := spec.SwarmServiceSpec()
	if err != nil {
		t.Fatal(err)
	}
	wantJSON := snapshot(t, want)
	scribbleAll(&in)

	got, _ := spec.SwarmServiceSpec()
	if snapshot(t, got) != wantJSON {
		t.Fatalf("editing the swarm input changed the spec read from it:\n got %+v\nwant %+v", got.TaskTemplate.ContainerSpec, want.TaskTemplate.ContainerSpec)
	}
}

func TestSettersCopyCallerSlicesAndMaps(t *testing.T) {
	cmd := []string{"echo", "hi"}
	ignore := []string{"node_modules"}
	caps := []string{"gpu"}
	opts := map[string]string{"max-size": "10m"}
	health := HealthCheck{Cmd: []string{"true"}}
	spec := NewContainer("web").Image("alpine").
		PostStart("root", cmd...).PreStop("", cmd...).
		Watch("./src", WatchSync, "/app", ignore...).
		DeviceRequest("nvidia", 1, nil, caps...).
		Logging("json-file", opts).
		Healthcheck(health)
	driverOpts := map[string]string{"type": "nfs"}
	p := NewProject("p").NamedVolume("data", "local", driverOpts)

	cmd[0], ignore[0], caps[0], opts["max-size"], health.Cmd[0] = "rm", "*", "compute", "1k", "false"
	driverOpts["type"] = "tmpfs"

	svc, err := spec.ServiceConfig("/work")
	if err != nil {
		t.Fatal(err)
	}
	if got := svc.PostStart[0].Command[0]; got != "echo" {
		t.Errorf("PostStart command = %q, want echo", got)
	}
	if got := svc.PreStop[0].Command[0]; got != "echo" {
		t.Errorf("PreStop command = %q, want echo", got)
	}
	if got := svc.Develop.Watch[0].Ignore[0]; got != "node_modules" {
		t.Errorf("Watch ignore = %q, want node_modules", got)
	}
	if got := svc.Gpus[0].Capabilities[0]; got != "gpu" {
		t.Errorf("DeviceRequest capability = %q, want gpu", got)
	}
	if got := svc.Logging.Options["max-size"]; got != "10m" {
		t.Errorf("Logging max-size = %q, want 10m", got)
	}
	if got := svc.HealthCheck.Test[1]; got != "true" {
		t.Errorf("Healthcheck command = %q, want true", got)
	}
	if got := p.volumes["data"].DriverOpts["type"]; got != "nfs" {
		t.Errorf("NamedVolume driver opt = %q, want nfs", got)
	}
}

func TestComposePortsThatDoNotFitAreSkipped(t *testing.T) {
	svc := types.ServiceConfig{Name: "web"}
	svc.Image = "nginx"
	svc.Ports = []types.ServicePortConfig{
		{Target: 80, Published: "8080", Protocol: "tcp"},
		{Target: 81, Published: "", Protocol: "tcp"},          // any host port
		{Target: 82, Published: "9000-9001", Protocol: "tcp"}, // range
		{Target: 83, Published: "70000", Protocol: "tcp"},     // too large
		{Target: 70000, Published: "9002", Protocol: "tcp"},   // too large
	}
	svc.Expose = types.StringOrNumberList{"3000", "70000", "4000-4001"}

	s := ContainerSpecFromService(svc)
	want := []portSpec{
		{host: 8080, container: 80, proto: TCP},
		{host: 0, container: 81, proto: TCP},
	}
	if !reflect.DeepEqual(s.ports, want) {
		t.Errorf("ports = %+v, want %+v", s.ports, want)
	}
	if want := []portSpec{{container: 3000, proto: TCP}}; !reflect.DeepEqual(s.expose, want) {
		t.Errorf("expose = %+v, want %+v", s.expose, want)
	}
}

func TestEnginePortRangesAreSkipped(t *testing.T) {
	p80, p81 := network.MustParsePort("80/tcp"), network.MustParsePort("81/tcp")
	host := &container.HostConfig{PortBindings: network.PortMap{
		p80: {{HostPort: "8080"}},
		p81: {{HostPort: "9000-9010"}},
	}}
	s := ContainerSpecFromEngine("web", &container.Config{Image: "nginx"}, host, nil)
	want := []portSpec{{host: 8080, container: 80, proto: TCP}}
	if !reflect.DeepEqual(s.ports, want) {
		t.Errorf("ports = %+v, want %+v", s.ports, want)
	}
}

func TestSwarmPortsThatDoNotFitAreSkipped(t *testing.T) {
	spec := swarm.ServiceSpec{
		Annotations:  swarm.Annotations{Name: "web"},
		TaskTemplate: swarm.TaskSpec{ContainerSpec: &swarm.ContainerSpec{Image: "nginx"}},
		EndpointSpec: &swarm.EndpointSpec{Ports: []swarm.PortConfig{
			{Protocol: network.TCP, TargetPort: 80, PublishedPort: 8080},
			{Protocol: network.TCP, TargetPort: 81, PublishedPort: 70000},
			{Protocol: network.TCP, TargetPort: 70001, PublishedPort: 8081},
		}},
	}
	s := ContainerSpecFromSwarm(spec)
	want := []portSpec{{host: 8080, container: 80, proto: TCP}}
	if !reflect.DeepEqual(s.ports, want) {
		t.Errorf("ports = %+v, want %+v", s.ports, want)
	}
}

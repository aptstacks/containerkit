package containerkit

import (
	"archive/tar"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/moby/moby/api/types/network"
)

func webSpec() *ContainerSpec {
	return NewContainer("web").
		Image("nginx:alpine").
		Command("nginx", "-g", "daemon off;").
		Env("MODE", "prod").
		Env("LEVEL", "debug").
		Label("tier", "front").
		Port(8080, 80).
		PortOnIP("127.0.0.1", 8443, 443).
		Expose(9000).
		Bind("/srv/site", "/usr/share/nginx/html", true).
		Volume("cache", "/var/cache/nginx").
		Tmpfs("/run").
		Network("front", "www").
		Restart(RestartUnlessStopped).
		MemoryLimit(256*MiB).
		CPULimit(0.5).
		CapDrop("ALL").
		ExtraHost("db.local", "10.0.0.5").
		StopTimeout(20 * time.Second).
		Healthcheck(HealthCheck{Cmd: []string{"wget", "-q", "-O-", "localhost"}, Interval: 5 * time.Second, Retries: 3})
}

func TestEngineConfig(t *testing.T) {
	cfg, err := webSpec().EngineConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Name != "web" || cfg.Config.Image != "nginx:alpine" {
		t.Fatalf("name/image: %q %q", cfg.Name, cfg.Config.Image)
	}
	if !slices.Equal(cfg.Config.Env, []string{"MODE=prod", "LEVEL=debug"}) {
		t.Errorf("env order: %v", cfg.Config.Env)
	}
	p80 := network.MustParsePort("80/tcp")
	if b := cfg.HostConfig.PortBindings[p80]; len(b) != 1 || b[0].HostPort != "8080" {
		t.Errorf("port binding: %+v", b)
	}
	p443 := network.MustParsePort("443/tcp")
	if b := cfg.HostConfig.PortBindings[p443]; len(b) != 1 || b[0].HostIP.String() != "127.0.0.1" {
		t.Errorf("port host ip: %+v", b)
	}
	if _, ok := cfg.Config.ExposedPorts[network.MustParsePort("9000/tcp")]; !ok {
		t.Error("expose 9000 missing")
	}
	if len(cfg.HostConfig.Mounts) != 3 {
		t.Errorf("mounts: %+v", cfg.HostConfig.Mounts)
	}
	if cfg.HostConfig.NetworkMode != "front" || cfg.NetworkingConfig.EndpointsConfig["front"].Aliases[0] != "www" {
		t.Error("network")
	}
	if cfg.HostConfig.Memory != 256*MiB || cfg.HostConfig.NanoCPUs != 5e8 {
		t.Error("resources")
	}
	if cfg.Config.Healthcheck.Test[0] != "CMD" || cfg.Config.Healthcheck.Retries != 3 {
		t.Error("healthcheck")
	}
	if *cfg.Config.StopTimeout != 20 {
		t.Error("stop timeout")
	}
}

func TestEngineRejectsComposeOnly(t *testing.T) {
	_, err := webSpec().DependsOn("db").EngineConfig()
	if err == nil || !strings.Contains(err.Error(), "DependsOn is Compose only") {
		t.Fatalf("want compose-only error, got %v", err)
	}
	if !errors.Is(err, ErrInvalidSpec) {
		t.Error("not ErrInvalidSpec")
	}
}

func TestComposeRejectsEngineOnly(t *testing.T) {
	_, err := webSpec().AutoRemove().ServiceConfig("")
	if err == nil || !strings.Contains(err.Error(), "AutoRemove is Engine only") {
		t.Fatalf("got %v", err)
	}
}

func TestValidateCollects(t *testing.T) {
	err := NewContainer("x").Port(1, 0).Env("", "v").MemoryLimit(-1).Validate()
	if err == nil {
		t.Fatal("want error")
	}
	for _, want := range []string{"container port is 0", "invalid key", "MemoryLimit", "Image, Build or Extends is required"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
}

func TestEngineRoundTrip(t *testing.T) {
	cfg, err := webSpec().EngineConfig()
	if err != nil {
		t.Fatal(err)
	}
	back := ContainerSpecFromEngine("/web", cfg.Config, cfg.HostConfig, cfg.NetworkingConfig)
	again, err := back.EngineConfig()
	if err != nil {
		t.Fatal(err)
	}
	if again.Name != "web" || !slices.Equal(again.Config.Env, cfg.Config.Env) ||
		len(again.HostConfig.PortBindings) != len(cfg.HostConfig.PortBindings) ||
		len(again.HostConfig.Mounts) != len(cfg.HostConfig.Mounts) ||
		again.HostConfig.Memory != cfg.HostConfig.Memory ||
		again.Config.Healthcheck.Retries != 3 {
		t.Fatalf("round trip lost settings:\n%+v\n%+v", again, cfg)
	}
}

func TestServiceConfig(t *testing.T) {
	svc, err := webSpec().DependsOnHealthy("db").Replicas(2).ServiceConfig("/proj")
	if err != nil {
		t.Fatal(err)
	}
	if svc.Name != "web" || svc.Image != "nginx:alpine" || svc.Restart != "unless-stopped" {
		t.Fatal("basic fields")
	}
	if *svc.Environment["MODE"] != "prod" {
		t.Error("env")
	}
	if len(svc.Ports) != 2 || svc.Ports[0].Published != "8080" || svc.Ports[0].Target != 80 {
		t.Errorf("ports %+v", svc.Ports)
	}
	if svc.DependsOn["db"].Condition != "service_healthy" {
		t.Error("depends_on")
	}
	if *svc.Deploy.Replicas != 2 {
		t.Error("replicas")
	}
	if svc.MemLimit != types.UnitBytes(256*MiB) || svc.CPUS != 0.5 {
		t.Error("resources")
	}
}

func TestServiceRoundTrip(t *testing.T) {
	spec := webSpec().DependsOn("db")
	svc, err := spec.ServiceConfig("/proj")
	if err != nil {
		t.Fatal(err)
	}
	back := ContainerSpecFromService(svc)
	svc2, err := back.ServiceConfig("/proj")
	if err != nil {
		t.Fatal(err)
	}
	a, _ := yamlOf(svc)
	b, _ := yamlOf(svc2)
	if a != b {
		t.Fatalf("service round trip differs:\n%s\n---\n%s", a, b)
	}
	// A compose service runs as an Engine container.
	if _, err := ContainerSpecFromService(svc).EngineConfig(); err == nil {
		t.Fatal("depends_on should block Engine run")
	}
	if _, err := ContainerSpecFromService(svc).dropComposeOnly().EngineConfig(); err != nil {
		t.Fatal(err)
	}
}

func (s *ContainerSpec) dropComposeOnly() *ContainerSpec {
	s.dependsOn, s.replicas, s.profiles, s.build = nil, nil, nil, nil
	return s
}

func yamlOf(svc types.ServiceConfig) (string, error) {
	p := &types.Project{Name: "x", Services: types.Services{svc.Name: svc}}
	b, err := p.MarshalYAML()
	return string(b), err
}

func TestSwarmRoundTrip(t *testing.T) {
	spec, err := webSpec().Replicas(3).SwarmServiceSpec()
	if err != nil {
		t.Fatal(err)
	}
	if *spec.Mode.Replicated.Replicas != 3 || spec.EndpointSpec.Ports[0].PublishedPort != 8080 {
		t.Fatal("swarm mode/ports")
	}
	back := ContainerSpecFromSwarm(spec)
	if back.image != "nginx:alpine" || len(back.mounts) != 3 || back.health == nil || *back.replicas != 3 {
		t.Fatalf("lost settings: %+v", back)
	}
	if _, err := NewContainer("p").Image("x").Privileged().SwarmServiceSpec(); err == nil {
		t.Fatal("privileged should fail for swarm")
	}
}

func TestProjectYAMLLoadsBack(t *testing.T) {
	dir := t.TempDir()
	db := NewContainer("db").Image("postgres:17").
		Env("POSTGRES_PASSWORD", "secret").
		Volume("pgdata", "/var/lib/postgresql/data").
		Network("back").
		Healthcheck(HealthCheck{Shell: "pg_isready", Interval: time.Second})
	api := NewContainer("api").
		Build(NewImageBuild("./api").BuildArg("GO_VERSION", "1.26")).
		Image("shop/api:dev").
		Network("back").Network("front").
		Port(8080, 8080).
		DependsOnHealthy("db")
	p := NewProject("shop").WorkingDir(dir).Service(db).Service(api)
	out, err := p.YAML()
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
	}, func(o *loader.Options) { o.SetProjectName("shop", true); o.SkipResolveEnvironment = true })
	if err != nil {
		t.Fatalf("compose-go rejected our YAML: %v\n%s", err, out)
	}
	if _, ok := loaded.Volumes["pgdata"]; !ok {
		t.Error("volume not auto-declared")
	}
	if loaded.Services["api"].Build.Context != filepath.Join(dir, "api") {
		t.Errorf("build context %q", loaded.Services["api"].Build.Context)
	}
	if loaded.Services["api"].DependsOn["db"].Condition != "service_healthy" {
		t.Error("depends_on lost")
	}
	// And back into an editable project.
	again := ProjectFromCompose(loaded)
	if _, err := again.YAML(); err != nil {
		t.Fatal(err)
	}
}

func TestProjectErrors(t *testing.T) {
	_, err := NewProject("x").Service(NewContainer("a").Image("i").DependsOn("ghost")).YAML()
	if err == nil || !strings.Contains(err.Error(), `unknown service "ghost"`) {
		t.Fatalf("got %v", err)
	}
	_, err = NewProject("x").Service(NewContainer("a").Image("i")).Service(NewContainer("a").Image("i")).YAML()
	if err == nil || !strings.Contains(err.Error(), "added twice") {
		t.Fatalf("got %v", err)
	}
}

func TestDockerfile(t *testing.T) {
	d := NewDockerfile().
		Syntax("docker/dockerfile:1").
		Arg("GO_VERSION", "1.26").
		FromStage("golang:${GO_VERSION}", "build").
		Workdir("/src").
		Copy("go.mod", "./").
		RunWithMount("type=cache,target=/go/pkg/mod", "go mod download").
		Copy(".", ".").
		RunAll("go vet ./...", "go build -o /out/app .").
		From("gcr.io/distroless/static").
		CopyFromStage("build", "/out/app", "/app").
		Env("GREETING", "hello world").
		Expose(8080).
		User("nonroot").
		Healthcheck(HealthCheck{Cmd: []string{"/app", "-health"}, Interval: 10 * time.Second}).
		Entrypoint("/app")
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	want := `# syntax=docker/dockerfile:1
ARG GO_VERSION=1.26
FROM golang:${GO_VERSION} AS build
WORKDIR /src
COPY go.mod ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN go vet ./... \
    && go build -o /out/app .
FROM gcr.io/distroless/static
COPY --from=build /out/app /app
ENV GREETING="hello world"
EXPOSE 8080/tcp
USER nonroot
HEALTHCHECK --interval=10s CMD ["/app","-health"]
ENTRYPOINT ["/app"]
`
	if got := d.String(); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestDockerfileErrors(t *testing.T) {
	err := NewDockerfile().Run("echo hi").FromStage("a", "s").FromStage("b", "s").Cmd().Validate()
	for _, want := range []string{"RUN: must come after FROM", `stage "s" is defined twice`, "CMD: no arguments"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
}

func TestBuildContextTar(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644)
	}
	write("main.go", "package main")
	write("secrets/key", "nope")
	write("node_modules/x/y.js", "nope")
	write(".dockerignore", "secrets\nnode_modules\n")
	b := NewImageBuild(dir).Dockerfile(NewDockerfile().From("scratch").Copy("main.go", "/"))
	r, df, err := b.contextTar()
	if err != nil {
		t.Fatal(err)
	}
	if df != inlineDockerfileName {
		t.Errorf("dockerfile path %q", df)
	}
	var names []string
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, h.Name)
	}
	slices.Sort(names)
	want := []string{inlineDockerfileName, ".dockerignore", "main.go"}
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("tar entries %v, want %v", names, want)
	}
}

func TestImageBuildComposeRoundTrip(t *testing.T) {
	b := NewImageBuild("./app").Dockerfile(NewDockerfile().From("alpine")).Tag("x:1").BuildArg("A", "1").Target("t").NoCache()
	cfg := b.buildConfig("/w")
	if cfg.Context != "/w/app" || cfg.DockerfileInline != "FROM alpine\n" || *cfg.Args["A"] != "1" {
		t.Fatalf("%+v", cfg)
	}
	back := imageBuildFromCompose(cfg)
	if back.dockerfile.String() != "FROM alpine\n" || back.target != "t" || !back.noCache {
		t.Fatal("round trip")
	}
}

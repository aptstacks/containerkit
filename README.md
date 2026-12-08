# containerkit

Run Docker containers and Compose stacks from Go, with one API.

Docker ships two Go SDKs: the Engine SDK for containers and images, and the Compose SDK for multi-service projects. They don't share types, so you end up describing the same container twice. containerkit puts both behind one client. You describe a container once, then run it on its own, put it in a Compose stack, or deploy it to a swarm.

```bash
go get github.com/aptstacks/containerkit
```

## Why containerkit

**Describe a container once.** With the raw SDKs, a container for the Engine is a `container.Config` plus a `HostConfig` plus a `NetworkingConfig`, and the same container for Compose is a `types.ServiceConfig` with different field names and types. In containerkit both are one `ContainerSpec`. The same value runs as a container, a Compose service or a swarm service, and you can read a spec back from any of them.

**Compose without YAML or shelling out.** Your stack is Go code. It is type-checked, you can build it with loops and functions, and `Up`, `Down`, `Logs` and the rest call the Compose SDK directly, not the `docker compose` binary.

**Your editor shows you what's possible.** Every setting is a method on the spec and every operation is a method on a resource group. You don't hunt through nested structs, pointers and port maps, and you don't need to know which SDK package a type lives in.

**Mistakes show up early.** A setting the target can't honor, such as Compose's `DependsOn` on a plain container, returns an error before anything reaches the daemon, instead of being dropped without a word.

**Errors you can check.** Errors from the Engine, the Compose SDK and the compose file loader are all wrapped the same way, so `ck.IsNotFoundError(err)` works no matter which one failed.

**Nothing is hidden.** It covers every Docker setting and operation, and the underlying SDK clients are one call away if you need them.

## Quick start

This program starts nginx, waits for you to press Enter, then removes it.

```go
package main

import (
	"context"
	"fmt"
	"log"

	ck "github.com/aptstacks/containerkit"
)

func main() {
	ctx := context.Background()

	cli, err := ck.Connect() // the same daemon your docker CLI talks to
	if err != nil {
		log.Fatal(err)
	}
	defer cli.Close()

	web := ck.NewContainer("hello-web").
		Image("nginx:alpine").
		Port(8080, 80)

	ctr, err := cli.Containers().Run(ctx, web) // pulls the image if needed
	if err != nil {
		log.Fatal(err)
	}
	defer ctr.Remove(ctx, true)

	fmt.Println("Open http://localhost:8080, then press Enter to stop.")
	fmt.Scanln()
}
```

## How it's organized

There are two ideas to learn.

**A `ContainerSpec` describes a container.** Create one with `ck.NewContainer(name)` and chain settings onto it: `.Image(...)`, `.Env(...)`, `.Port(...)`, `.Volume(...)`, and so on. Type a dot after a spec and your editor lists every setting Docker has.

**The client groups operations by resource.** `cli.Containers()`, `cli.Images()`, `cli.Networks()`, `cli.Volumes()`, `cli.Stacks()`, `cli.Swarm()`, `cli.Plugins()` and `cli.System()` each hold the operations for that resource. To work with one existing container, use `cli.Container("name-or-id")`.

## Guide

### Run a container and read its output

```go
job := ck.NewContainer("hello").
	Image("alpine:3.22").
	Command("sh", "-c", "echo hello from $WHO").
	Env("WHO", "containerkit")

ctr, err := cli.Containers().Run(ctx, job)
code, err := ctr.Wait(ctx) // blocks until it exits
err = ctr.Logs(ctx, os.Stdout, os.Stderr, ck.ContainerLogsOptions{ShowStdout: true, ShowStderr: true})
```

### Run a command inside a running container

```go
res, err := cli.Container("hello-web").Exec(ctx, "nginx", "-v")
fmt.Println(res.ExitCode, res.Stdout, res.Stderr)
```

### Open an interactive shell

`Shell` behaves like `docker exec -it`. Your terminal goes into raw mode, window resizes are passed through, and you get the exit code back when the shell ends.

```go
code, err := cli.Container("hello-web").Shell(ctx, os.Stdin, os.Stdout, "/bin/sh")
```

`AttachTerminal` behaves like `docker attach`, for a container created with `.TTY().StdinOpen()`.

### Run several services with Compose

Put specs into a `Project` and bring it up as a stack. It's the same as writing a `compose.yaml` and running `docker compose up`, but in Go.

```go
web := ck.NewContainer("web").
	Image("nginx:alpine").
	Port(8080, 80).
	DependsOnHealthy("db")

db := ck.NewContainer("db").
	Image("postgres:17-alpine").
	Env("POSTGRES_PASSWORD", "example").
	Volume("pgdata", "/var/lib/postgresql/data").
	Healthcheck(ck.HealthCheck{Shell: "pg_isready -U postgres"})

proj := ck.NewProject("shop").Service(web).Service(db)

stack, err := cli.Stacks().Bind(proj)
err = stack.Up(ctx, ck.StackUpOptions{Wait: true})
defer stack.Down(ctx, ck.StackDownOptions{RemoveVolumes: true})
```

Each service is still a container, so everything above works on it:

```go
pg, err := stack.Container(ctx, "db")
res, err := pg.Exec(ctx, "psql", "-U", "postgres", "-c", "select 1")
```

To get the project as a compose file, call `proj.WriteYAML("compose.yaml")`. That doesn't need Docker running.

### Use an existing compose file

```go
stack, err := cli.Stacks().Load(ctx, ck.LoadOptions{Files: []string{"compose.yaml"}})
err = stack.Up(ctx, ck.StackUpOptions{})
err = stack.Logs(ctx, os.Stdout, os.Stderr, ck.StackLogOptions{Follow: true})
```

### Mount files, label them for SELinux and set capabilities

`Bind`, `Volume` and `Tmpfs` cover the plain cases. For options, build a typed mount and add it; each builder only offers the options its mount type has:

```go
spec := ck.NewContainer("app").Image("alpine").
	BindMount(ck.NewBindMount("./site", "/site").ReadOnly().Relabel(ck.RelabelPrivate)). // -v ./site:/site:ro,Z
	VolumeMount(ck.NewVolumeMount("data", "/data").NoCopy().Subpath("app")).
	TmpfsMount(ck.NewTmpfsMount("/tmp").Size(64 * ck.MiB).Mode(0o1777).Flag("noexec")).
	ImageMount(ck.NewImageMount("busybox", "/tools").Subpath("bin")).
	CapDrop(ck.CapAll).
	CapAdd(ck.CapNetBindService, ck.CapChown).
	EnvMap(map[string]string{"MODE": "prod", "LEVEL": "info"})
```

`Relabel` (`:z` / `:Z`) is written in the short `-v` form, the only one the daemon relabels, so it can't be combined with options that need the long form (non-recursive binds, volume subpath, labels or driver). Swarm services don't support it, and Compose can't combine it with bind propagation or `NoCopy`; each of these returns an error instead of dropping the label.

### Build an image

Write the Dockerfile in Go, or use one on disk with `.DockerfilePath("Dockerfile")`.

```go
df := ck.NewDockerfile().
	FromStage("golang:1.26", "build").
	Workdir("/src").
	Copy(".", ".").
	Run("go build -o /out/app .").
	From("gcr.io/distroless/static").
	CopyFromStage("build", "/out/app", "/app").
	Entrypoint("/app")

build := ck.NewImageBuild("./app").Dockerfile(df).Tag("myapp:dev")
err := cli.Images().Build(ctx, build, os.Stdout)
```

To have Compose build it during `Up` instead, attach the build to a service: `ck.NewContainer("app").Image("myapp:dev").Build(build)`.

### Handle errors

You can check any error by what went wrong, whether it came from the Engine, Compose, or containerkit itself.

```go
_, err := cli.Container("api").Inspect(ctx)
switch {
case ck.IsNotFoundError(err):
	// no such container
case ck.IsConnectionFailedError(err):
	// Docker isn't running
}
```

There's a check for every kind of failure the SDKs report, such as `IsConflictError`, `IsUnauthorizedError` and `IsInvalidSpecError`. They're all named `IsXxxError`, so typing `ck.Is` lists them.

### Connect to another daemon

`ck.Connect()` reads `DOCKER_HOST` and the other `DOCKER_*` variables, as the docker CLI does. To set them in code:

```go
cli, err := ck.NewDialer().
	Host("tcp://build-box:2376").
	TLS("ca.pem", "cert.pem", "key.pem").
	Connect()
```

## Moving between Engine, Compose and swarm

A spec converts to each SDK's own type, and each SDK's type converts back to a spec. So a container you're already running can become a Compose service, and a service from a compose file can run as a plain container.

```go
spec, err := cli.Container("legacy-app").Spec(ctx) // read a running container
proj := ck.NewProject("migrated").Service(spec)   // now it's a Compose service
```

| To get | Call |
| --- | --- |
| Engine create options | `spec.EngineConfig()` |
| A Compose service | `spec.ServiceConfig(dir)` |
| A swarm service | `spec.SwarmServiceSpec()` |
| A spec from a running container | `cli.Container(id).Spec(ctx)` |
| A spec from a loaded compose file | `stack.ServiceSpec("api")` |
| A spec from SDK types | `ck.ContainerSpecFromEngine`, `ck.ContainerSpecFromService`, `ck.ContainerSpecFromSwarm` |

Some settings only exist in one place. For example, `AutoRemove` is Engine-only, and `DependsOn` and `Replicas` are Compose-only. Each setting's doc comment says where it applies. If you use one in the wrong place, you get an error instead of having it silently dropped.

## Going further

- The full API, with every setting and operation, is on [pkg.go.dev](https://pkg.go.dev/github.com/aptstacks/containerkit).
- [examples/astronomyshop](examples/astronomyshop) runs the OpenTelemetry Astronomy Shop, about 25 services with traces, metrics and dashboards, written in Go. Its config files are embedded in the binary.
- Option structs such as `ck.ContainerLogsOptions` are the Docker SDK's own types, so the SDK docs apply to them. The Compose ones are prefixed with `Stack`, as in `ck.StackUpOptions`.
- If you need something containerkit doesn't wrap, `cli.Engine()` and `cli.Compose()` return the underlying SDK clients.

## Development

```bash
go test ./...                  # unit tests, no Docker needed
go test -tags e2e ./e2e/       # against a running Docker daemon
go run ./examples/astronomyshop
```

The live tests start their own Docker-in-Docker daemons for swarm and plugin tests, so your daemon never joins a swarm. CI runs the unit and live tests together and fails if coverage of the library drops below 85%:

```bash
go test -tags e2e -coverpkg=github.com/aptstacks/containerkit -coverprofile=coverage.out . ./e2e/
go tool cover -func=coverage.out | tail -1
```

containerkit tracks Docker Engine API v1.57, compose-go v2.17 and Compose v5.7.

## License

Apache 2.0. See [LICENSE](LICENSE).

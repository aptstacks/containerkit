# containerkit

One Go API over the Docker Engine SDK and the Docker Compose SDK.

Describe a container once. The same `ContainerSpec` runs on the Engine, becomes a Compose service, or becomes a swarm service, and every SDK type maps back into a spec. Every setting is a method and every operation sits under a resource group on the client, so your editor's completion list shows what you can do next.

```bash
go get github.com/aptstacks/containerkit
```

## A container that is also a service

```go
import ck "github.com/aptstacks/containerkit"

cli, err := ck.Connect() // same daemon the docker CLI uses
if err != nil {
	return err
}
defer cli.Close()

web := ck.NewContainer("web").
	Image("nginx:alpine").
	Port(8080, 80).
	Env("MODE", "prod").
	Bind("./site", "/usr/share/nginx/html", true).
	Restart(ck.RestartUnlessStopped)

// On the Engine.
ctr, err := cli.Containers().Run(ctx, web)

// The same spec in a Compose project.
proj := ck.NewProject("shop").
	Service(web.DependsOnHealthy("db")).
	Service(ck.NewContainer("db").
		Image("postgres:17-alpine").
		Env("POSTGRES_PASSWORD", "example").
		Volume("pgdata", "/var/lib/postgresql/data").
		Healthcheck(ck.HealthCheck{Shell: "pg_isready -U postgres"}))

yaml, err := proj.YAML() // a compose file, no daemon needed

stack, err := cli.Stacks().Bind(proj)
err = stack.Up(ctx, ck.StackUpOptions{Wait: true})

// A Compose service is an Engine container too.
db, err := stack.Container(ctx, "db")
res, err := db.Exec(ctx, "psql", "-U", "postgres", "-c", "select 1")
```

## Mapping between Engine, Compose and swarm

| From | To | Call |
| --- | --- | --- |
| `ContainerSpec` | Engine create options | `spec.EngineConfig()` |
| `ContainerSpec` | compose-go `ServiceConfig` | `spec.ServiceConfig(dir)` |
| `ContainerSpec` | swarm `ServiceSpec` | `spec.SwarmServiceSpec()` |
| Engine config | `ContainerSpec` | `ck.ContainerSpecFromEngine(...)` |
| compose-go service | `ContainerSpec` | `ck.ContainerSpecFromService(svc)` |
| swarm service | `ContainerSpec` | `ck.ContainerSpecFromSwarm(spec)` |
| running container | `ContainerSpec` | `cli.Container(id).Spec(ctx)` |
| loaded compose file | `ContainerSpec` | `stack.ServiceSpec("api")` |
| compose-go project | `Project` | `ck.ProjectFromCompose(p)` |

Settings that only exist in one runtime say so in their doc. `AutoRemove` is Engine only, and `DependsOn`, `Replicas`, `Profiles` and `Build` are Compose only. The runtime that can't honor a setting returns an error rather than silently dropping it.

## Every setting

`ContainerSpec` covers the Engine's Config and HostConfig and compose-go's service: image, command, env, labels, ports, binds, volumes, tmpfs (with options), networks and network modes, restart, healthcheck, memory, swap, reservations, CPU limits, shares, quota and sets, pids, OOM settings, blkio weights and throttles, ulimits, sysctls, devices, device cgroup rules, GPUs and device requests, security and storage options, capabilities, DNS, extra hosts, log driver, shm size, ipc, pid, uts, userns and cgroup namespaces, runtime, isolation, annotations, umask, links and more.

Compose-only settings are on the same spec: `DependsOn*`, `Replicas`, `Scale`, `Profiles`, `Build`, `ContainerName`, `EnvFile`, `LabelFile`, `UseSecret`, `UseConfig`, `UseModel`, `PullPolicy`, `PostStart`, `PreStop`, `Watch`, `Extends`, `Reserve`, `PlacementConstraint` and `DeployGlobal`. `Project` declares the matching `SecretFile`, `SecretEnv`, `ConfigFromFile`, `ConfigContent`, `Model`, volumes and networks. `ImageBuild` adds `BuildSecret`, `SSH`, `CacheFrom`, `CacheTo`, `AdditionalContext`, `Entitlement`, `Provenance` and `SBOM` for BuildKit builds.

## Dockerfiles and builds

```go
df := ck.NewDockerfile().
	FromStage("golang:1.26", "build").
	Workdir("/src").
	Copy(".", ".").
	RunWithMount("type=cache,target=/root/.cache/go-build", "go build -o /out/app .").
	From("gcr.io/distroless/static").
	CopyFromStage("build", "/out/app", "/app").
	Entrypoint("/app")

build := ck.NewImageBuild("./app").Dockerfile(df).Tag("shop/app:dev")

err := cli.Images().Build(ctx, build, os.Stdout)        // on the Engine
svc := ck.NewContainer("app").Image("shop/app:dev").Build(build) // or by Compose on Up
```

`ParseDockerfile` and `ReadDockerfile` wrap existing files. `Raw` writes any instruction the builder doesn't cover.

## Everything else

| Group | What's in it |
| --- | --- |
| `cli.Containers()` | `Run`, `Create`, `List`, `Prune` |
| `cli.Container(id)` | `Start`, `Stop`, `Restart`, `Kill`, `Pause`, `Remove`, `Wait`, `Logs`, `Exec`, `CreateExec`, `Attach`, `Inspect`, `Spec`, `Stats`, `Top`, `Update`, `Rename`, `Resize`, `Diff`, `Export`, `Commit`, `CopyFrom`, `CopyTo`, `StatPath`, checkpoints, `Shell`, `ShellWith`, `OpenTerminal`, `AttachTerminal` |
| `cli.Images()` | `Pull`, `Push`, `Build`, `Tag`, `Inspect`, `InspectRemote`, `Exists`, `List`, `History`, `Attestations`, `Save`, `Load`, `Import`, `Search`, `Remove`, `Prune`, `PruneBuildCache`, `CancelBuild` |
| `cli.Networks()` | `Create`, `Ensure`, `Inspect`, `List`, `Connect`, `Disconnect`, `Remove`, `Prune` |
| `cli.Volumes()` | `Create`, `Inspect`, `List`, `Update`, `Remove`, `Prune` |
| `cli.Stacks()` | `Bind` a Go project, `Load` compose files, `List`, `Generate` from containers |
| `*Stack` | `Up`, `Down`, `Create`, `Start`, `Stop`, `Restart`, `Kill`, `Pause`, `Unpause`, `Remove`, `Ps`, `Logs`, `Run`, `Exec`, `Attach`, `Copy`, `Top`, `Port`, `Images`, `Volumes`, `Events`, `Wait`, `Scale`, `Pull`, `Push`, `Build`, `Export`, `Commit`, `Watch`, `Viz`, `Publish`, `Container`, `Shell`, `ServiceSpec`, `YAML` |
| `cli.Swarm()` | `Init`, `Join`, `Leave`, `Inspect`, `Update`, `UnlockKey`, `Unlock`, plus `Nodes()`, `Services()`, `Tasks()`, `Secrets()`, `Configs()` |
| `cli.Plugins()` | `Install`, `Create`, `Inspect`, `List`, `Enable`, `Disable`, `Upgrade`, `Push`, `Set`, `Remove` |
| `cli.System()` | `Info`, `Version`, `DiskUsage`, `Events`, `Login` |

Operation options are plain structs. Most are the SDK's own types re-exported under their SDK names (`ck.ContainerLogsOptions`, `ck.ImagePullOptions`, ...), and the Compose ones carry a `Stack` prefix (`ck.StackUpOptions`, `ck.StackRunOptions`, ...). You never import the moby or Compose packages, and `cli.Engine()` and `cli.Compose()` hand you the raw SDK clients when you need them.

## Interactive terminals

`Shell` is `docker exec -it`: it puts your terminal in raw mode, forwards window resizes and returns the exit code. `AttachTerminal` is `docker attach` for a container started with `TTY()` and `StdinOpen()`.

```go
code, err := cli.Container("web").Shell(ctx, os.Stdin, os.Stdout, "/bin/sh")
code, err = stack.Shell(ctx, "web", os.Stdin, os.Stdout) // docker compose exec
```

`OpenTerminal` returns the unstarted `*TerminalSession` and its `*Exec` when you want to drive it yourself. Pipes work in place of a terminal, without raw mode or resizing.

## Errors

Every operation returns a `*ck.Error` that records the operation, the resource, and a `Kind`, and unwraps to the original SDK error. The checks accept any error, wrapped or straight from an SDK:

```go
_, err := cli.Container("api").Inspect(ctx)
switch {
case ck.IsNotFoundError(err):
case ck.IsConnectionFailedError(err):
case ck.IsInvalidSpecError(err): // caught before contacting the daemon
}
if code, ok := ck.ExitStatus(err); ok { ... } // compose run/exec/up exit code
```

The checks cover the Engine's errdefs classes (`IsNotFoundError`, `IsConflictError`, `IsAlreadyExistsError`, `IsInvalidArgumentError`, `IsUnauthorizedError`, `IsPermissionDeniedError`, `IsUnavailableError`, `IsNotImplementedError`, `IsNotModifiedError`, `IsResourceExhaustedError`, `IsFailedPreconditionError`, `IsAbortedError`, `IsOutOfRangeError`, `IsDataLossError`, `IsInternalError`, `IsUnknownError`), the client's own errors (`IsConnectionFailedError`, `IsRedirectError`), context errors (`IsCanceledError`, `IsDeadlineExceededError`), the compose-go loader errors (`IsInvalidProjectError`, `IsUnsupportedAttributeError`, `IsIncompatibleAttributeError`, `IsDisabledResourceError`, `IsComposeNotFoundError`), the Compose SDK's errors (`IsIncompatibleOptionsError`, `IsUnsupportedFlagError`, `IsParsingFailedError`, `IsNoResourcesError`, `IsExitStatusError`), and this package's `IsInvalidSpecError`.

## Tests

```bash
go test ./...                     # no daemon needed
go test -tags e2e ./e2e/          # against a live daemon
go run ./examples/shop            # a two-service stack with a Go-built image
```

Pinned to the Moby API v1.57 / client v0.6, compose-go v2.17, and Compose v5.7.

## License

Apache 2.0. See [LICENSE](LICENSE).

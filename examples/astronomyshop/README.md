# Astronomy Shop

This example runs the [OpenTelemetry Astronomy Shop](https://github.com/open-telemetry/opentelemetry-demo), a web store built from about 20 microservices in a dozen languages, with traces, metrics and dashboards. The whole stack is written in Go with containerkit. There is no compose file.

## Run it

From the root of the repository:

```bash
go run ./examples/astronomyshop
```

The first run pulls a few GB of images, so give it a few minutes. When every service is healthy, the program checks that the store answers, asks the catalog database how many products it has, and prints where to go:

| What | Where |
| --- | --- |
| Store | http://localhost:8080/ |
| Load generator | http://localhost:8080/loadgen/ |
| Feature flags | http://localhost:8080/feature/ |
| Grafana | http://localhost:8080/grafana/ |
| Jaeger | http://localhost:8080/jaeger/ui/ |
| Prometheus | http://localhost:9090/ |

A load generator shops in the background, so the dashboards fill up on their own. Press Ctrl+C to stop and remove everything.

You need Docker running with about 6 GB of memory for the default setup, or about 3 GB for the store alone.

## Options

| Flag | What it does |
| --- | --- |
| `-with` | Optional parts to add to the store, comma-separated. `observability` adds Grafana, Jaeger and Prometheus. `kafka` adds Kafka and the accounting and fraud-detection services that read orders from it. The default is `observability`. Use `-with ""` for the store alone. |
| `-logs` | Stream every service's logs once the stack is up. |
| `-compose shop.yaml` | Write the stack as a compose file and exit. This doesn't need Docker. |
| `-config-dir` | Where to write the config files. The default is a folder in your user cache directory. |

## Where the config files come from

Several services need config files: the OpenTelemetry Collector's pipelines, flagd's feature flags, the SQL that creates the catalog database, and Grafana's data sources and dashboards. They live in [assets](assets), and `//go:embed` compiles them into the binary. On start, the program writes them to the config directory and bind-mounts them into the containers. That means the built binary runs anywhere, without a copy of the OpenTelemetry demo or of this repository.

## How it's put together

| File | What's in it |
| --- | --- |
| [services.go](services.go) | One function per service, each returning a `ContainerSpec` |
| [project.go](project.go) | Puts the services into a `Project`, adding Kafka and observability only when asked |
| [assets.go](assets.go) | The embedded config files and the code that writes them out |
| [config.go](config.go) | Image versions, ports and the OpenTelemetry settings every service shares |
| [main.go](main.go) | Flags, `Up`, the health checks, and `Down` on Ctrl+C |

A few things worth noticing:

- **Optional parts are plain Go.** Instead of Compose profiles, `project.go` adds the Kafka and observability services with an `if`. Services that talk to an optional part are only wired to it when it's there, so `checkout` depends on Kafka only when Kafka runs.
- **Shared settings are functions.** Every demo service sends telemetry the same way, so `telemetry(...)` returns that environment once and each service adds it with `EnvMap`.
- **A Compose service is still a container.** After `Up`, the program gets the database service with `stack.Container` and runs `psql` in it with `Exec`.

Images are pinned to demo release 3.1.0. The embedded configs are written for that release, so change both together.

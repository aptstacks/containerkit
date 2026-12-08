package main

import "fmt"

// Image versions and ports match the OpenTelemetry demo's .env for release
// 3.1.0. The embedded configs are written for these versions, so change them
// together.
const (
	demoImage    = "ghcr.io/open-telemetry/demo"
	demoVersion  = "3.1.0"
	namespace    = "opentelemetry-demo"
	ipv6Enabled  = "false"
	envPlatform  = "local"
	secretKeyUI  = "yYrECL4qbNwleYInGJYvVnSkwJuSQJ4ijPTx5tirGUXrbznFIBFVJdPl5t6O9ASw"
	postgresPass = "changeit"
	astronomyPW  = "astronomy_password"
	monitoringPW = "monitoring_password"

	collectorImage  = "ghcr.io/open-telemetry/opentelemetry-collector-releases/opentelemetry-collector-contrib:0.160.0"
	flagdImage      = "ghcr.io/open-feature/flagd:v0.16.0"
	postgresImage   = "postgres:18.6"
	valkeyImage     = "ghcr.io/valkey-io/valkey:9.1.2-alpine3.24"
	grafanaImage    = "grafana/grafana:13.2.1"
	jaegerImage     = "quay.io/jaegertracing/jaeger:2.21.0"
	prometheusImage = "quay.io/prometheus/prometheus:v3.13.3"
)

// Ports inside the stack. Only the store, the load generator and the
// observability UIs are published on the host.
const (
	adPort             = 9555
	adPrometheusPort   = 9465
	cartPort           = 7070
	checkoutPort       = 5050
	currencyPort       = 7001
	emailPort          = 6060
	paymentPort        = 50051
	productCatalogPort = 3550
	quotePort          = 8090
	recommendationPort = 9001
	shippingPort       = 50050
	frontendPort       = 8080
	envoyPort          = 8080
	envoyAdminPort     = 10000
	imageProviderPort  = 8081
	locustWebPort      = 8089
	flagdPort          = 8013
	flagdOFREPPort     = 8016
	flagdUIPort        = 4000
	valkeyPort         = 6379
	postgresPort       = 5432
	collectorGRPCPort  = 4317
	collectorHTTPPort  = 4318
	grafanaPort        = 3000
	jaegerUIPort       = 16686
	jaegerGRPCPort     = 4317
	prometheusPort     = 9090
	kafkaPort          = 9092
)

// demo returns the published image of one demo service.
func demo(service string) string {
	return fmt.Sprintf("%s:%s-%s", demoImage, demoVersion, service)
}

// addr joins a host and port, with an optional scheme such as "http".
func addr(scheme, host string, port int) string {
	if scheme == "" {
		return fmt.Sprintf("%s:%d", host, port)
	}
	return fmt.Sprintf("%s://%s:%d", scheme, host, port)
}

func port(p int) string { return fmt.Sprint(p) }

func resourceAttributes(criticality string) string {
	return fmt.Sprintf("service.namespace=%s,service.version=%s,service.criticality=%s", namespace, demoVersion, criticality)
}

// otlp is how a service sends telemetry to the collector.
type otlp int

const (
	otlpGRPC otlp = iota
	otlpHTTP
)

// telemetry returns the OpenTelemetry environment every demo service shares.
func telemetry(service, criticality string, via otlp) map[string]string {
	endpoint := addr("http", "otel-collector", collectorGRPCPort)
	if via == otlpHTTP {
		endpoint = addr("http", "otel-collector", collectorHTTPPort)
	}
	return map[string]string{
		"OTEL_SERVICE_NAME":                                        service,
		"OTEL_RESOURCE_ATTRIBUTES":                                 resourceAttributes(criticality),
		"OTEL_EXPORTER_OTLP_ENDPOINT":                              endpoint,
		"OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE":        "cumulative",
		"OTEL_EXPORTER_OTLP_METRICS_DEFAULT_HISTOGRAM_AGGREGATION": "explicit_bucket_histogram",
	}
}

// flagdEnv points a service at the feature-flag daemon.
var flagdEnv = map[string]string{"FLAGD_HOST": "flagd", "FLAGD_PORT": port(flagdPort)}

package main

import (
	"fmt"
	"time"

	ck "github.com/aptstacks/containerkit"
)

// Each function below returns one service of the OpenTelemetry demo as a
// ContainerSpec. Images, environment and health checks follow the demo's own
// compose files.

// service starts a spec with the settings every service shares.
func service(name, image string) *ck.ContainerSpec {
	return ck.NewContainer(name).Image(image).Restart(ck.RestartUnlessStopped)
}

// probe is a health check that runs a command without a shell.
func probe(start, retries int, cmd ...string) ck.HealthCheck {
	return ck.HealthCheck{
		Cmd:         cmd,
		StartPeriod: time.Duration(start) * time.Second,
		Interval:    5 * time.Second,
		Timeout:     5 * time.Second,
		Retries:     retries,
	}
}

// shellProbe is a health check run by the image's shell.
func shellProbe(start, retries int, script string) ck.HealthCheck {
	return ck.HealthCheck{
		Shell:       script,
		StartPeriod: time.Duration(start) * time.Second,
		Interval:    5 * time.Second,
		Timeout:     5 * time.Second,
		Retries:     retries,
	}
}

// grpcProbe uses the grpc_health_probe binary the Go services ship with.
func grpcProbe(p, retries int) ck.HealthCheck {
	h := probe(90, retries, "/bin/grpc_health_probe", "-addr=127.0.0.1:"+port(p))
	h.Timeout = 10 * time.Second
	return h
}

// readOnlyConfig mounts one of the embedded config files read-only. The
// shared SELinux label (":z") lets containers read it on hosts that enforce
// SELinux, such as Fedora and RHEL. Other hosts ignore it.
func readOnlyConfig(hostPath, target string) *ck.BindMount {
	return ck.NewBindMount(hostPath, target).ReadOnly().Relabel(ck.RelabelShared)
}

// Storage and plumbing.

func astronomyDB(cfg func(string) string) *ck.ContainerSpec {
	return service("astronomy-db", postgresImage).
		Env("POSTGRES_PASSWORD", postgresPass).
		Command("postgres", "-c", "shared_preload_libraries=pg_stat_statements").
		BindMount(readOnlyConfig(cfg("postgresql/init.sql"), "/docker-entrypoint-initdb.d/init.sql")).
		Healthcheck(shellProbe(30, 20, "pg_isready -U astronomy_user -d astronomy_db"))
}

func valkeyCart() *ck.ContainerSpec {
	return service("valkey-cart", valkeyImage).
		User("valkey").
		Expose(valkeyPort).
		Healthcheck(shellProbe(5, 10, "valkey-cli ping"))
}

// otelCollector receives every service's telemetry. With observability on,
// it also loads the config that forwards traces to Jaeger and metrics to
// Prometheus.
func otelCollector(cfg func(string) string, observability bool) *ck.ContainerSpec {
	args := []string{"--config=/etc/otelcol-config.yml"}
	if observability {
		args = append(args, "--config=/etc/otelcol-config-observability.yml")
	}
	args = append(args, "--config=/etc/otelcol-config-extras.yml")

	s := service("otel-collector", collectorImage).
		User("0:0").
		Command(args...).
		EnvMap(map[string]string{
			"OTEL_COLLECTOR_HOST":          "0.0.0.0",
			"OTEL_COLLECTOR_PORT_GRPC":     port(collectorGRPCPort),
			"OTEL_COLLECTOR_PORT_HTTP":     port(collectorHTTPPort),
			"FRONTEND_PROXY_ADDR":          addr("", "frontend-proxy", envoyPort),
			"IMAGE_PROVIDER_HOST":          "image-provider",
			"IMAGE_PROVIDER_PORT":          port(imageProviderPort),
			"POSTGRES_HOST":                "astronomy-db",
			"POSTGRES_PORT":                port(postgresPort),
			"POSTGRES_MONITORING_PASSWORD": monitoringPW,
			"AD_PROMETHEUS_PORT":           port(adPrometheusPort),
			"GOMEMLIMIT":                   "160MiB",
		}).
		BindMount(readOnlyConfig(cfg("otel-collector/otelcol-config.yml"), "/etc/otelcol-config.yml")).
		BindMount(readOnlyConfig(cfg("otel-collector/otelcol-config-extras.yml"), "/etc/otelcol-config-extras.yml")).
		Expose(collectorGRPCPort).
		Expose(collectorHTTPPort)
	if observability {
		s.BindMount(readOnlyConfig(cfg("otel-collector/otelcol-config-observability.yml"), "/etc/otelcol-config-observability.yml"))
	}
	return s
}

func flagd(cfg func(string) string) *ck.ContainerSpec {
	return service("flagd", flagdImage).
		Command("start", "--uri", "file:./etc/flagd/demo.flagd.json").
		EnvMap(telemetry("flagd", "low", otlpHTTP)).
		Env("OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf").
		Env("GOMEMLIMIT", "60MiB").
		BindMount(readOnlyConfig(cfg("flagd"), "/etc/flagd")).
		Expose(flagdPort).
		Expose(flagdOFREPPort)
}

// flagdUI edits the same flag file flagd reads, so it mounts it read-write.
func flagdUI(cfg func(string) string) *ck.ContainerSpec {
	return service("flagd-ui", demo("flagd-ui")).
		EnvMap(telemetry("flagd-ui", "low", otlpHTTP)).
		Env("FLAGD_UI_PORT", port(flagdUIPort)).
		Env("SECRET_KEY_BASE", secretKeyUI).
		Env("PHX_HOST", "localhost").
		BindMount(ck.NewBindMount(cfg("flagd"), "/app/data").Relabel(ck.RelabelShared)).
		Expose(flagdUIPort).
		Healthcheck(shellProbe(10, 20, fmt.Sprintf("bash -c 'echo > /dev/tcp/127.0.0.1/%d'", flagdUIPort))).
		DependsOn("otel-collector", "flagd")
}

// The store's backend services.

func ad() *ck.ContainerSpec {
	return service("ad", demo("ad")).
		EnvMap(telemetry("ad", "medium", otlpHTTP)).
		EnvMap(flagdEnv).
		Env("AD_PORT", port(adPort)).
		Env("AD_PROMETHEUS_PORT", port(adPrometheusPort)).
		Env("OTEL_LOGS_EXPORTER", "otlp").
		Env("OTEL_EXPERIMENTAL_SDK_TELEMETRY_VERSION", "latest").
		Expose(adPort).
		Healthcheck(shellProbe(20, 20, fmt.Sprintf("bash -c 'echo > /dev/tcp/127.0.0.1/%d'", adPort))).
		DependsOn("otel-collector", "flagd")
}

func cart() *ck.ContainerSpec {
	return service("cart", demo("cart")).
		EnvMap(telemetry("cart", "high", otlpGRPC)).
		EnvMap(flagdEnv).
		Env("CART_PORT", port(cartPort)).
		Env("ASPNETCORE_HTTP_PORTS", port(cartPort)).
		Env("VALKEY_ADDR", addr("", "valkey-cart", valkeyPort)).
		Expose(cartPort).
		DependsOnHealthy("valkey-cart").
		DependsOn("otel-collector", "flagd")
}

// checkout publishes orders to Kafka when the full profile is on.
func checkout(withKafka bool) *ck.ContainerSpec {
	s := service("checkout", demo("checkout")).
		EnvMap(telemetry("checkout", "critical", otlpHTTP)).
		EnvMap(flagdEnv).
		EnvMap(map[string]string{
			"CHECKOUT_PORT":               port(checkoutPort),
			"CART_ADDR":                   addr("", "cart", cartPort),
			"CURRENCY_ADDR":               addr("", "currency", currencyPort),
			"EMAIL_ADDR":                  addr("http", "email", emailPort),
			"PAYMENT_ADDR":                addr("", "payment", paymentPort),
			"PRODUCT_CATALOG_ADDR":        addr("", "product-catalog", productCatalogPort),
			"SHIPPING_ADDR":               addr("http", "shipping", shippingPort),
			"GOMEMLIMIT":                  "64MiB",
			"OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf",
			"OTEL_GO_X_OBSERVABILITY":     "true",
		}).
		Expose(checkoutPort).
		Healthcheck(grpcProbe(checkoutPort, 30)).
		DependsOn("cart", "product-catalog", "shipping", "otel-collector", "flagd").
		DependsOnHealthy("currency", "email", "payment")
	if withKafka {
		s.Env("KAFKA_ADDR", addr("", "kafka", kafkaPort)).
			Env("KAFKA_TOPIC", "orders").
			DependsOnHealthy("kafka")
	}
	return s
}

func currency() *ck.ContainerSpec {
	return service("currency", demo("currency")).
		EnvMap(telemetry("currency", "high", otlpGRPC)).
		Env("CURRENCY_PORT", port(currencyPort)).
		Env("IPV6_ENABLED", ipv6Enabled).
		Env("VERSION", demoVersion).
		Expose(currencyPort).
		Healthcheck(shellProbe(10, 20, "nc -z 127.0.0.1 "+port(currencyPort))).
		DependsOn("otel-collector")
}

func email() *ck.ContainerSpec {
	return service("email", demo("email")).
		EnvMap(telemetry("email", "medium", otlpHTTP)).
		EnvMap(flagdEnv).
		Env("APP_ENV", "production").
		Env("EMAIL_PORT", port(emailPort)).
		Expose(emailPort).
		Healthcheck(probe(10, 20, "ruby", "-e", fmt.Sprintf("require 'socket'; TCPSocket.new('127.0.0.1', %d).close", emailPort))).
		DependsOn("otel-collector")
}

func payment() *ck.ContainerSpec {
	check := fmt.Sprintf("const c=new (require('net').Socket)();c.setTimeout(2000);"+
		"c.connect(%d,'127.0.0.1',()=>{c.destroy();process.exit(0)});"+
		"c.on('error',()=>process.exit(1));c.on('timeout',()=>process.exit(1))", paymentPort)
	return service("payment", demo("payment")).
		EnvMap(telemetry("payment", "critical", otlpGRPC)).
		EnvMap(flagdEnv).
		Env("PAYMENT_PORT", port(paymentPort)).
		Env("IPV6_ENABLED", ipv6Enabled).
		Env("OTEL_EXPORTER_OTLP_PROTOCOL", "grpc").
		Expose(paymentPort).
		Healthcheck(probe(10, 20, "/nodejs/bin/node", "-e", check)).
		DependsOn("otel-collector", "flagd")
}

func productCatalog(cfg func(string) string) *ck.ContainerSpec {
	return service("product-catalog", demo("product-catalog")).
		EnvMap(telemetry("product-catalog", "high", otlpGRPC)).
		EnvMap(flagdEnv).
		EnvMap(map[string]string{
			"PRODUCT_CATALOG_PORT":          port(productCatalogPort),
			"GOMEMLIMIT":                    "64MiB",
			"OTEL_GO_X_OBSERVABILITY":       "true",
			"OTEL_CONFIG_FILE":              "/otel-config.yml",
			"OTEL_SEMCONV_STABILITY_OPT_IN": "database",
			"DB_CONNECTION_STRING":          "postgres://astronomy_user:" + astronomyPW + "@astronomy-db/astronomy_db?sslmode=disable",
		}).
		BindMount(readOnlyConfig(cfg("product-catalog/otel-config.yml"), "/otel-config.yml")).
		Expose(productCatalogPort).
		Healthcheck(grpcProbe(productCatalogPort, 36)).
		DependsOn("otel-collector", "flagd").
		DependsOnHealthy("astronomy-db")
}

func quote() *ck.ContainerSpec {
	return service("quote", demo("quote")).
		EnvMap(telemetry("quote", "low", otlpHTTP)).
		Env("QUOTE_PORT", port(quotePort)).
		Env("IPV6_ENABLED", ipv6Enabled).
		Env("OTEL_PHP_AUTOLOAD_ENABLED", "true").
		Env("OTEL_PHP_INTERNAL_METRICS_ENABLED", "true").
		Expose(quotePort).
		Healthcheck(probe(10, 20, "php", "-r", fmt.Sprintf("fsockopen('127.0.0.1', %d) or die('fail');", quotePort))).
		DependsOn("otel-collector")
}

func recommendation() *ck.ContainerSpec {
	return service("recommendation", demo("recommendation")).
		EnvMap(telemetry("recommendation", "medium", otlpHTTP)).
		EnvMap(flagdEnv).
		Env("RECOMMENDATION_PORT", port(recommendationPort)).
		Env("PRODUCT_CATALOG_ADDR", addr("", "product-catalog", productCatalogPort)).
		Env("OTEL_EXPERIMENTAL_SDK_TELEMETRY_VERSION", "latest").
		Expose(recommendationPort).
		Healthcheck(shellProbe(20, 20, "nc -z 127.0.0.1 "+port(recommendationPort))).
		DependsOn("product-catalog", "otel-collector", "flagd")
}

func shipping() *ck.ContainerSpec {
	return service("shipping", demo("shipping")).
		EnvMap(telemetry("shipping", "high", otlpHTTP)).
		EnvMap(flagdEnv).
		Env("SHIPPING_PORT", port(shippingPort)).
		Env("QUOTE_ADDR", addr("http", "quote", quotePort)).
		Env("IPV6_ENABLED", ipv6Enabled).
		Env("OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf").
		Expose(shippingPort).
		Healthcheck(probe(10, 20, "/app/healthcheck")).
		DependsOn("otel-collector", "flagd")
}

func imageProvider() *ck.ContainerSpec {
	return service("image-provider", demo("image-provider")).
		Env("OTEL_SERVICE_NAME", "image-provider").
		Env("OTEL_RESOURCE_ATTRIBUTES", resourceAttributes("low")).
		Env("OTEL_COLLECTOR_HOST", "otel-collector").
		Env("OTEL_COLLECTOR_PORT_GRPC", port(collectorGRPCPort)).
		Env("IMAGE_PROVIDER_PORT", port(imageProviderPort)).
		Expose(imageProviderPort).
		Healthcheck(probe(10, 20, "wget", "--quiet", "--tries=1", "--spider", addr("http", "127.0.0.1", imageProviderPort)+"/status")).
		DependsOn("otel-collector")
}

// The storefront, its proxy and the load generator.

func frontend() *ck.ContainerSpec {
	check := fmt.Sprintf("require('net').connect(%d,require('os').hostname(),()=>process.exit(0)).on('error',()=>process.exit(1))", frontendPort)
	h := probe(60, 5, "/nodejs/bin/node", "-e", check)
	h.Interval, h.Timeout = 10*time.Second, 10*time.Second
	return service("frontend", demo("frontend")).
		EnvMap(telemetry("frontend", "critical", otlpGRPC)).
		EnvMap(flagdEnv).
		EnvMap(map[string]string{
			"PORT":                  port(frontendPort),
			"FRONTEND_ADDR":         addr("", "frontend", frontendPort),
			"AD_ADDR":               addr("", "ad", adPort),
			"CART_ADDR":             addr("", "cart", cartPort),
			"CHECKOUT_ADDR":         addr("", "checkout", checkoutPort),
			"CURRENCY_ADDR":         addr("", "currency", currencyPort),
			"PRODUCT_CATALOG_ADDR":  addr("", "product-catalog", productCatalogPort),
			"RECOMMENDATION_ADDR":   addr("", "recommendation", recommendationPort),
			"SHIPPING_ADDR":         addr("http", "shipping", shippingPort),
			"ENV_PLATFORM":          envPlatform,
			"OTEL_COLLECTOR_HOST":   "otel-collector",
			"WEB_OTEL_SERVICE_NAME": "frontend-web",
			"PUBLIC_OTEL_EXPORTER_OTLP_TRACES_ENDPOINT": addr("http", "localhost", envoyPort) + "/otlp-http/v1/traces",
		}).
		Expose(frontendPort).
		Healthcheck(h).
		DependsOn("cart", "checkout", "product-catalog", "shipping", "otel-collector", "flagd").
		DependsOnHealthy("ad", "currency", "quote", "recommendation", "image-provider")
}

func loadGenerator() *ck.ContainerSpec {
	return service("load-generator", demo("load-generator")).
		EnvMap(telemetry("load-generator", "low", otlpGRPC)).
		EnvMap(flagdEnv).
		EnvMap(map[string]string{
			"LOCUST_WEB_PORT":                          port(locustWebPort),
			"LOCUST_WEB_HOST":                          "0.0.0.0",
			"LOCUST_HOST":                              addr("http", "frontend-proxy", envoyPort),
			"LOCUST_USERS":                             "5",
			"LOCUST_HEADLESS":                          "false",
			"LOCUST_AUTOSTART":                         "true",
			"LOCUST_BROWSER_TRAFFIC_ENABLED":           "true",
			"LOCUST_HTTP_USER_WEIGHT":                  "9",
			"LOCUST_BROWSER_USER_WEIGHT":               "1",
			"OTEL_PYTHON_SDK_INTERNAL_METRICS_ENABLED": "true",
			"PROTOCOL_BUFFERS_PYTHON_IMPLEMENTATION":   "python",
			"FLAGD_OFREP_PORT":                         port(flagdOFREPPort),
		}).
		Port(locustWebPort, locustWebPort).
		Healthcheck(probe(30, 20, "python3", "-c", fmt.Sprintf("import socket; socket.create_connection(('127.0.0.1',%d),2).close()", locustWebPort))).
		DependsOnHealthy("frontend").
		DependsOn("flagd")
}

// frontendProxy is Envoy in front of the store. It also routes /grafana,
// /jaeger and /feature to the UIs behind it.
func frontendProxy() *ck.ContainerSpec {
	return service("frontend-proxy", demo("frontend-proxy")).
		EnvMap(map[string]string{
			"ENVOY_PORT":               port(envoyPort),
			"ENVOY_ADDR":               "0.0.0.0",
			"ENVOY_ADMIN_PORT":         port(envoyAdminPort),
			"FRONTEND_HOST":            "frontend",
			"FRONTEND_PORT":            port(frontendPort),
			"LOCUST_WEB_HOST":          "load-generator",
			"LOCUST_WEB_PORT":          port(locustWebPort),
			"GRAFANA_HOST":             "grafana",
			"GRAFANA_PORT":             port(grafanaPort),
			"JAEGER_HOST":              "jaeger",
			"JAEGER_UI_PORT":           port(jaegerUIPort),
			"FLAGD_HOST":               "flagd",
			"FLAGD_PORT":               port(flagdPort),
			"FLAGD_UI_HOST":            "flagd-ui",
			"FLAGD_UI_PORT":            port(flagdUIPort),
			"IMAGE_PROVIDER_HOST":      "image-provider",
			"IMAGE_PROVIDER_PORT":      port(imageProviderPort),
			"OTEL_COLLECTOR_HOST":      "otel-collector",
			"OTEL_COLLECTOR_PORT_GRPC": port(collectorGRPCPort),
			"OTEL_COLLECTOR_PORT_HTTP": port(collectorHTTPPort),
			"OTEL_SERVICE_NAME":        "frontend-proxy",
			"OTEL_SERVICE_NAMESPACE":   namespace,
			"OTEL_RESOURCE_ATTRIBUTES": resourceAttributes("critical"),
			// Envoy's config template expects these too, for upstream
			// services this example leaves out.
			"OPAMP_SERVER_HOST":    "opamp-server",
			"OPAMP_SERVER_UI_PORT": "4321",
			"FIREPIT_HOST":         "firepit",
			"FIREPIT_PORT":         "8080",
			"TELEMETRY_DOCS_HOST":  "telemetry-docs",
			"TELEMETRY_DOCS_PORT":  "8000",
			"CHATBOT_HOST":         "chatbot",
			"CHATBOT_PORT":         "7860",
		}).
		Port(envoyPort, envoyPort).
		Healthcheck(probe(10, 20, "bash", "-c", "echo > /dev/tcp/127.0.0.1/"+port(envoyPort))).
		DependsOnHealthy("frontend", "flagd-ui").
		DependsOn("load-generator")
}

// The full profile: Kafka and the two services that consume orders from it.

func kafka() *ck.ContainerSpec {
	h := shellProbe(10, 10, "nc -z kafka "+port(kafkaPort))
	h.Timeout = 10 * time.Second
	return service("kafka", demo("kafka")).
		EnvMap(telemetry("kafka", "low", otlpHTTP)).
		EnvMap(map[string]string{
			"KAFKA_ADVERTISED_LISTENERS":              "PLAINTEXT://kafka:9092",
			"KAFKA_LISTENERS":                         "PLAINTEXT://kafka:9092,CONTROLLER://kafka:9093",
			"KAFKA_CONTROLLER_QUORUM_VOTERS":          "1@kafka:9093",
			"KAFKA_HEAP_OPTS":                         "-Xmx400m -Xms400m",
			"OTEL_EXPERIMENTAL_SDK_TELEMETRY_VERSION": "latest",
		}).
		Expose(kafkaPort).
		Healthcheck(h)
}

func accounting() *ck.ContainerSpec {
	return service("accounting", demo("accounting")).
		EnvMap(telemetry("accounting", "low", otlpHTTP)).
		Env("KAFKA_ADDR", addr("", "kafka", kafkaPort)).
		Env("KAFKA_TOPIC", "orders").
		Env("DB_CONNECTION_STRING", "Host=astronomy-db;Username=astronomy_user;Password="+astronomyPW+";Database=astronomy_db").
		Env("OTEL_DOTNET_AUTO_TRACES_ENTITYFRAMEWORKCORE_INSTRUMENTATION_ENABLED", "false").
		DependsOn("otel-collector").
		DependsOnHealthy("kafka")
}

func fraudDetection() *ck.ContainerSpec {
	return service("fraud-detection", demo("fraud-detection")).
		EnvMap(telemetry("fraud-detection", "low", otlpHTTP)).
		EnvMap(flagdEnv).
		Env("KAFKA_ADDR", addr("", "kafka", kafkaPort)).
		Env("KAFKA_TOPIC", "orders").
		Env("OTEL_INSTRUMENTATION_KAFKA_EXPERIMENTAL_SPAN_ATTRIBUTES", "true").
		Env("OTEL_INSTRUMENTATION_MESSAGING_EXPERIMENTAL_RECEIVE_TELEMETRY_ENABLED", "true").
		Env("OTEL_EXPERIMENTAL_SDK_TELEMETRY_VERSION", "latest").
		DependsOn("otel-collector").
		DependsOnHealthy("kafka")
}

// The observability profile: traces in Jaeger, metrics in Prometheus,
// dashboards in Grafana.

func jaeger(cfg func(string) string) *ck.ContainerSpec {
	return service("jaeger", jaegerImage).
		Command("--config=file:/etc/jaeger/config.yml").
		EnvMap(map[string]string{
			"JAEGER_HOST":              "0.0.0.0",
			"JAEGER_GRPC_PORT":         port(jaegerGRPCPort),
			"PROMETHEUS_ADDR":          addr("", "prometheus", prometheusPort),
			"OTEL_COLLECTOR_HOST":      "otel-collector",
			"OTEL_COLLECTOR_PORT_HTTP": port(collectorHTTPPort),
			"MEMORY_MAX_TRACES":        "25000",
		}).
		BindMount(readOnlyConfig(cfg("jaeger/config.yml"), "/etc/jaeger/config.yml")).
		BindMount(readOnlyConfig(cfg("jaeger/ui-config.json"), "/etc/jaeger/ui-config.json")).
		Port(jaegerUIPort, jaegerUIPort)
}

func prometheus(cfg func(string) string) *ck.ContainerSpec {
	return service("prometheus", prometheusImage).
		Command(
			"--web.console.templates=/etc/prometheus/consoles",
			"--web.console.libraries=/etc/prometheus/console_libraries",
			"--storage.tsdb.retention.time=7d",
			"--config.file=/etc/prometheus/prometheus-config.yaml",
			"--storage.tsdb.path=/prometheus",
			"--web.enable-lifecycle",
			"--web.route-prefix=/",
			"--web.enable-otlp-receiver",
			"--enable-feature=exemplar-storage",
		).
		BindMount(readOnlyConfig(cfg("prometheus/prometheus-config.yaml"), "/etc/prometheus/prometheus-config.yaml")).
		Port(prometheusPort, prometheusPort)
}

func grafana(cfg func(string) string) *ck.ContainerSpec {
	return service("grafana", grafanaImage).
		BindMount(readOnlyConfig(cfg("grafana/grafana.ini"), "/etc/grafana/grafana.ini")).
		BindMount(readOnlyConfig(cfg("grafana/provisioning"), "/etc/grafana/provisioning")).
		Port(grafanaPort, grafanaPort).
		DependsOn("prometheus", "jaeger")
}

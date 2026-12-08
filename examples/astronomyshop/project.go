package main

import (
	"fmt"
	"slices"
	"strings"

	ck "github.com/aptstacks/containerkit"
)

// The parts of the demo you can turn on. The store is always included.
const (
	partStore         = "store"
	partKafka         = "kafka"
	partObservability = "observability"
)

// buildProject assembles the Astronomy Shop as one Compose project. Because
// the stack is Go code, optional parts are plain if statements: a service is
// only added when its part is on, and services that talk to an optional part
// are wired to it only when it's there.
func buildProject(cfg func(string) string, parts []string) *ck.Project {
	withKafka := slices.Contains(parts, partKafka)
	withObservability := slices.Contains(parts, partObservability)

	proj := ck.NewProject("astronomy-shop")
	for _, s := range []*ck.ContainerSpec{
		astronomyDB(cfg),
		valkeyCart(),
		otelCollector(cfg, withObservability),
		flagd(cfg),
		flagdUI(cfg),
		ad(),
		cart(),
		checkout(withKafka),
		currency(),
		email(),
		payment(),
		productCatalog(cfg),
		quote(),
		recommendation(),
		shipping(),
		imageProvider(),
		frontend(),
		loadGenerator(),
		frontendProxy(),
	} {
		proj.Service(s)
	}
	if withKafka {
		proj.Service(kafka()).Service(accounting()).Service(fraudDetection())
	}
	if withObservability {
		proj.Service(jaeger(cfg)).Service(prometheus(cfg)).Service(grafana(cfg))
	}
	return proj
}

// parseParts reads the -with flag: a comma-separated list of optional parts.
func parseParts(flag string) ([]string, error) {
	parts := []string{partStore}
	for _, p := range strings.Split(flag, ",") {
		p = strings.TrimSpace(p)
		switch p {
		case "", partStore:
		case partKafka, partObservability:
			if !slices.Contains(parts, p) {
				parts = append(parts, p)
			}
		default:
			return nil, fmt.Errorf("unknown part %q: use %s or %s", p, partKafka, partObservability)
		}
	}
	return parts, nil
}

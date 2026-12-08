// Command astronomyshop runs the OpenTelemetry Astronomy Shop, a
// microservice store of about 20 services in many languages, as a Compose
// stack defined entirely in Go.
//
// The demo's own images are pulled from ghcr.io. The configs they need
// (collector pipelines, feature flags, the catalog database, Grafana
// dashboards) are embedded in this binary and written out on start, so it
// runs from anywhere.
//
//	go run ./examples/astronomyshop                        # store plus Grafana, Jaeger and Prometheus
//	go run ./examples/astronomyshop -with ""               # store only
//	go run ./examples/astronomyshop -with kafka,observability
//	go run ./examples/astronomyshop -compose shop.yaml     # write the compose file and exit
//
// It needs a running Docker daemon with about 6 GB of memory. Press Ctrl+C to
// stop and remove the stack.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"

	ck "github.com/aptstacks/containerkit"
)

func main() {
	with := flag.String("with", partObservability, "optional parts to add to the store, comma-separated: "+partKafka+", "+partObservability)
	configDir := flag.String("config-dir", defaultConfigDir(), "where to write the embedded config files")
	composeFile := flag.String("compose", "", "write the stack as a compose file to this path and exit, without Docker")
	follow := flag.Bool("logs", false, "stream every service's logs once the stack is up")
	flag.Parse()

	if err := run(*with, *configDir, *composeFile, *follow); err != nil {
		log.Fatal(err)
	}
}

func run(with, configDir, composeFile string, follow bool) error {
	parts, err := parseParts(with)
	if err != nil {
		return err
	}
	cfg, err := writeAssets(configDir)
	if err != nil {
		return err
	}
	proj := buildProject(cfg, parts)

	// The project is plain data until it's bound to a daemon, so it can be
	// checked and exported without Docker.
	if composeFile != "" {
		if err := proj.WriteYAML(composeFile); err != nil {
			return err
		}
		fmt.Printf("wrote %s (configs in %s)\n", composeFile, cfg(""))
		return nil
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	cli, err := ck.Connect()
	if err != nil {
		return err
	}
	defer cli.Close()

	stack, err := cli.Stacks().Bind(proj)
	if err != nil {
		return err
	}
	// Down runs even after Ctrl+C, so it gets its own context.
	defer func() {
		fmt.Println("removing the stack")
		if err := stack.Down(context.Background(), ck.StackDownOptions{RemoveVolumes: true, RemoveOrphans: true}); err != nil {
			log.Print(err)
		}
	}()

	fmt.Printf("starting the Astronomy Shop (%s); the first run pulls a few GB of images\n", strings.Join(parts, ", "))
	err = stack.Up(ctx, ck.StackUpOptions{RemoveOrphans: true, Wait: true, WaitTimeout: 15 * time.Minute})
	if err != nil {
		return err
	}
	if err := checkStore(ctx); err != nil {
		return err
	}
	if err := countProducts(ctx, stack); err != nil {
		return err
	}
	printURLs(parts)

	if follow {
		err := stack.Logs(ctx, os.Stdout, os.Stderr, ck.StackLogOptions{Follow: true, Tail: "20"})
		if err != nil && !errors.Is(err, context.Canceled) {
			return err
		}
	}
	<-ctx.Done()
	return nil
}

// checkStore waits for the storefront to answer through the Envoy proxy.
func checkStore(ctx context.Context) error {
	url := addr("http", "localhost", envoyPort) + "/"
	deadline := time.Now().Add(2 * time.Minute)
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		res, err := http.DefaultClient.Do(req)
		if err == nil {
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return nil
			}
			err = fmt.Errorf("status %s", res.Status)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("store at %s is not answering: %w", url, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

// countProducts shows that a Compose service is also an ordinary container:
// it runs psql inside the catalog database.
func countProducts(ctx context.Context, stack *ck.Stack) error {
	db, err := stack.Container(ctx, "astronomy-db")
	if err != nil {
		return err
	}
	res, err := db.Exec(ctx, "psql", "-U", "astronomy_user", "-d", "astronomy_db", "-tAc", "select count(*) from catalog.products")
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("psql: %s", strings.TrimSpace(res.Stderr))
	}
	fmt.Printf("the catalog has %s products\n", strings.TrimSpace(res.Stdout))
	return nil
}

func printURLs(parts []string) {
	store := addr("http", "localhost", envoyPort)
	fmt.Println()
	fmt.Println("The Astronomy Shop is up. Press Ctrl+C to stop it.")
	fmt.Printf("  Store           %s/\n", store)
	fmt.Printf("  Load generator  %s/loadgen/\n", store)
	fmt.Printf("  Feature flags   %s/feature/\n", store)
	if slices.Contains(parts, partObservability) {
		fmt.Printf("  Grafana         %s/grafana/\n", store)
		fmt.Printf("  Jaeger          %s/jaeger/ui/\n", store)
		fmt.Printf("  Prometheus      %s/\n", addr("http", "localhost", prometheusPort))
	}
	fmt.Println()
}

// defaultConfigDir is a per-user cache directory. Docker Desktop shares the
// home directory with its VM by default, so bind mounts from it work there
// too.
func defaultConfigDir() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "containerkit", "astronomy-shop")
}

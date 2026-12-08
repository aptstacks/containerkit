package containerkit

import (
	"context"
	"fmt"
	"github.com/docker/compose/v5/pkg/dryrun"
	"io"

	"github.com/docker/cli/cli/command"
	cliflags "github.com/docker/cli/cli/flags"
	"github.com/docker/compose/v5/pkg/api"
	"github.com/docker/compose/v5/pkg/compose"
	"github.com/moby/moby/client"
)

// Dialer configures how [Client] reaches the daemon. Start one with
// [NewDialer], chain settings, then call [Dialer.Connect]. The zero
// configuration reads DOCKER_HOST, DOCKER_API_VERSION, DOCKER_CERT_PATH and
// DOCKER_TLS_VERIFY, the same as the docker CLI.
type Dialer struct {
	host       string
	apiVersion string
	tls        *[3]string
	progress   io.Writer
	maxConc    int
	dryRun     bool
}

// NewDialer starts a Dialer with environment defaults.
func NewDialer() *Dialer { return &Dialer{} }

// Host sets the daemon address, such as "unix:///var/run/docker.sock" or
// "tcp://10.0.0.5:2376".
func (d *Dialer) Host(host string) *Dialer {
	d.host = host
	return d
}

// APIVersion pins the Engine API version instead of negotiating it.
func (d *Dialer) APIVersion(version string) *Dialer {
	d.apiVersion = version
	return d
}

// TLS uses client certificates from files.
func (d *Dialer) TLS(caFile, certFile, keyFile string) *Dialer {
	d.tls = &[3]string{caFile, certFile, keyFile}
	return d
}

// ComposeOutput sends Compose's human-readable output (build logs, prompts)
// to w. By default it is discarded.
func (d *Dialer) ComposeOutput(w io.Writer) *Dialer {
	d.progress = w
	return d
}

// MaxConcurrency limits parallel Engine calls made by Compose operations.
func (d *Dialer) MaxConcurrency(n int) *Dialer {
	d.maxConc = n
	return d
}

// DryRun makes Compose operations report what they would do without doing
// it. Engine operations are unaffected.
func (d *Dialer) DryRun() *Dialer {
	d.dryRun = true
	return d
}

// Connect builds the Engine client and the in-process Compose service on top
// of it. It does not contact the daemon; call [Client.Ping] to check.
func (d *Dialer) Connect() (*Client, error) {
	opts := []client.Opt{client.FromEnv}
	if d.host == "" {
		// Resolve the daemon the way the docker CLI does: DOCKER_HOST, then
		// DOCKER_CONTEXT, then the current context in the docker config.
		// Docker Desktop, colima and remote contexts all depend on this.
		epOpts, err := contextEndpoint()
		if err != nil {
			return nil, newError("connect", "docker context", err)
		}
		opts = append(opts, epOpts...)
	} else {
		opts = append(opts, client.WithHost(d.host))
	}
	if d.tls != nil {
		opts = append(opts, client.WithTLSClientConfig(d.tls[0], d.tls[1], d.tls[2]))
	}
	if d.apiVersion != "" {
		opts = append(opts, client.WithAPIVersion(d.apiVersion))
	}
	engine, err := client.New(opts...)
	if err != nil {
		return nil, newError("connect", "engine", err)
	}

	cli, err := command.NewDockerCli(command.WithAPIClient(engine))
	if err != nil {
		engine.Close()
		return nil, newError("connect", "compose", err)
	}
	var initOpts []command.CLIOption
	if d.dryRun {
		// The Compose SDK's WithDryRun is undone when custom output streams
		// are set, so wrap the Engine client in its dry-run client here.
		initOpts = append(initOpts, command.WithInitializeClient(func(c *command.DockerCli) (client.APIClient, error) {
			return dryrun.NewDryRunClient(engine, c)
		}))
	}
	if err := cli.Initialize(cliflags.NewClientOptions(), initOpts...); err != nil {
		engine.Close()
		return nil, newError("connect", "compose", err)
	}
	var copts []compose.Option
	out := d.progress
	if out == nil {
		out = io.Discard
	}
	copts = append(copts, compose.WithOutputStream(out), compose.WithErrorStream(out))
	if d.maxConc > 0 {
		copts = append(copts, compose.WithMaxConcurrency(d.maxConc))
	}
	if d.dryRun {
		copts = append(copts, compose.WithDryRun)
	}
	svc, err := compose.NewComposeService(cli, copts...)
	if err != nil {
		engine.Close()
		return nil, newError("connect", "compose", err)
	}
	return &Client{engine: engine, compose: svc}, nil
}

// Connect is NewDialer().Connect(): the daemon the docker CLI would use.
func Connect() (*Client, error) { return NewDialer().Connect() }

// Client is one daemon connection with both the Engine API and the Compose
// runtime. Engine operations are methods on Client and on [Container];
// Compose operations are methods on [Stack].
type Client struct {
	engine  *client.Client
	compose api.Compose
}

// Engine returns the underlying moby Engine client, for calls this package
// does not wrap.
func (c *Client) Engine() *client.Client { return c.engine }

// Compose returns the underlying Compose SDK service, for calls this package
// does not wrap.
func (c *Client) Compose() api.Compose { return c.compose }

// Ping checks that the daemon answers and negotiates the API version.
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.engine.Ping(ctx, PingOptions{NegotiateAPIVersion: true})
	return wrapOp("ping", err)
}

// Close releases the daemon connection.
func (c *Client) Close() error { return c.engine.Close() }

// contextEndpoint returns client options for the docker CLI's active
// endpoint, including TLS settings and ssh:// connection helpers.
func contextEndpoint() ([]client.Opt, error) {
	cli, err := command.NewDockerCli()
	if err != nil {
		return nil, err
	}
	if err := cli.Initialize(cliflags.NewClientOptions()); err != nil {
		return nil, err
	}
	// DockerEndpoint falls back to the default socket when the context is
	// missing; report that instead of dialing the wrong daemon.
	if name := cli.CurrentContext(); name != command.DefaultContextName {
		if _, err := cli.ContextStore().GetMetadata(name); err != nil {
			return nil, fmt.Errorf("docker context %q: %w", name, err)
		}
	}
	ep := cli.DockerEndpoint()
	return ep.ClientOpts()
}

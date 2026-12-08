package containerkit

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	cerrdefs "github.com/containerd/errdefs"

	composeerr "github.com/compose-spec/compose-go/v2/errdefs"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/docker/compose/v5/pkg/api"
)

// StackContainer is one container row of [Stack.Ps].
type StackContainer = api.ContainerSummary

// Stack is a Compose project bound to a [Client]. Get one from
// [Stacks.Bind] for a project built in Go, or [Stacks.Load] for compose
// files on disk. Every Compose operation is a method on Stack.
type Stack struct {
	client  *Client
	project *types.Project
}

// Stacks holds Compose operations that are not tied to one loaded project.
// Get it from [Client.Stacks].
type Stacks struct{ c *Client }

// Stacks groups Compose entry points: bind a Go-built project, load compose
// files, list running projects.
func (c *Client) Stacks() *Stacks { return &Stacks{c: c} }

// Bind binds a Go-built project to this client. It validates the project.
//
// As with docker compose --profile, services that have profiles start only
// when one of their profiles is given ("*" activates all), or when an
// operation names them explicitly. Services without profiles always start.
func (g *Stacks) Bind(p *Project, profiles ...string) (*Stack, error) {
	c := g.c
	proj, err := p.ComposeProject()
	if err != nil {
		return nil, err
	}
	// Compose reads env-sourced secrets, configs and build secrets from the
	// project's environment, which the compose CLI fills from the process.
	if len(proj.Environment) == 0 {
		proj.Environment = types.NewMapping(os.Environ())
	}
	name := proj.Name
	if proj, err = proj.WithProfiles(profiles); err != nil {
		return nil, newError("apply profiles", fmt.Sprintf("project %q", name), err)
	}
	stampComposeLabels(proj)
	return &Stack{client: c, project: proj}, nil
}

// LoadOptions selects the compose files [Stacks.Load] reads.
type LoadOptions struct {
	Files       []string // compose files; empty means compose.yaml in WorkingDir
	ProjectName string   // empty infers it from the directory
	WorkingDir  string   // empty means the directory of the first file
	EnvFiles    []string // .env files used for interpolation
	Profiles    []string // profiles to activate
}

// Load reads compose files the way the docker compose CLI does, including
// includes, extends, .env interpolation and profiles.
func (g *Stacks) Load(ctx context.Context, opts LoadOptions) (*Stack, error) {
	c := g.c
	proj, err := c.compose.LoadProject(ctx, api.ProjectLoadOptions{
		ProjectName: opts.ProjectName,
		ConfigPaths: opts.Files,
		WorkingDir:  opts.WorkingDir,
		EnvFiles:    opts.EnvFiles,
		Profiles:    opts.Profiles,
	})
	if err != nil {
		return nil, newError("load", "compose files", err)
	}
	return &Stack{client: c, project: proj}, nil
}

// List lists Compose projects known to the daemon. Set All to include
// stopped ones.
func (g *Stacks) List(ctx context.Context, all bool) ([]StackSummary, error) {
	res, err := g.c.compose.List(ctx, api.ListOptions{All: all})
	return res, wrapOp("list stacks", err)
}

// Generate builds a project from running containers, the reverse of Up.
func (g *Stacks) Generate(ctx context.Context, projectName string, containers ...string) (*Stack, error) {
	proj, err := g.c.compose.Generate(ctx, api.GenerateOptions{ProjectName: projectName, Containers: containers})
	if err != nil {
		return nil, wrapOp("generate stack", err)
	}
	return &Stack{client: g.c, project: proj}, nil
}

// StackSummary is one row of [Stacks.List].
type StackSummary = api.Stack

// Name returns the Compose project name.
func (s *Stack) Name() string { return s.project.Name }

// ComposeProject returns the compose-go project this stack operates on.
func (s *Stack) ComposeProject() *types.Project { return s.project }

// Project converts the stack back into an editable [Project]. See
// [ProjectFromCompose] for what carries over.
func (s *Stack) Project() *Project { return ProjectFromCompose(s.project) }

// ServiceSpec returns one service as a [ContainerSpec], ready to run on the
// Engine with [Containers.Run] or to edit.
func (s *Stack) ServiceSpec(service string) (*ContainerSpec, error) {
	svc, ok := s.project.Services[service]
	if !ok {
		svc, ok = s.project.DisabledServices[service]
	}
	if !ok {
		return nil, newError("service spec", fmt.Sprintf("project %q", s.project.Name), fmt.Errorf("service %q: %w", service, composeerr.ErrNotFound))
	}
	return ContainerSpecFromService(svc), nil
}

// YAML renders the stack's project as a compose file.
func (s *Stack) YAML() ([]byte, error) { return s.project.MarshalYAML() }

// StackUpOptions configures [Stack.Up]. The zero value creates and starts every
// service in the background and returns once they are started.
type StackUpOptions struct {
	Services      []string      // limit to these services and their dependencies
	Build         bool          // build images before starting, even if they exist
	ForceRecreate bool          // recreate containers even if their config is unchanged
	RemoveOrphans bool          // remove containers for services no longer in the project
	Wait          bool          // return only when services are running or healthy
	WaitTimeout   time.Duration // give up waiting after this long; 0 waits forever
	Timeout       time.Duration // stop timeout when recreating; 0 uses each container's own
}

// Up creates and starts the project's containers, networks and volumes.
func (s *Stack) Up(ctx context.Context, opts StackUpOptions) error {
	proj, err := s.scoped(opts.Services)
	if err != nil {
		return err
	}
	create := api.CreateOptions{
		Services:             opts.Services,
		RemoveOrphans:        opts.RemoveOrphans,
		Recreate:             api.RecreateDiverged,
		RecreateDependencies: api.RecreateDiverged,
		Timeout:              durationPtr(opts.Timeout),
	}
	if opts.ForceRecreate {
		create.Recreate = api.RecreateForce
	}
	if opts.Build {
		create.Build = &api.BuildOptions{Services: opts.Services}
	}
	start := api.StartOptions{
		Project:     proj,
		Services:    opts.Services,
		Wait:        opts.Wait,
		WaitTimeout: opts.WaitTimeout,
	}
	if err := s.client.compose.Up(ctx, proj, api.UpOptions{Create: create, Start: start}); err != nil {
		return s.wrap("up", err)
	}
	return nil
}

// StackDownOptions configures [Stack.Down]. The zero value removes containers
// and networks and keeps volumes and images.
type StackDownOptions struct {
	RemoveVolumes bool          // also remove named and anonymous volumes
	RemoveImages  bool          // also remove images built for the project
	RemoveOrphans bool          // also remove containers for services no longer in the project
	Timeout       time.Duration // stop timeout; 0 uses each container's own
}

// Down stops and removes the project's containers and networks.
func (s *Stack) Down(ctx context.Context, opts StackDownOptions) error {
	o := api.DownOptions{
		Project:       s.project,
		Volumes:       opts.RemoveVolumes,
		RemoveOrphans: opts.RemoveOrphans,
		Timeout:       durationPtr(opts.Timeout),
	}
	if opts.RemoveImages {
		o.Images = api.ImagePruneLocal
	}
	if err := s.client.compose.Down(ctx, s.project.Name, o); err != nil {
		return s.wrap("down", err)
	}
	return nil
}

// Start starts existing containers of services, or of every service.
func (s *Stack) Start(ctx context.Context, services ...string) error {
	err := s.client.compose.Start(ctx, s.project.Name, api.StartOptions{Project: s.project, Services: services})
	return s.wrap("start", err)
}

// Stop stops containers of services, or of every service, without removing
// them.
func (s *Stack) Stop(ctx context.Context, services ...string) error {
	err := s.client.compose.Stop(ctx, s.project.Name, api.StopOptions{Project: s.project, Services: services})
	return s.wrap("stop", err)
}

// Restart restarts containers of services, or of every service.
func (s *Stack) Restart(ctx context.Context, services ...string) error {
	err := s.client.compose.Restart(ctx, s.project.Name, api.RestartOptions{Project: s.project, Services: services})
	return s.wrap("restart", err)
}

// Pull pulls the images of services, or of every service.
func (s *Stack) Pull(ctx context.Context, services ...string) error {
	proj, err := s.scoped(services)
	if err != nil {
		return err
	}
	return s.wrap("pull", s.client.compose.Pull(ctx, proj, api.PullOptions{}))
}

// Build builds the images of services that have a build section, or of
// every such service.
func (s *Stack) Build(ctx context.Context, services ...string) error {
	proj, err := s.scoped(services)
	if err != nil {
		return err
	}
	return s.wrap("build", s.client.compose.Build(ctx, proj, api.BuildOptions{Services: services}))
}

// Ps lists the project's containers. Stopped containers are included when
// all is true.
func (s *Stack) Ps(ctx context.Context, all bool) ([]StackContainer, error) {
	rows, err := s.client.compose.Ps(ctx, s.project.Name, api.PsOptions{Project: s.project, All: all})
	return rows, s.wrap("ps", err)
}

// Container returns an Engine handle for the first running container of
// service, bridging Compose to [Container] methods such as Exec and Logs.
func (s *Stack) Container(ctx context.Context, service string) (*Container, error) {
	rows, err := s.client.compose.Ps(ctx, s.project.Name, api.PsOptions{Project: s.project, Services: []string{service}})
	if err != nil {
		return nil, s.wrap("ps", err)
	}
	for _, r := range rows {
		if r.Service == service {
			return s.client.Container(r.ID), nil
		}
	}
	return nil, newError("find container", fmt.Sprintf("project %q", s.project.Name), fmt.Errorf("no running container for service %q: %w", service, cerrdefs.ErrNotFound))
}

// StackLogOptions configures [Stack.Logs].
type StackLogOptions struct {
	Services   []string // limit to these services; empty means all
	Follow     bool     // keep streaming until ctx ends
	Tail       string   // lines from the end of each container's log, or "all"
	Since      string   // RFC 3339 timestamp or relative duration such as "10m"
	Timestamps bool
}

// Logs writes every container's log lines to stdout and stderr, each line
// prefixed with the container name. Either writer may be nil to discard
// that stream.
func (s *Stack) Logs(ctx context.Context, stdout, stderr io.Writer, opts StackLogOptions) error {
	consumer := &lineConsumer{out: orDiscard(stdout), err: orDiscard(stderr)}
	err := s.client.compose.Logs(ctx, s.project.Name, consumer, api.LogOptions{
		Project: s.project, Services: opts.Services, Follow: opts.Follow,
		Tail: opts.Tail, Since: opts.Since, Timestamps: opts.Timestamps,
	})
	return s.wrap("logs", err)
}

// scoped narrows the project to services and their dependencies. Naming a
// service whose profile is inactive enables it, as the compose CLI does.
func (s *Stack) scoped(services []string) (*types.Project, error) {
	if len(services) == 0 {
		return s.project, nil
	}
	// compose-go reports an unknown name as an untyped error; type it here.
	var enable []string
	for _, name := range services {
		if _, ok := s.project.Services[name]; ok {
			continue
		}
		if _, ok := s.project.DisabledServices[name]; ok {
			enable = append(enable, name)
			continue
		}
		return nil, s.wrap("select services", fmt.Errorf("service %q: %w", name, composeerr.ErrNotFound))
	}
	base := s.project
	if len(enable) > 0 {
		var err error
		if base, err = base.WithServicesEnabled(enable...); err != nil {
			return nil, s.wrap("enable services", err)
		}
		// Re-enabled services lose the labels Compose uses to find them.
		stampComposeLabels(base)
	}
	proj, err := base.WithSelectedServices(services)
	if err != nil {
		return nil, s.wrap("select services", err)
	}
	return proj, nil
}

func (s *Stack) wrap(op string, err error) error {
	if err == nil {
		return nil
	}
	return newError(op, fmt.Sprintf("project %q", s.project.Name), err)
}

// lineConsumer implements the Compose SDK's LogConsumer.
type lineConsumer struct {
	mu  sync.Mutex
	out io.Writer
	err io.Writer
}

func (l *lineConsumer) Log(name, msg string)    { l.write(l.out, name, msg) }
func (l *lineConsumer) Err(name, msg string)    { l.write(l.err, name, msg) }
func (l *lineConsumer) Status(name, msg string) {}

func (l *lineConsumer) write(w io.Writer, name, msg string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintf(w, "%s | %s\n", name, strings.TrimRight(msg, "\n"))
}

// stampComposeLabels adds the labels the compose loader adds while reading a
// file. Compose finds a project's containers by them, so without them a
// Go-built project could start but not stop or come down.
func stampComposeLabels(proj *types.Project) {
	stampServices(proj, proj.Services)
	stampServices(proj, proj.DisabledServices)
}

func stampServices(proj *types.Project, services types.Services) {
	for name, svc := range services {
		if svc.CustomLabels == nil {
			svc.CustomLabels = types.Labels{}
		}
		svc.CustomLabels[api.ProjectLabel] = proj.Name
		svc.CustomLabels[api.ServiceLabel] = name
		svc.CustomLabels[api.OneoffLabel] = "False"
		svc.CustomLabels[api.WorkingDirLabel] = proj.WorkingDir
		services[name] = svc
	}
}

func durationPtr(d time.Duration) *time.Duration {
	if d <= 0 {
		return nil
	}
	return &d
}

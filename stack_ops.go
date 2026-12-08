package containerkit

import (
	"context"
	"fmt"
	"maps"
	"strings"

	"github.com/compose-spec/compose-go/v2/types"
	cerrdefs "github.com/containerd/errdefs"
	cliopts "github.com/docker/cli/opts"
	"github.com/docker/compose/v5/pkg/api"
)

// Compose SDK option and result types used by [Stack] methods, aliased so
// callers do not import the Compose SDK. Project fields are filled in by
// the Stack.
type (
	StackCreateOptions  = api.CreateOptions
	StackKillOptions    = api.KillOptions
	StackRemoveOptions  = api.RemoveOptions
	StackRunOptions     = api.RunOptions
	StackAttachOptions  = api.AttachOptions
	StackCopyOptions    = api.CopyOptions
	StackPortOptions    = api.PortOptions
	StackEventsOptions  = api.EventsOptions
	StackEvent          = api.Event
	StackWaitOptions    = api.WaitOptions
	StackScaleOptions   = api.ScaleOptions
	StackExportOptions  = api.ExportOptions
	StackWatchOptions   = api.WatchOptions
	StackVizOptions     = api.VizOptions
	StackPushOptions    = api.PushOptions
	StackPublishOptions = api.PublishOptions
	StackProcesses      = api.ContainerProcSummary
	StackImage          = api.ImageSummary
	StackVolume         = api.VolumesSummary
	StackLogConsumer    = api.LogConsumer
)

// Create creates containers, networks and volumes without starting them.
func (s *Stack) Create(ctx context.Context, opts StackCreateOptions) error {
	return s.wrap("create", s.client.compose.Create(ctx, s.project, opts))
}

// Kill sends a signal (SIGKILL when empty) to the project's containers.
func (s *Stack) Kill(ctx context.Context, opts StackKillOptions) error {
	opts.Project = s.project
	return s.wrap("kill", s.client.compose.Kill(ctx, s.project.Name, opts))
}

// Pause pauses containers of services, or of every service.
func (s *Stack) Pause(ctx context.Context, services ...string) error {
	return s.wrap("pause", s.client.compose.Pause(ctx, s.project.Name, api.PauseOptions{Project: s.project, Services: services}))
}

// Unpause resumes paused containers of services, or of every service.
func (s *Stack) Unpause(ctx context.Context, services ...string) error {
	return s.wrap("unpause", s.client.compose.UnPause(ctx, s.project.Name, api.PauseOptions{Project: s.project, Services: services}))
}

// Remove removes stopped service containers. Set Stop to stop them first.
func (s *Stack) Remove(ctx context.Context, opts StackRemoveOptions) error {
	opts.Project = s.project
	return s.wrap("rm", s.client.compose.Remove(ctx, s.project.Name, opts))
}

// Run runs a one-off container for opts.Service, like docker compose run,
// and returns its exit code.
func (s *Stack) Run(ctx context.Context, opts StackRunOptions) (int, error) {
	// The Compose SDK adds one-off labels to the service's label map in
	// place; run on a copy so later operations don't inherit them.
	proj, err := s.project.WithServicesTransform(func(_ string, svc types.ServiceConfig) (types.ServiceConfig, error) {
		svc.CustomLabels = maps.Clone(svc.CustomLabels)
		return svc, nil
	})
	if err != nil {
		return 0, s.wrap("run", err)
	}
	opts.Project = proj
	code, err := s.client.compose.RunOneOffContainer(ctx, proj, opts)
	return code, s.wrap("run", err)
}

// Exec runs a command in a running service container, like docker compose
// exec, and returns its exit code. For captured output use
// [Stack.Container] then [Container.Exec].
func (s *Stack) Exec(ctx context.Context, opts StackRunOptions) (int, error) {
	opts.Project = s.project
	code, err := s.client.compose.Exec(ctx, s.project.Name, opts)
	return code, s.wrap("exec", err)
}

// Attach connects the caller's stdio to a service container.
func (s *Stack) Attach(ctx context.Context, opts StackAttachOptions) error {
	opts.Project = s.project
	return s.wrap("attach", s.client.compose.Attach(ctx, s.project.Name, opts))
}

// Copy copies files between a service container and the local filesystem,
// like docker compose cp. Use "service:path" on the container side.
func (s *Stack) Copy(ctx context.Context, opts StackCopyOptions) error {
	return s.wrap("cp", s.client.compose.Copy(ctx, s.project.Name, opts))
}

// Top lists the processes of services, or of every service.
func (s *Stack) Top(ctx context.Context, services ...string) ([]StackProcesses, error) {
	rows, err := s.client.compose.Top(ctx, s.project.Name, services)
	return rows, s.wrap("top", err)
}

// Port returns the host address and port a service's container port is
// published on.
func (s *Stack) Port(ctx context.Context, service string, port uint16, opts StackPortOptions) (string, int, error) {
	pubs, err := s.client.compose.Ports(ctx, s.project.Name, service, port, opts)
	if err != nil && strings.HasPrefix(err.Error(), "no port ") {
		// The Compose SDK reports an unpublished port as a plain string.
		err = fmt.Errorf("%w: %w", err, cerrdefs.ErrNotFound)
	}
	if err != nil {
		return "", 0, s.wrap("port", err)
	}
	if len(pubs) == 0 {
		return "", 0, s.wrap("port", fmt.Errorf("service %q does not publish %d: %w", service, port, cerrdefs.ErrNotFound))
	}
	return pubs[0].URL, pubs[0].PublishedPort, nil
}

// Images lists the images the project's containers use, keyed by container.
func (s *Stack) Images(ctx context.Context, services ...string) (map[string]StackImage, error) {
	res, err := s.client.compose.Images(ctx, s.project.Name, api.ImagesOptions{Services: services})
	return res, s.wrap("images", err)
}

// Volumes lists the volumes the project's services use.
func (s *Stack) Volumes(ctx context.Context, services ...string) ([]StackVolume, error) {
	res, err := s.client.compose.Volumes(ctx, s.project.Name, api.VolumesOptions{Services: services})
	return res, s.wrap("volumes", err)
}

// Events streams container events for the project to opts.Consumer until
// ctx ends or the consumer returns an error.
func (s *Stack) Events(ctx context.Context, opts StackEventsOptions) error {
	return s.wrap("events", s.client.compose.Events(ctx, s.project.Name, opts))
}

// Wait blocks until the project's containers stop and returns the first
// exit code.
func (s *Stack) Wait(ctx context.Context, opts StackWaitOptions) (int64, error) {
	code, err := s.client.compose.Wait(ctx, s.project.Name, opts)
	return code, s.wrap("wait", err)
}

// Scale sets the number of containers per service, such as
// Replicas: map[string]int{"worker": 3}.
func (s *Stack) Scale(ctx context.Context, opts StackScaleOptions) error {
	return s.wrap("scale", s.client.compose.Scale(ctx, s.project, opts))
}

// Export writes a service container's filesystem to opts.Output as a tar
// archive.
func (s *Stack) Export(ctx context.Context, opts StackExportOptions) error {
	return s.wrap("export", s.client.compose.Export(ctx, s.project.Name, opts))
}

// StackCommitOptions configures [Stack.Commit].
type StackCommitOptions struct {
	Service   string   // the service whose container is committed
	Index     int      // which replica; 0 means the first
	Reference string   // name:tag for the new image
	Pause     bool     // pause the container while committing
	Comment   string   // commit message
	Author    string   // author, such as "Name <email>"
	Changes   []string // Dockerfile instructions to apply, such as "ENV MODE=prod"
}

// Commit creates an image from a service container.
func (s *Stack) Commit(ctx context.Context, opts StackCommitOptions) error {
	changes := cliopts.NewListOpts(nil)
	for _, c := range opts.Changes {
		if err := changes.Set(c); err != nil {
			return s.wrap("commit", err)
		}
	}
	return s.wrap("commit", s.client.compose.Commit(ctx, s.project.Name, api.CommitOptions{
		Service: opts.Service, Index: opts.Index, Reference: opts.Reference,
		Pause: opts.Pause, Comment: opts.Comment, Author: opts.Author, Changes: changes,
	}))
}

// Watch rebuilds and syncs services on file changes, as configured by each
// service's develop.watch section, until ctx ends.
func (s *Stack) Watch(ctx context.Context, opts StackWatchOptions) error {
	return s.wrap("watch", s.client.compose.Watch(ctx, s.project, opts))
}

// Viz renders the project's service graph in Graphviz DOT.
func (s *Stack) Viz(ctx context.Context, opts StackVizOptions) (string, error) {
	out, err := s.client.compose.Viz(ctx, s.project, opts)
	return out, s.wrap("viz", err)
}

// Push pushes the images of services that have an image name and a build
// section.
func (s *Stack) Push(ctx context.Context, opts StackPushOptions) error {
	return s.wrap("push", s.client.compose.Push(ctx, s.project, opts))
}

// Publish pushes the project itself as an OCI artifact to repository.
func (s *Stack) Publish(ctx context.Context, repository string, opts StackPublishOptions) error {
	return s.wrap("publish", s.client.compose.Publish(ctx, s.project, repository, opts))
}

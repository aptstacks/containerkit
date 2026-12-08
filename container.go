package containerkit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/containerd/platforms"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// Container is a handle to one Engine container. Get one from [Containers.Run],
// [Containers.Create], [Client.Container], or [Stack.Container].
type Container struct {
	id     string
	engine *client.Client

	// Warnings are the daemon's warnings from create, if this handle came
	// from [Containers.Create] or [Containers.Run].
	Warnings []string
}

// ContainerDetails is the daemon's full description of a container.
type ContainerDetails = container.InspectResponse

// ID returns the container ID, or the name the handle was opened with.
func (c *Container) ID() string { return c.id }

// Start starts the container.
func (c *Container) Start(ctx context.Context) error {
	_, err := c.engine.ContainerStart(ctx, c.id, ContainerStartOptions{})
	return wrapCtr("start", c.id, err)
}

// Stop stops the container, waiting for its stop timeout before killing it.
func (c *Container) Stop(ctx context.Context) error {
	_, err := c.engine.ContainerStop(ctx, c.id, ContainerStopOptions{})
	return wrapCtr("stop", c.id, err)
}

// StopWithin stops the container, killing it after timeout.
func (c *Container) StopWithin(ctx context.Context, timeout time.Duration) error {
	secs := int(timeout.Seconds())
	_, err := c.engine.ContainerStop(ctx, c.id, ContainerStopOptions{Timeout: &secs})
	return wrapCtr("stop", c.id, err)
}

// Restart restarts the container.
func (c *Container) Restart(ctx context.Context) error {
	_, err := c.engine.ContainerRestart(ctx, c.id, ContainerRestartOptions{})
	return wrapCtr("restart", c.id, err)
}

// Kill sends signal, such as "SIGKILL" or "SIGHUP". An empty signal sends
// SIGKILL.
func (c *Container) Kill(ctx context.Context, signal string) error {
	_, err := c.engine.ContainerKill(ctx, c.id, ContainerKillOptions{Signal: signal})
	return wrapCtr("kill", c.id, err)
}

// Pause freezes every process in the container.
func (c *Container) Pause(ctx context.Context) error {
	_, err := c.engine.ContainerPause(ctx, c.id, ContainerPauseOptions{})
	return wrapCtr("pause", c.id, err)
}

// Unpause resumes a paused container.
func (c *Container) Unpause(ctx context.Context) error {
	_, err := c.engine.ContainerUnpause(ctx, c.id, ContainerUnpauseOptions{})
	return wrapCtr("unpause", c.id, err)
}

// Remove removes the container and its anonymous volumes. force kills it
// first if it is running.
func (c *Container) Remove(ctx context.Context, force bool) error {
	_, err := c.engine.ContainerRemove(ctx, c.id, ContainerRemoveOptions{Force: force, RemoveVolumes: true})
	return wrapCtr("remove", c.id, err)
}

// Wait blocks until the container exits and returns its exit code.
func (c *Container) Wait(ctx context.Context) (int64, error) {
	res := c.engine.ContainerWait(ctx, c.id, ContainerWaitOptions{Condition: container.WaitConditionNotRunning})
	select {
	case r := <-res.Result:
		if r.Error != nil && r.Error.Message != "" {
			return r.StatusCode, newError("wait", "container "+c.id, errors.New(r.Error.Message))
		}
		return r.StatusCode, nil
	case err := <-res.Error:
		return -1, wrapCtr("wait", c.id, err)
	}
}

// Inspect returns the daemon's description of the container.
func (c *Container) Inspect(ctx context.Context) (ContainerDetails, error) {
	res, err := c.engine.ContainerInspect(ctx, c.id, ContainerInspectOptions{})
	return res.Container, wrapCtr("inspect", c.id, err)
}

// Spec reads the container's configuration back into a [ContainerSpec], so
// it can be re-run or added to a [Project] as a service.
func (c *Container) Spec(ctx context.Context) (*ContainerSpec, error) {
	d, err := c.Inspect(ctx)
	if err != nil {
		return nil, err
	}
	var net *network.NetworkingConfig
	if d.NetworkSettings != nil && len(d.NetworkSettings.Networks) > 0 {
		net = &network.NetworkingConfig{EndpointsConfig: map[string]*network.EndpointSettings{}}
		for name, ep := range d.NetworkSettings.Networks {
			// Drop the daemon-assigned MAC and addresses so a re-run gets fresh ones.
			var aliases []string
			if ep != nil {
				aliases = ep.Aliases
			}
			net.EndpointsConfig[name] = &network.EndpointSettings{Aliases: aliases}
		}
	}
	return ContainerSpecFromEngine(d.Name, d.Config, d.HostConfig, net), nil
}

// Logs copies the container's stdout to stdout and stderr to stderr. Either
// writer may be nil to discard that stream. ShowStdout and ShowStderr in
// opts are set for you.
func (c *Container) Logs(ctx context.Context, stdout, stderr io.Writer, opts ContainerLogsOptions) error {
	d, err := c.Inspect(ctx)
	if err != nil {
		return err
	}
	opts.ShowStdout, opts.ShowStderr = true, true
	res, err := c.engine.ContainerLogs(ctx, c.id, opts)
	if err != nil {
		return wrapCtr("logs", c.id, err)
	}
	defer res.Close()
	stdout, stderr = orDiscard(stdout), orDiscard(stderr)
	if d.Config != nil && d.Config.Tty {
		_, err = io.Copy(stdout, res)
	} else {
		_, err = stdcopy.StdCopy(stdout, stderr, res)
	}
	return err
}

// Attach connects to the container's stdio. The caller must close the
// returned connection. Without a TTY the output is multiplexed; split it
// with [Demux].
func (c *Container) Attach(ctx context.Context, opts ContainerAttachOptions) (ContainerAttachResult, error) {
	res, err := c.engine.ContainerAttach(ctx, c.id, opts)
	return res, wrapCtr("attach", c.id, err)
}

// Commit creates an image from the container's current filesystem.
func (c *Container) Commit(ctx context.Context, opts ContainerCommitOptions) (ContainerCommitResult, error) {
	res, err := c.engine.ContainerCommit(ctx, c.id, opts)
	return res, wrapCtr("commit", c.id, err)
}

// Diff lists filesystem changes since the container was created.
func (c *Container) Diff(ctx context.Context) (ContainerDiffResult, error) {
	res, err := c.engine.ContainerDiff(ctx, c.id, ContainerDiffOptions{})
	return res, wrapCtr("diff", c.id, err)
}

// Export streams the container filesystem as a tar archive. The caller must
// close it.
func (c *Container) Export(ctx context.Context) (io.ReadCloser, error) {
	res, err := c.engine.ContainerExport(ctx, c.id, ContainerExportOptions{})
	if err != nil {
		return nil, wrapCtr("export", c.id, err)
	}
	return res, nil
}

// Rename renames the container. The handle follows the new name if it was
// opened by name.
func (c *Container) Rename(ctx context.Context, newName string) error {
	_, err := c.engine.ContainerRename(ctx, c.id, ContainerRenameOptions{NewName: newName})
	return wrapCtr("rename", c.id, err)
}

// Resize resizes the container's TTY.
func (c *Container) Resize(ctx context.Context, height, width uint) error {
	_, err := c.engine.ContainerResize(ctx, c.id, ContainerResizeOptions{Height: height, Width: width})
	return wrapCtr("resize", c.id, err)
}

// Stats returns resource usage. Set Stream for a live JSON stream; the
// caller must close the body.
func (c *Container) Stats(ctx context.Context, opts ContainerStatsOptions) (ContainerStatsResult, error) {
	res, err := c.engine.ContainerStats(ctx, c.id, opts)
	return res, wrapCtr("stats", c.id, err)
}

// Top lists the container's processes. psArgs are passed to ps, such as
// "aux".
func (c *Container) Top(ctx context.Context, psArgs ...string) (ContainerTopResult, error) {
	res, err := c.engine.ContainerTop(ctx, c.id, ContainerTopOptions{Arguments: psArgs})
	return res, wrapCtr("top", c.id, err)
}

// Update changes resource limits and the restart policy of a container.
func (c *Container) Update(ctx context.Context, opts ContainerUpdateOptions) (ContainerUpdateResult, error) {
	res, err := c.engine.ContainerUpdate(ctx, c.id, opts)
	return res, wrapCtr("update", c.id, err)
}

// StatPath describes a path inside the container.
func (c *Container) StatPath(ctx context.Context, path string) (ContainerStatPathResult, error) {
	res, err := c.engine.ContainerStatPath(ctx, c.id, ContainerStatPathOptions{Path: path})
	return res, wrapCtr("stat path", c.id, err)
}

// CopyFrom streams path out of the container as a tar archive. The caller
// must close the content.
func (c *Container) CopyFrom(ctx context.Context, path string) (CopyFromContainerResult, error) {
	res, err := c.engine.CopyFromContainer(ctx, c.id, CopyFromContainerOptions{SourcePath: path})
	return res, wrapCtr("copy from", c.id, err)
}

// CopyTo extracts a tar archive into dir inside the container.
func (c *Container) CopyTo(ctx context.Context, dir string, archive io.Reader) error {
	_, err := c.engine.CopyToContainer(ctx, c.id, CopyToContainerOptions{DestinationPath: dir, Content: archive})
	return wrapCtr("copy to", c.id, err)
}

// CreateCheckpoint checkpoints a running container (experimental daemons
// with CRIU).
func (c *Container) CreateCheckpoint(ctx context.Context, opts CheckpointCreateOptions) error {
	_, err := c.engine.CheckpointCreate(ctx, c.id, opts)
	return wrapCtr("checkpoint", c.id, err)
}

// ListCheckpoints lists the container's checkpoints.
func (c *Container) ListCheckpoints(ctx context.Context, opts CheckpointListOptions) (CheckpointListResult, error) {
	res, err := c.engine.CheckpointList(ctx, c.id, opts)
	return res, wrapCtr("list checkpoints", c.id, err)
}

// RemoveCheckpoint removes one checkpoint.
func (c *Container) RemoveCheckpoint(ctx context.Context, opts CheckpointRemoveOptions) error {
	_, err := c.engine.CheckpointRemove(ctx, c.id, opts)
	return wrapCtr("remove checkpoint", c.id, err)
}

// ExecResult is the outcome of [Container.Exec].
type ExecResult struct {
	ExitCode int
	Stdout   string
	Stderr   string
}

// Exec runs cmd inside the running container, waits for it, and returns
// its output and exit code. A non-zero exit code is not an error.
func (c *Container) Exec(ctx context.Context, cmd ...string) (ExecResult, error) {
	created, err := c.engine.ExecCreate(ctx, c.id, ExecCreateOptions{
		Cmd: cmd, AttachStdout: true, AttachStderr: true,
	})
	if err != nil {
		return ExecResult{}, wrapCtr("exec", c.id, err)
	}
	att, err := c.engine.ExecAttach(ctx, created.ID, ExecAttachOptions{})
	if err != nil {
		return ExecResult{}, wrapCtr("exec", c.id, err)
	}
	defer att.Close()
	var out, errOut bytes.Buffer
	if _, err := stdcopy.StdCopy(&out, &errOut, att.Reader); err != nil {
		return ExecResult{}, wrapCtr("exec", c.id, err)
	}
	info, err := c.engine.ExecInspect(ctx, created.ID, ExecInspectOptions{})
	if err != nil {
		return ExecResult{}, wrapCtr("exec", c.id, err)
	}
	return ExecResult{ExitCode: info.ExitCode, Stdout: out.String(), Stderr: errOut.String()}, nil
}

// CreateExec prepares a process inside the container without starting it,
// for interactive or long-running execs. [Container.Exec] covers the
// run-and-collect case.
func (c *Container) CreateExec(ctx context.Context, opts ExecCreateOptions) (*Exec, error) {
	res, err := c.engine.ExecCreate(ctx, c.id, opts)
	if err != nil {
		return nil, wrapCtr("exec", c.id, err)
	}
	return &Exec{id: res.ID, engine: c.engine}, nil
}

// Exec is a handle to a process created with [Container.CreateExec].
type Exec struct {
	id     string
	engine *client.Client
}

// ID returns the exec ID.
func (e *Exec) ID() string { return e.id }

// Start starts the process detached from the caller.
func (e *Exec) Start(ctx context.Context, opts ExecStartOptions) error {
	_, err := e.engine.ExecStart(ctx, e.id, opts)
	return wrapOp("exec start", err)
}

// Attach starts the process and connects to its stdio. The caller must
// close the returned connection.
func (e *Exec) Attach(ctx context.Context, opts ExecAttachOptions) (ExecAttachResult, error) {
	res, err := e.engine.ExecAttach(ctx, e.id, opts)
	return res, wrapOp("exec attach", err)
}

// Resize resizes the process's TTY.
func (e *Exec) Resize(ctx context.Context, height, width uint) error {
	_, err := e.engine.ExecResize(ctx, e.id, ExecResizeOptions{Height: height, Width: width})
	return wrapOp("exec resize", err)
}

// Inspect reports whether the process is running and its exit code.
func (e *Exec) Inspect(ctx context.Context) (ExecInspectResult, error) {
	res, err := e.engine.ExecInspect(ctx, e.id, ExecInspectOptions{})
	return res, wrapOp("exec inspect", err)
}

// Demux splits a multiplexed stdout/stderr stream from a non-TTY container
// into two writers.
func Demux(stdout, stderr io.Writer, multiplexed io.Reader) error {
	_, err := stdcopy.StdCopy(orDiscard(stdout), orDiscard(stderr), multiplexed)
	return err
}

func wrapCtr(op, id string, err error) error {
	if err == nil {
		return nil
	}
	return newError(op, "container "+id, err)
}

func orDiscard(w io.Writer) io.Writer {
	if w == nil {
		return io.Discard
	}
	return w
}

func parsePlatform(s string) (ocispec.Platform, error) {
	p, err := platforms.Parse(s)
	if err != nil {
		return ocispec.Platform{}, newError("parse platform", s, err)
	}
	return p, nil
}

func newJSONDecoder(r io.Reader) *json.Decoder { return json.NewDecoder(r) }

package containerkit

import (
	"context"
	"errors"
	"io"
	"os"
)

// Shell runs cmd (default /bin/sh) inside the running container with a TTY
// bound to in and out, like docker exec -it, and returns its exit code. When
// in is a terminal it is put in raw mode and window changes resize the
// remote TTY; a pipe works too, without raw mode or resizing. As with
// docker exec -it, EOF on in ends the session.
func (c *Container) Shell(ctx context.Context, in *os.File, out io.Writer, cmd ...string) (int, error) {
	if len(cmd) == 0 {
		cmd = []string{"/bin/sh"}
	}
	return c.ShellWith(ctx, in, out, ExecCreateOptions{Cmd: cmd})
}

// ShellWith is [Container.Shell] with full exec options, such as User,
// WorkingDir or Env. TTY and stdio attachment are always on.
func (c *Container) ShellWith(ctx context.Context, in *os.File, out io.Writer, opts ExecCreateOptions) (int, error) {
	sess, ex, err := c.OpenTerminal(ctx, in, out, opts)
	if err != nil {
		return -1, err
	}
	defer sess.Close()
	if err := runTerminal(ctx, sess, ex.Resize); err != nil {
		return -1, wrapCtr("shell", c.id, err)
	}
	info, err := ex.Inspect(ctx)
	if err != nil {
		return -1, err
	}
	return info.ExitCode, nil
}

// OpenTerminal creates a TTY exec and returns the unstarted session and the
// exec handle, for callers that drive [TerminalSession.Start] themselves.
func (c *Container) OpenTerminal(ctx context.Context, in *os.File, out io.Writer, opts ExecCreateOptions) (*TerminalSession, *Exec, error) {
	opts.TTY, opts.AttachStdin, opts.AttachStdout, opts.AttachStderr = true, true, true, true
	if opts.ConsoleSize == (ConsoleSize{}) {
		opts.ConsoleSize = initialConsoleSize(in)
	}
	ex, err := c.CreateExec(ctx, opts)
	if err != nil {
		return nil, nil, err
	}
	att, err := ex.Attach(ctx, ExecAttachOptions{TTY: true, ConsoleSize: opts.ConsoleSize})
	if err != nil {
		return nil, nil, err
	}
	sess, err := NewTerminalSession(in, out, att.Conn, att.Reader)
	if err != nil {
		att.Close()
		return nil, nil, wrapCtr("open terminal", c.id, err)
	}
	return sess, ex, nil
}

// AttachTerminal connects in and out to the container's main process, like
// docker attach, until it exits or ctx ends. The container should have been
// created with [ContainerSpec.TTY] and [ContainerSpec.StdinOpen].
func (c *Container) AttachTerminal(ctx context.Context, in *os.File, out io.Writer) error {
	att, err := c.Attach(ctx, ContainerAttachOptions{Stream: true, Stdin: true, Stdout: true, Stderr: true})
	if err != nil {
		return err
	}
	sess, err := NewTerminalSession(in, out, att.Conn, att.Reader)
	if err != nil {
		att.Close()
		return wrapCtr("attach terminal", c.id, err)
	}
	defer sess.Close()
	return wrapCtr("attach terminal", c.id, runTerminal(ctx, sess, c.Resize))
}

// Shell runs cmd (default /bin/sh) with a TTY in the first running
// container of service, like docker compose exec, and returns its exit code.
func (s *Stack) Shell(ctx context.Context, service string, in *os.File, out io.Writer, cmd ...string) (int, error) {
	ctr, err := s.Container(ctx, service)
	if err != nil {
		return -1, err
	}
	return ctr.Shell(ctx, in, out, cmd...)
}

// runTerminal starts sess, resizing through resize when in is a terminal.
// A normal end, a canceled ctx and Close are not errors.
func runTerminal(ctx context.Context, sess *TerminalSession, resize func(context.Context, uint, uint) error) error {
	var onResize func(TerminalSize) error
	if _, err := sess.Size(); err == nil {
		onResize = func(sz TerminalSize) error { return resize(ctx, sz.Height, sz.Width) }
	}
	err := sess.Start(ctx, onResize)
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, ErrTerminalClosed) {
		return nil
	}
	return err
}

func initialConsoleSize(in *os.File) ConsoleSize {
	s := &TerminalSession{in: in}
	if sz, err := s.Size(); err == nil && sz.Width > 0 && sz.Height > 0 {
		return ConsoleSize{Height: sz.Height, Width: sz.Width}
	}
	return ConsoleSize{Height: 24, Width: 80}
}

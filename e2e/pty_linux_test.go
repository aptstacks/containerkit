//go:build e2e && linux

package e2e

import (
	"bytes"
	"context"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	ck "github.com/aptstacks/containerkit"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// openPTY opens a pseudo-terminal pair: writes to master arrive on slave
// as keyboard input, as they would from a real terminal emulator.
func openPTY(t *testing.T, rows, cols uint16) (master, slave *os.File) {
	t.Helper()
	m, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pty: %v", err)
	}
	if err := unix.IoctlSetPointerInt(int(m.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(int(m.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	s, err := os.OpenFile("/dev/pts/"+strconv.Itoa(n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	setSize(t, s, rows, cols)
	t.Cleanup(func() { s.Close(); m.Close() })
	return m, s
}

func setSize(t *testing.T, f *os.File, rows, cols uint16) {
	t.Helper()
	if err := unix.IoctlSetWinsize(int(f.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: rows, Col: cols}); err != nil {
		t.Fatal(err)
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// TestShellOnARealTerminal drives Shell through a pty, so raw mode, the
// initial size and live resizing all run as they do for a person.
func TestShellOnARealTerminal(t *testing.T) {
	cli, ctx := connect(t), t.Context()
	proj := ck.NewProject(unique("ckpty")).Service(ck.NewContainer("box").Image(alpine).Command("sleep", "300"))
	stack, err := cli.Stacks().Bind(proj)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stack.Down(context.Background(), ck.StackDownOptions{}) })
	if err := stack.Up(ctx, ck.StackUpOptions{Wait: true}); err != nil {
		t.Fatal(err)
	}

	master, slave := openPTY(t, 30, 100)
	before, err := term.GetState(int(slave.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	var out syncBuffer
	type result struct {
		code int
		err  error
	}
	done := make(chan result, 1)
	sctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	go func() {
		code, err := stack.Shell(sctx, "box", slave, &out)
		done <- result{code, err}
	}()

	waitFor(t, 15*time.Second, "shell prompt", func() (bool, error) { return strings.Contains(out.String(), "#"), nil })
	master.WriteString("stty size\r")
	waitFor(t, 10*time.Second, "initial size", func() (bool, error) { return strings.Contains(out.String(), "30 100"), nil })

	// Resize the local terminal and signal it, as a terminal emulator does.
	setSize(t, slave, 50, 120)
	syscall.Kill(os.Getpid(), syscall.SIGWINCH)
	waitFor(t, 10*time.Second, "resized remote tty", func() (bool, error) {
		master.WriteString("stty size\r")
		time.Sleep(300 * time.Millisecond)
		return strings.Contains(out.String(), "50 120"), nil
	})
	master.WriteString("exit 4\r")

	select {
	case r := <-done:
		if r.err != nil || r.code != 4 {
			t.Fatalf("shell: code %d err %v\n%s", r.code, r.err, out.String())
		}
	case <-sctx.Done():
		t.Fatalf("shell did not exit:\n%s", out.String())
	}
	after, err := term.GetState(int(slave.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	if *after != *before {
		t.Fatal("terminal was left in raw mode")
	}
}

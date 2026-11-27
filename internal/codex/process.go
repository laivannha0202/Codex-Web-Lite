package codex

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"time"
)

// Process is a running app-server child owned by this client. Exactly one
// process backs one active session set; nothing else is started.
type Process struct {
	Cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr *tailBuffer

	stopOnce sync.Once
	stopErr  error
}

// Start spawns app-server with the given executable, argument vector, working
// directory and environment. Output is captured for diagnostics, redacted
// before it is ever displayed. The child is killed if ctx is cancelled before
// it exits, so no orphan outlives the wrapper.
func Start(ctx context.Context, exe, cwd string, args, env []string) (*Process, error) {
	cmd := exec.Command(exe, args...)
	cmd.Dir = cwd
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("codex: stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("codex: stdout pipe: %w", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("codex: stderr pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("codex: start app-server: %w", err)
	}
	p := &Process{Cmd: cmd, stdin: stdin, stdout: stdout, stderr: newTailBuffer(16 << 10)}
	go func() { _, _ = io.Copy(p.stderr, stderrPipe) }()
	if ctx != nil && ctx.Done() != nil {
		go func() {
			<-ctx.Done()
			_ = p.Cmd.Process.Kill()
		}()
	}
	return p, nil
}

// Reader is the framed protocol stream (stdout).
func (p *Process) Reader() io.Reader { return p.stdout }

// Writer is the framed protocol sink (stdin).
func (p *Process) Writer() io.Writer { return p.stdin }

// StderrTail returns the last diagnostic lines captured from the child. It is
// safe to call while the child is still writing.
func (p *Process) StderrTail() string { return p.stderr.String() }

// Stop closes stdin (the signal app-server expects for a clean exit), waits for
// the process with a bounded grace period, then kills it. Only this client's own
// process is ever signalled. Stop is idempotent.
func (p *Process) Stop(grace time.Duration) error {
	p.stopOnce.Do(func() { p.stopErr = p.stop(grace) })
	return p.stopErr
}

func (p *Process) stop(grace time.Duration) error {
	_ = p.stdin.Close()
	done := make(chan error, 1)
	go func() { done <- p.Cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil && !isExitOK(err) {
			return fmt.Errorf("codex: app-server exited: %w", err)
		}
		return nil
	case <-time.After(grace):
	}
	if err := p.Cmd.Process.Kill(); err != nil {
		return fmt.Errorf("codex: kill app-server: %w", err)
	}
	err := <-done
	if err != nil && !isExitOK(err) {
		return fmt.Errorf("codex: app-server exited after kill: %w", err)
	}
	return nil
}

func isExitOK(err error) bool {
	var xe *exec.ExitError
	return errors.As(err, &xe) && xe.Success()
}

// tailBuffer keeps the last n bytes written to it. Writes come from one io.Copy
// goroutine while StderrTail may be read from another, so it locks.
type tailBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func newTailBuffer(max int) *tailBuffer { return &tailBuffer{max: max} }

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.max {
		t.buf = append(t.buf[:0], t.buf[len(t.buf)-t.max:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

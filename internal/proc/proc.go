// Package proc owns child processes: one process tree per command, bounded
// capture, and whole-tree retirement on cancel or timeout.
//
// It holds no protocol and no credential. It was extracted from the retired
// Codex client so the process lifetime code outlives it: the MCP path needs
// tree kill (Windows job objects, POSIX process groups) and nothing else.
package proc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"sync"
	"time"
)

// Process is one running child and the tree it owns.
type Process struct {
	Cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr *tailBuffer

	tree     *treeGuard
	reaped   chan struct{} // closed once Cmd.Wait has returned
	killOnce sync.Once
	killErr  error

	stopOnce sync.Once
	stopErr  error
}

// Start spawns exe with argv, working directory and environment. The child
// leads its own process group (POSIX) or join the caller's kill-on-close job
// object (Windows), so retiring the tree reaches every descendant. A non-nil
// ctx that is cancelled before the child exits kills the tree, so no orphan
// outlives the request.
func Start(ctx context.Context, exe, cwd string, args, env []string) (*Process, error) {
	cmd := exec.Command(exe, args...)
	cmd.Dir = cwd
	cmd.Env = env
	setProcessGroup(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("proc: stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("proc: stdout pipe: %w", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return nil, fmt.Errorf("proc: stderr pipe: %w", err)
	}
	tree, err := startGuarded(cmd)
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderrPipe.Close()
		return nil, fmt.Errorf("proc: start %s: %w", exe, err)
	}
	p := &Process{Cmd: cmd, stdin: stdin, stdout: stdout, stderr: newTailBuffer(16 << 10), reaped: make(chan struct{}), tree: tree}
	go func() { _, _ = io.Copy(p.stderr, stderrPipe) }()
	go func() {
		_ = cmd.Wait()
		p.tree.close()
		close(p.reaped)
	}()
	if ctx != nil && ctx.Done() != nil {
		go func() {
			select {
			case <-ctx.Done():
				_ = p.Kill()
			case <-p.reaped:
			}
		}()
	}
	return p, nil
}

// RunInteractive keeps the customer's configured standard streams and owns
// the tree until the native session finishes or loses its runtime lease.
func RunInteractive(ctx context.Context, cmd *exec.Cmd) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tree, err := startGuarded(cmd)
	if err != nil {
		return err
	}
	done := make(chan struct{})
	defer close(done)
	defer tree.close()
	go func() {
		select {
		case <-ctx.Done():
			_ = tree.kill()
		case <-done:
		}
	}()
	return cmd.Wait()
}

// Done is closed once the child has been reaped.
func (p *Process) Done() <-chan struct{} { return p.reaped }

// Reader is the child's stdout, the protocol stream for stdio clients.
func (p *Process) Reader() io.Reader { return p.stdout }

// Writer is the child's stdin.
func (p *Process) Writer() io.Writer { return p.stdin }

// StderrTail returns the last 16 KiB the child wrote to stderr. Safe to call
// while it is still writing.
func (p *Process) StderrTail() string { return p.stderr.String() }

// errProcessDone is what os.Process.Kill returns when the child has exited.
var errProcessDone = errors.New("os: process already finished")

// Kill retires the child and every descendant it owns. Idempotent, never waits.
func (p *Process) Kill() error {
	p.killOnce.Do(func() {
		if p.tree != nil {
			p.killErr = p.tree.kill()
		}
		if err := p.Cmd.Process.Kill(); err != nil && !errors.Is(err, errProcessDone) && p.killErr == nil {
			p.killErr = fmt.Errorf("proc: kill %s: %w", p.Cmd.Path, err)
		}
	})
	return p.killErr
}

// Stop closes stdin (the clean-exit signal for a stdio server), waits up to
// grace, then retires the tree. Idempotent and always bounded by grace.
func (p *Process) Stop(grace time.Duration) error {
	p.stopOnce.Do(func() { p.stopErr = p.stop(grace) })
	return p.stopErr
}

func (p *Process) stop(grace time.Duration) error {
	if grace <= 0 {
		grace = time.Second
	}
	_ = p.stdin.Close()
	select {
	case <-p.reaped:
		return nil
	case <-time.After(grace):
	}
	killErr := p.Kill()
	// The OS reports the exit as soon as the tree is terminated, so a wedged
	// child cannot extend shutdown past this second bound.
	select {
	case <-p.reaped:
		return nil
	case <-time.After(grace / 2):
	}
	if killErr != nil {
		return fmt.Errorf("proc: did not exit after kill: %w", killErr)
	}
	return fmt.Errorf("proc: did not exit within %s after kill", grace/2)
}

// tailBuffer keeps the last max bytes written to it.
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

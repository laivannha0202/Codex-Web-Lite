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

	tree     *treeGuard
	reaped   chan struct{} // closed once Cmd.Wait has returned
	killOnce sync.Once
	killErr  error

	stopOnce sync.Once
	stopErr  error
}

// Start spawns app-server with the given executable, argument vector, working
// directory and environment. Output is captured for diagnostics, redacted
// before it is ever displayed. The child owns its own process group (or Windows
// job object) so the whole native tree can be retired together, and it is
// killed if ctx is cancelled before it exits, so no orphan outlives the wrapper.
func Start(ctx context.Context, exe, cwd string, args, env []string) (*Process, error) {
	cmd := exec.Command(exe, args...)
	cmd.Dir = cwd
	cmd.Env = env
	setProcessGroup(cmd)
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
	p := &Process{Cmd: cmd, stdin: stdin, stdout: stdout, stderr: newTailBuffer(16 << 10), reaped: make(chan struct{})}
	// The job/group must be attached before the child forks any work; app-server
	// starts listening only after the handshake, which is later.
	p.tree, _ = attachTree(cmd.Process)
	go func() { _, _ = io.Copy(p.stderr, stderrPipe) }()
	go func() {
		_ = cmd.Wait()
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

// Done is closed once the child has been reaped.
func (p *Process) Done() <-chan struct{} { return p.reaped }

// Reader is the framed protocol stream (stdout).
func (p *Process) Reader() io.Reader { return p.stdout }

// Writer is the framed protocol sink (stdin).
func (p *Process) Writer() io.Writer { return p.stdin }

// StderrTail returns the last diagnostic lines captured from the child. It is
// safe to call while the child is still writing.
func (p *Process) StderrTail() string { return p.stderr.String() }

// errProcessDone is what os.Process.Kill returns when the child has exited.
var errProcessDone = errors.New("os: process already finished")

// Kill retires the child and every descendant it owns. It is idempotent and
// never waits: the job object terminates the tree, so no grandchild survives a
// killed parent.
func (p *Process) Kill() error {
	p.killOnce.Do(func() {
		if p.tree != nil {
			p.killErr = p.tree.kill()
		}
		if err := p.Cmd.Process.Kill(); err != nil && !errors.Is(err, errProcessDone) && p.killErr == nil {
			p.killErr = fmt.Errorf("codex: kill app-server: %w", err)
		}
	})
	return p.killErr
}

// Stop closes stdin (the signal app-server expects for a clean exit), waits for
// the process with a bounded grace period, then retires the whole tree. Only
// this client's own process is ever signalled. Stop is idempotent and always
// bounded by grace.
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
	// A second, shorter wait: the OS reports the exit as soon as the tree is
	// terminated, and a wedged child must not extend shutdown past this bound.
	select {
	case <-p.reaped:
		return nil
	case <-time.After(grace / 2):
	}
	if killErr != nil {
		return fmt.Errorf("codex: app-server did not exit after kill: %w", killErr)
	}
	return fmt.Errorf("codex: app-server did not exit within %s after kill", grace/2)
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

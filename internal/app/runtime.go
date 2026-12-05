package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/integration"
	"github.com/laivannha0202/codex-web-lite/internal/localapi"
	"github.com/laivannha0202/codex-web-lite/internal/loopnet"
)

// StartDetached starts a local runtime with no inherited console streams.
func StartDetached(cmd *exec.Cmd) error {
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// ProviderUp reports whether a provider answers its health route at addr. It is
// exported for the CLI's status command, which must not start one to ask.
func ProviderUp(addr string) bool { return providerUp(context.Background(), addr) }

// Spawn starts one detached `cwl up` and returns once it answers. It is the
// `cwl up --detach` path: the runtime must outlive the shell that started it.
func (m *Manager) Spawn(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return m.spawnProvider(ctx, m.ProviderAddr())
}

// Shutdown stops whatever this process supervises and then asks a runtime in
// another process to stop. A runtime nobody owns is reported, never killed by
// guesswork, so no unrelated process is ever signalled.
func (m *Manager) Shutdown(ctx context.Context) error {
	_ = m.StopProvider()
	if err := m.Stop(); err != nil {
		return err
	}
	if !providerUp(ctx, m.ProviderAddr()) {
		return nil
	}
	tok, err := m.ControlToken()
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+m.ProviderAddr()+"/control/shutdown", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	hc := &http.Client{Timeout: 5 * time.Second}
	res, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("app: ask the running provider to stop: %w", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("app: the running provider refused to stop (HTTP %d)", res.StatusCode)
	}
	return waitDown(ctx, m.ProviderAddr(), 10*time.Second)
}

// waitDown waits until the health route stops answering.
func waitDown(ctx context.Context, addr string, d time.Duration) error {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if !providerUp(ctx, addr) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	return fmt.Errorf("app: the provider on %s did not stop within %s", addr, d)
}

// servable reports whether the configured backend passed its own capability
// check on this machine.
func (m *Manager) servable() error {
	if err := m.requireBackend(); err != nil {
		return err
	}
	return nil
}

// Run supervises one provider for as long as ctx lives: a backend that cannot
// be verified refuses to start, an unexpected exit is restarted with backoff,
// and a release that keeps crashing after two restarts is rolled back once and
// then reported instead of looping. It returns the last error.
func (m *Manager) Run(ctx context.Context) error {
	if err := m.servable(); err != nil {
		return err
	}
	backoff := time.Second
	restarts := 0
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		m.mu.Lock()
		running := m.provider != nil
		m.mu.Unlock()
		if !running {
			if err := m.StartProvider(ctx); err != nil {
				m.logf("run: provider start failed: %s", localapi.Redact(err.Error()))
				restarts++
			} else {
				restarts, backoff = 0, time.Second
			}
		}
		if restarts > 2 {
			ver, err := m.Rollback()
			if err != nil {
				return fmt.Errorf("run: the provider keeps failing and no rollback was possible: %w", err)
			}
			m.logf("run: rolled back to release %s after repeated provider failures", ver)
			return fmt.Errorf("run: the provider failed %d times; rolled back to %s", restarts, ver)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

// EnsureRuntime makes the manager available before a Codex session starts: the
// configured backend must pass its capability check, and a live runtime is
// reused instead of a second one being started on the same port. When this
// process cannot own the port, one detached `cwl up` starts it, so the everyday
// `codex` launcher needs no separate start step.
func (m *Manager) EnsureRuntime(ctx context.Context) error {
	addr := m.ProviderAddr()
	if err := m.requireBackend(); err != nil {
		return err
	}
	if providerUp(ctx, addr) {
		return nil
	}
	if err := m.StartProvider(ctx); err == nil {
		return waitUp(ctx, addr, 10*time.Second)
	} else if !addrBusy(addr) {
		return err
	}
	if err := waitUp(ctx, addr, 10*time.Second); err == nil {
		return nil
	}
	return m.Spawn(ctx)
}

// spawnProvider starts one detached `cwl up` — the supervised runtime, not a
// bare provider — and waits for its health. One supervisor owns the port, so a
// crash is restarted by the process that promised to.
func (m *Manager) spawnProvider(ctx context.Context, addr string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cmd := exec.Command(m.RuntimeExe(), "up")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("cwl: start the provider: %w", err)
	}
	_ = cmd.Process.Release()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := waitUp(ctx, addr, 15*time.Second); err != nil {
		return fmt.Errorf("cwl: the runtime did not answer on %s; run: cwl up (%w)", addr, err)
	}
	return nil
}

// launchExe is the stable installed cwl.exe, or the running binary when this is
// an uninstalled development build. Logon and the version store disagree on
// purpose: logon must survive a broken release (a Manager is not available
// there), while a supervisor starts the verified current one.
func launchExe() string {
	if p := integration.InstalledExe(); p != "" {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	if p, err := os.Executable(); err == nil {
		return p
	}
	return "cwl"
}

// RuntimeExe is the release the version store made current. A supervisor starts
// that file, not whatever happens to be installed in the program files tree, so
// a rollback takes effect on the next start instead of after a manual copy.
func (m *Manager) RuntimeExe() string {
	if p := m.RunningExe(); p != "" {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	if p, err := os.Executable(); err == nil {
		return p
	}
	return "cwl"
}

// providerUp asks the provider's own unauthenticated health route.
func providerUp(ctx context.Context, addr string) bool {
	hc := &http.Client{Timeout: 700 * time.Millisecond}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/healthz", nil)
	if err != nil {
		return false
	}
	res, err := hc.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	return res.StatusCode == http.StatusOK
}

func waitUp(ctx context.Context, addr string, d time.Duration) error {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if providerUp(ctx, addr) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	return errors.New("the provider is not answering yet")
}

// addrBusy reports whether something already holds the port.
func addrBusy(addr string) bool {
	ln, err := loopnet.Listen(addr)
	if err != nil {
		return true
	}
	_ = ln.Close()
	return false
}

// providerStatusLine is a one-line truth for the CLI: what answers where.
func providerStatusLine(addr string) string {
	if providerUp(context.Background(), addr) {
		return addr + " (running)"
	}
	return addr + " (stopped)"
}

// lowerErr keeps the Windows message readable on one line.
func lowerErr(err error) string {
	if err == nil {
		return ""
	}
	return strings.Join(strings.Fields(err.Error()), " ")
}

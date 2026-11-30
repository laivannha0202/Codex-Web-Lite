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
	"github.com/laivannha0202/codex-web-lite/internal/loopnet"
)

// EnsureProvider makes the loopback provider available before a Codex session
// starts: a healthy listener is reused, otherwise one is started in this
// process, falling back to a detached `cwl provider` when the port is already
// owned by another process.
func (m *Manager) EnsureProvider(ctx context.Context) error {
	addr := m.SettingsQuiet().Provider.ProviderAddr()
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
	return m.spawnProvider(addr)
}

// spawnProvider starts a detached `cwl provider` and waits for its health.
func (m *Manager) spawnProvider(addr string) error {
	cmd := exec.Command(runtimeExe(), "provider")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("cwl: start the provider: %w", err)
	}
	_ = cmd.Process.Release()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := waitUp(ctx, addr, 15*time.Second); err != nil {
		return fmt.Errorf("cwl: the provider did not answer on %s; run: cwl provider (%w)", addr, err)
	}
	return nil
}

// runtimeExe is the stable installed cwl.exe, or the running binary when this
// is an uninstalled development build.
func runtimeExe() string {
	if p := integration.InstalledExe(); p != "" {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	p, err := os.Executable()
	if err != nil {
		return "cwl"
	}
	return p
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

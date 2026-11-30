package app

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

// TestProviderLifecycle: the listener starts on loopback, reports itself
// running, restarts when the saved address changes, and stops cleanly.
func TestProviderLifecycle(t *testing.T) {
	t.Setenv(config.EnvDir, t.TempDir())
	m, err := New(Options{Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	p := config.DefaultSettings().Provider
	// A free loopback port of its own: a dashboard running on 8799 must not
	// make this test fail for a reason that has nothing to do with the change.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p.Addr = ln.Addr().String()
	_ = ln.Close()
	if err := m.SaveProvider(p); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := m.StartProvider(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := m.StartProvider(ctx); err == nil {
		t.Fatal("a second start was accepted")
	}
	if st := m.Provider(ctx); !st.Running || st.BaseURL != "http://"+p.Addr+"/v1" {
		t.Fatalf("state = %+v", st)
	}

	// The token is created on first use, is stable, and rotates on demand.
	tok, err := m.ProviderToken()
	if err != nil || tok == "" {
		t.Fatalf("token: %q %v", tok, err)
	}
	if again, _ := m.ProviderToken(); again != tok {
		t.Fatal("the bearer changed without a rotation")
	}
	rot, err := m.RotateProviderToken()
	if err != nil || rot == tok {
		t.Fatalf("rotate: %q %v", rot, err)
	}

	if err := m.StopProvider(); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if m.Provider(ctx).Running {
		t.Fatal("still reported running after stop")
	}
	if err := m.StopProvider(); err != nil {
		t.Fatalf("idempotent stop: %v", err)
	}
}

// TestLaunchCodexNeedsAnInstalledProfile keeps the ordering honest: launching
// before installing would start Codex with a profile name Codex never saw.
func TestLaunchCodexNeedsAnInstalledProfile(t *testing.T) {
	t.Setenv(config.EnvDir, t.TempDir())
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	t.Setenv("CWL_CODEX_BIN", os.Args[0]) // a real executable that is not Codex
	m, err := New(Options{Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if _, err := m.LaunchCodex(t.Context(), t.TempDir()); err == nil {
		t.Fatal("launch without an installed profile was accepted")
	}
	if _, err := os.Stat(filepath.Join(home, "cwl.config.toml")); !os.IsNotExist(err) {
		t.Fatal("a failed launch left a profile behind")
	}
}

// TestSaveProviderRestartsTheListener: the edited address takes effect without
// a restart of the process, and a public address is refused.
func TestSaveProviderRestartsTheListener(t *testing.T) {
	t.Setenv(config.EnvDir, t.TempDir())
	m, err := New(Options{Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	p := config.DefaultSettings().Provider
	p.Addr = "127.0.0.1:8797"
	if err := m.SaveProvider(p); err != nil {
		t.Fatal(err)
	}
	if err := m.StartProvider(context.Background()); err != nil {
		t.Fatal(err)
	}
	p.Addr = "127.0.0.1:8798"
	if err := m.SaveProvider(p); err != nil {
		t.Fatal(err)
	}
	if got := m.Provider(context.Background()).BaseURL; got != "http://127.0.0.1:8798/v1" {
		t.Fatalf("listener did not move: %s", got)
	}
	if err := m.SaveProvider(config.Provider{Addr: "192.168.1.5:8766"}); err == nil {
		t.Fatal("a public address was accepted")
	}
}

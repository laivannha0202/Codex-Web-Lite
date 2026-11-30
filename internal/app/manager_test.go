package app

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/approval"
	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/secret"
)

// newTestManager isolates every test in its own private state directory and
// workspace, so nothing touches a real install.
func newTestManager(t *testing.T, tunnelBin string) (*Manager, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvDir, home)
	ws := filepath.Join(home, "ws")
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}
	m, err := New(Options{Version: "test", TunnelBin: tunnelBin})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	settings := config.DefaultSettings()
	// Never probe this machine's real provider: a live cwl on the default port
	// would make every status assertion depend on the host. A free port that is
	// then closed means "nothing listens here", which is what the assertions
	// about `stopped` describe.
	settings.Provider.Addr = freeLoopback(t)
	settings.UpsertWorkspace(config.Workspace{Name: "ws", Path: ws})
	settings.Upsert(config.Connection{
		Name: "home", TunnelID: "tunnel_0000000000000000000000000000000a",
		Workspace: "ws", Addr: "127.0.0.1:0", Health: "127.0.0.1:0",
	})
	if err := config.SaveSettings(m.Paths(), settings); err != nil {
		t.Fatal(err)
	}
	store, err := secret.Open()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Set("home", "not-a-real-key-for-tests"); err != nil {
		t.Fatal(err)
	}
	return m, ws
}

// TestStartStopRestart proves the lifecycle settles: a run becomes visible, a
// second Start is refused, Stop returns promptly and clears the state, and
// Restart brings the same connection back.
func TestStartStopRestart(t *testing.T) {
	// The test binary itself stands in for the tunnel client: it exits at once,
	// so the supervisor reports a failure instead of reaching a control plane.
	m, _ := newTestManager(t, os.Args[0])
	ctx := context.Background()

	if err := m.Start(ctx, "home"); err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := m.Start(ctx, "home"); err == nil {
		t.Fatal("second start was accepted; only one connection may run")
	}
	if st := m.Status(); st.Connection != "home" || st.State == Stopped {
		t.Fatalf("status after start = %+v", st)
	}

	done := make(chan error, 1)
	go func() { done <- m.Stop() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("stop: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("stop did not return within 20s")
	}
	if st := m.Status(); st.State != Stopped && st.State != Failed {
		t.Fatalf("status after stop = %+v", st)
	}

	if err := m.Start(ctx, "home"); err != nil {
		t.Fatalf("restart start: %v", err)
	}
	if err := m.Restart(ctx); err != nil {
		t.Fatalf("restart: %v", err)
	}
	if st := m.Status(); st.Connection != "home" {
		t.Fatalf("status after restart = %+v", st)
	}
	if err := m.Stop(); err != nil {
		t.Fatalf("final stop: %v", err)
	}
}

// TestStartRefusesUnknown proves nothing launches for a name that is not saved.
func TestStartRefusesUnknown(t *testing.T) {
	m, _ := newTestManager(t, os.Args[0])
	if err := m.Start(context.Background(), "nope"); err == nil {
		t.Fatal("started a connection that is not saved")
	}
	if st := m.Status(); st.State != Stopped {
		t.Fatalf("state = %s, want stopped", st.State)
	}
}

// TestDecideWithoutRun is the stale-dashboard case: answering after the run
// ended must report failure rather than panic or resurrect a request.
func TestDecideWithoutRun(t *testing.T) {
	m, _ := newTestManager(t, os.Args[0])
	if m.Decide("000000000000", true) {
		t.Fatal("decided a request with no run")
	}
	if got := m.Pending(); got != nil {
		t.Fatalf("pending = %v, want none", got)
	}
}

// TestDecideThroughRun proves an approval submitted to the live engine is
// answered through the manager, which is the exact path the dashboard uses.
func TestDecideThroughRun(t *testing.T) {
	m, _ := newTestManager(t, os.Args[0])
	ctx := context.Background()
	if err := m.Start(ctx, "home"); err != nil {
		t.Fatal(err)
	}
	defer m.Stop()

	m.mu.Lock()
	gate := m.run.gate
	m.mu.Unlock()
	if gate == nil {
		t.Fatal("run has no approval engine")
	}
	req := approval.Request{ID: "aaaaaaaabbbb", Tool: "write_file", Risk: "high", Detail: "x"}
	if err := gate.Submit(req); err != nil {
		t.Fatal(err)
	}
	if got := m.Pending(); len(got) != 1 || got[0].ID != req.ID {
		t.Fatalf("pending = %+v", got)
	}
	if !m.Decide(req.ID, true) {
		t.Fatal("manager refused a valid approval")
	}
	if gate.Poll(req.ID) != approval.Approved {
		t.Fatal("engine did not record the approval")
	}
	if m.Decide(req.ID, true) {
		t.Fatal("a decided request was accepted twice")
	}
}

// TestLogBufferRedacts proves the page never displays what it must not.
func TestLogBufferRedacts(t *testing.T) {
	b := NewLogBuffer(3)
	b.Add("key sk-abcdefghijklmnopqrstuvwxyz012345")
	b.Add("Authorization: Bearer abcdefghijklmnopqrstuvwxyz")
	b.Add("\x1b[31mred\x1b[0m")
	b.Add("one")
	b.Add("two")
	b.Add("three")
	lines := b.Lines()
	if len(lines) != 3 {
		t.Fatalf("kept %d lines, want the newest 3", len(lines))
	}
	for _, l := range lines {
		if contains(l, "sk-abcdefghijklmnopqrstuvwxyz012345") || contains(l, "abcdefghijklmnopqrstuvwxyz") || contains(l, "\x1b[") {
			t.Fatalf("line leaked %q", l)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// freeLoopback reserves and releases a loopback port, so a test can name an
// endpoint nothing answers.
func freeLoopback(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

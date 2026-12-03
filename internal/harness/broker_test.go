package harness

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/approval"
)

func newBroker(t *testing.T, write, exec bool) (*Broker, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := New(Options{Root: dir, AllowWrite: write, AllowExec: exec, Version: "test"})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(b.Close)
	return b, dir
}

// TestBrokerServesTheNativeTools: acquiring a capability reaches the same tool
// server a local client gets, and a read runs and returns real bytes.
func TestBrokerServesTheNativeTools(t *testing.T) {
	b, _ := newBroker(t, false, false)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	g, err := b.Acquire(ctx, "resp_test")
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if len(g.Tools) < 19 {
		t.Errorf("advertised %d tools, want the full MCP surface", len(g.Tools))
	}
	if g.Write || g.Exec || g.Workspace == "" {
		t.Errorf("grant = %+v", g)
	}
	res, err := b.Invoke(ctx, g.Capability, "read_file", map[string]any{"path": "go.mod"})
	if err != nil {
		t.Fatalf("invoke: %v", err)
	}
	if !strings.Contains(res.Output, "module example.test") {
		t.Errorf("read output = %q", res.Output)
	}
}

// TestCapabilityIsTheGate: without a live capability nothing runs, and a
// released one stops working immediately.
func TestCapabilityIsTheGate(t *testing.T) {
	b, _ := newBroker(t, false, false)
	ctx := context.Background()
	if _, err := b.Invoke(ctx, "not-a-capability", "read_file", map[string]any{"path": "go.mod"}); err == nil {
		t.Fatal("an unknown capability was accepted")
	}
	g, err := b.Acquire(ctx, "resp_test")
	if err != nil {
		t.Fatal(err)
	}
	if !b.Release(g.Capability) {
		t.Fatal("release refused a live capability")
	}
	if _, err := b.Invoke(ctx, g.Capability, "read_file", map[string]any{"path": "go.mod"}); err == nil {
		t.Fatal("a released capability still worked")
	}
}

// TestUnadvertisedToolIsRefused: a name the workspace never advertised cannot
// be reached through the broker.
func TestUnadvertisedToolIsRefused(t *testing.T) {
	b, _ := newBroker(t, false, false)
	ctx := context.Background()
	g, err := b.Acquire(ctx, "resp_test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Invoke(ctx, g.Capability, "exec_shell", map[string]any{"command": "whoami"}); err == nil {
		t.Fatal("an unadvertised tool was reachable")
	}
}

// TestWritesNeedTheOperator: with write enabled, a write is refused while the
// approval is unanswered, and approved once the operator answers the exact
// request the tool submitted.
func TestWritesNeedTheOperator(t *testing.T) {
	b, dir := newBroker(t, true, false)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	g, err := b.Acquire(ctx, "resp_test")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := b.Invoke(ctx, g.Capability, "write_file", map[string]any{"path": "new.txt", "content": "hi"})
		done <- err
	}()
	var req approval.Request
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if list := b.Pending(g.Capability); len(list) > 0 {
			req = list[0].(approval.Request)
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if req.ID == "" {
		t.Fatal("the write did not ask for approval")
	}
	if !b.Decide(g.Capability, req.ID, true) {
		t.Fatal("the operator's approval was not recorded")
	}
	if err := <-done; err != nil {
		t.Fatalf("approved write failed: %v", err)
	}
	if body, err := os.ReadFile(filepath.Join(dir, "new.txt")); err != nil || string(body) != "hi" {
		t.Fatalf("file = %q %v", body, err)
	}
	// The same mutation cannot run twice under one capability.
	if _, err := b.Invoke(ctx, g.Capability, "write_file", map[string]any{"path": "new.txt", "content": "hi"}); err == nil {
		t.Fatal("an identical mutation replayed")
	}
}

// TestTrustedRootsDecideTheWorkspace: a capability is minted for the session's
// own trusted root, a directory inside one, or another trusted root — and any
// other path is refused before a tool session exists.
func TestTrustedRootsDecideTheWorkspace(t *testing.T) {
	a, b2 := t.TempDir(), t.TempDir()
	inside := filepath.Join(b2, "sub")
	if err := os.MkdirAll(inside, 0o700); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	b, err := New(Options{Roots: []string{a, b2}, Version: "test"})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(b.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	g, err := b.AcquireIn(ctx, "resp_a", b2)
	if err != nil {
		t.Fatalf("second root refused: %v", err)
	}
	// The broker resolves the directory to its real path; on Windows that may
	// expand an 8.3 component such as LAIVAN~1.
	want, err := filepath.EvalSymlinks(b2)
	if err != nil {
		t.Fatal(err)
	}
	if g.Workspace != want {
		t.Fatalf("workspace = %q, want %q", g.Workspace, want)
	}
	if _, err := b.AcquireIn(ctx, "resp_b", inside); err != nil {
		t.Fatalf("subdirectory of a trusted root refused: %v", err)
	}
	_, err = b.AcquireIn(ctx, "resp_c", other)
	if err == nil {
		t.Fatal("a directory outside every trusted root was served")
	}
	if !strings.Contains(err.Error(), "outside every trusted root") || !strings.Contains(err.Error(), a) {
		t.Fatalf("refusal does not name the roots: %v", err)
	}
}

// TestMissingDirectoryRefusal: a session that reports no directory with several
// roots must be told to choose, never silently handed the first.
func TestMissingDirectoryRefusal(t *testing.T) {
	a, b2 := t.TempDir(), t.TempDir()
	b, err := New(Options{Roots: []string{a, b2}, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	if _, err := b.Acquire(context.Background(), "resp_x"); err == nil || !strings.Contains(err.Error(), "no directory") {
		t.Fatalf("ambiguous acquire = %v", err)
	}
}

package harness

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
)

// fakeCaps resolves exactly the tokens it was given, so the connector can be
// driven from an event capability without an events.Server in this package.
type fakeCaps map[string]mcpserver.CapabilityGrant

func (f fakeCaps) ResolveCapability(_ context.Context, tok string) (mcpserver.CapabilityGrant, bool) {
	g, ok := f[tok]
	return g, ok
}

func (f fakeCaps) RevokeCapability(tok string) { delete(f, tok) }

// TestEventCapabilityDrivesOneTask is the automatic path's contract: a task.ready
// capability reaches the task it was minted for, and only that one. It is a
// capability, not the handle: the conversation never sees the turn secret.
func TestEventCapabilityDrivesOneTask(t *testing.T) {
	rootA, rootB := t.TempDir(), t.TempDir()
	turns := newFakeTurns("resp_a", "TURN A", "resp_b", "TURN B")
	b, err := New(Options{Root: rootA, Version: "test", Turns: turns, Roots: []string{rootA, rootB}})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(b.Close)

	handleA, _, err := b.MintTurn("resp_a", rootA)
	if err != nil {
		t.Fatalf("mint a: %v", err)
	}
	handleB, _, err := b.MintTurn("resp_b", rootB)
	if err != nil {
		t.Fatalf("mint b: %v", err)
	}
	caps := fakeCaps{
		"cap_for_a": {Turn: handleA, Task: "resp_a", Workspace: rootA},
		"cap_for_b": {Turn: handleB, Task: "resp_b", Workspace: rootB},
	}
	srv := mcpserver.NewConnServer(b, nil, "test", mcpserver.Trust{}, caps)
	h, err := mcpserver.Handler(nil, "test", mcpserver.HTTPOptions{Token: testToken, Server: func() *mcp.Server { return srv }})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)

	sess := connect(t, ts.URL, testToken)
	// The capability alone reads its own task; the raw handle was never sent.
	if got := callTool(t, sess, "task_context", map[string]any{"authorization": "cap_for_a"}); got != "TURN A" {
		t.Fatalf("capability read %q", got)
	}
	// A capability whose grant names another workspace than the turn reports
	// reaches nothing, even though the handle behind it is live.
	wrong := fakeCaps{"cap_wrong": {Turn: handleA, Task: "resp_a", Workspace: rootB}}
	_ = wrong
	// An unknown capability is refused exactly like a missing turn.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "task_context",
		Arguments: map[string]any{"authorization": "cap_unknown"}})
	if err == nil && !res.IsError {
		t.Fatal("an unknown capability was accepted")
	}
}

// TestCapabilityForAForeignWorkspaceIsRefused pins the binding check: the grant
// says which workspace it was minted for, and the turn it resolves to must name
// that same root. A mismatch reaches nothing.
func TestCapabilityForAForeignWorkspaceIsRefused(t *testing.T) {
	rootA, rootB := t.TempDir(), t.TempDir()
	turns := newFakeTurns("resp_a", "TURN A")
	b, err := New(Options{Root: rootA, Version: "test", Turns: turns, Roots: []string{rootA, rootB}})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(b.Close)
	handle, _, err := b.MintTurn("resp_a", rootA)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	caps := fakeCaps{"cap_crossed": {Turn: handle, Task: "resp_a", Workspace: rootB}}
	srv := mcpserver.NewConnServer(b, nil, "test", mcpserver.Trust{}, caps)
	h, err := mcpserver.Handler(nil, "test", mcpserver.HTTPOptions{Token: testToken, Server: func() *mcp.Server { return srv }})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)

	sess := connect(t, ts.URL, testToken)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "task_context",
		Arguments: map[string]any{"authorization": "cap_crossed"}})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if !res.IsError {
		t.Fatalf("a capability minted for another workspace read %s", textOf(res))
	}
}

// TestConnectorStatusNeedsNoTurn: a chat that has not yet received an event can
// still ask which connector it is talking to. The answer names the catalog and
// the approval source and leaks no secret, so a stale plugin is diagnosable
// without a Codex turn.
func TestConnectorStatusNeedsNoTurn(t *testing.T) {
	b, err := New(Options{Root: t.TempDir(), Version: "test"})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(b.Close)
	srv := connHandler(t, b)
	sess := connect(t, srv.URL, testToken)

	got := callTool(t, sess, "connector_status", nil)
	for _, want := range []string{`"catalog"`, `"events_advertised": true`, `"inference": "none"`} {
		if !strings.Contains(got, want) {
			t.Errorf("connector_status lacks %s: %s", want, got)
		}
	}
	if strings.Contains(got, testToken) {
		t.Fatalf("connector_status leaked the bearer: %s", got)
	}
	// The same session still needs a turn for the workspace tools, so the
	// diagnostic did not turn into a way to reach files.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "list_files", Arguments: map[string]any{}})
	if err == nil && !res.IsError {
		t.Fatal("list_files answered with no turn")
	}
}

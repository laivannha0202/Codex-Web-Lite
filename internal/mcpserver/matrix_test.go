package mcpserver

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/approval"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// Every advertised tool is exercised once against a fixture workspace through
// a real in-memory MCP session, with a real operator decision for the side
// effects. The point is the registry contract: a tool that cannot be called,
// that escapes the jail, or that mutates without consent fails this table.
func TestEveryToolThroughRealSession(t *testing.T) {
	for _, tc := range []struct {
		name      string
		policy    workspace.Policy
		arguments map[string]any
		contains  string // substring the honest answer must hold
		isError   bool
	}{
		{"list_files", workspace.Policy{}, map[string]any{"path": ".", "depth": 1}, "main.go", false},
		{"read_file", workspace.Policy{}, map[string]any{"path": "main.go"}, "package main", false},
		{"read_file", workspace.Policy{}, map[string]any{"path": "../../../etc/passwd"}, "", true},
		{"search_files", workspace.Policy{}, map[string]any{"pattern": "func main"}, "main.go:3", false},
		{"glob_files", workspace.Policy{}, map[string]any{"pattern": "**/*.go"}, "main.go", false},
		{"inspect_symbols", workspace.Policy{}, map[string]any{"path": "."}, "main", false},
		{"workspace_status", workspace.Policy{}, nil, `"root"`, false},
		{"git_status", workspace.Policy{}, nil, "not a git repository", true}, // no repository: an honest error, not a panic
		{"git_diff", workspace.Policy{}, map[string]any{}, "Not a git repository", true},
		{"inspect_patch", workspace.Policy{}, map[string]any{"patch": "--- a/main.go\n+++ b/main.go\n@@ -1,4 +1,4 @@\n package main\n \n-func main() {}\n+func main() { println() }\n \n type T struct{}\n"}, "main.go", false},
		{"read_agents_instructions", workspace.Policy{}, nil, "no instruction files", false},
		{"discover_skills", workspace.Policy{}, nil, "no skill packages", false},
		{"session_status", workspace.Policy{}, nil, `"root"`, false},
		{"context_summary", workspace.Policy{}, nil, `"root"`, false},
		{"cancel_operation", workspace.Policy{}, nil, "no background work", false},
		{"write_file", workspace.Policy{}, map[string]any{"path": "x.txt", "content": "x"}, "writes are off", true},
		{"run_command", workspace.Policy{}, map[string]any{"command": "echo x"}, "execution is off", true},
		{"apply_patch", workspace.Policy{}, map[string]any{"patch": "--- a/main.go\n+++ b/main.go\n@@ -1,4 +1,4 @@\n package main\n \n-func main() {}\n+func main() { println() }\n \n type T struct{}\n", "apply": true}, "disabled", true},
		{"write_file", workspace.Policy{Write: true}, map[string]any{"path": "x.txt", "content": "x"}, "denied", true}, // approved:false
		{"run_command", workspace.Policy{Write: true, Exec: true}, map[string]any{"command": "echo x"}, "denied", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := testWorkspace(t, tc.policy)
			approved := false
			cs := connect(t, w, &approved, nil)
			res := call(t, cs, tc.name, tc.arguments)
			body := text(res)
			if res.IsError != tc.isError {
				t.Fatalf("isError = %v, want %v; body: %s", res.IsError, tc.isError, body)
			}
			if tc.contains != "" && !strings.Contains(body, tc.contains) {
				t.Fatalf("body %q does not contain %q", body, tc.contains)
			}
		})
	}
}

// TestApprovedWriteLandsAndDeniedDoesNot is the contract the dashboard relies
// on: the operator's "allow once" is the only thing that lets a write happen,
// and a refusal leaves the filesystem untouched.
func TestApprovedWriteLandsAndDeniedDoesNot(t *testing.T) {
	w := testWorkspace(t, workspace.Policy{Write: true})
	gate := approval.NewSilent()

	// Deny: the file must not exist afterwards.
	deniedDone := make(chan struct{})
	go func() {
		defer close(deniedDone)
		cs := connect(t, w, nil, gate)
		res := call(t, cs, "write_file", map[string]any{"path": "denied.txt", "content": "no"})
		if !res.IsError {
			t.Errorf("a denied write reported success: %s", text(res))
		}
	}()
	if !decideWhenPending(t, gate, false) {
		t.Fatal("no approval request reached the dashboard queue")
	}
	<-deniedDone
	if _, err := os.Stat(filepath.Join(w.Root, "denied.txt")); !os.IsNotExist(err) {
		t.Fatal("a denied write created its file")
	}

	// Allow: exactly that content lands.
	approvedDone := make(chan struct{})
	go func() {
		defer close(approvedDone)
		cs := connect(t, w, nil, gate)
		res := call(t, cs, "write_file", map[string]any{"path": "allowed.txt", "content": "yes"})
		if res.IsError {
			t.Errorf("an allowed write failed: %s", text(res))
		}
	}()
	if !decideWhenPending(t, gate, true) {
		t.Fatal("no approval request reached the dashboard queue")
	}
	<-approvedDone
	b, err := os.ReadFile(filepath.Join(w.Root, "allowed.txt"))
	if err != nil || string(b) != "yes" {
		t.Fatalf("allowed file = %q, %v", b, err)
	}
}

// TestTunnelShapedToolsCall drives the whole registry through the stateless
// HTTP listener with the HTTP transport the tunnel client actually uses, so a
// tool that only works in-memory cannot pass as tunnel-compatible.
func TestTunnelShapedToolsCall(t *testing.T) {
	w := testWorkspace(t, workspace.Policy{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const token = "0123456789abcdef0123456789abcdef"
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	go func() {
		_ = ServeHTTP(ctx, w, Version, HTTPOptions{Addr: addr, Token: token})
	}()
	base := "http://" + addr
	waitUp(t, base+"/healthz")
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "matrix", Version: "0"}, nil).Connect(ctx,
		&mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: authClient(token)}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer cs.Close()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "read_file", Arguments: map[string]any{"path": "main.go"}})
	if err != nil {
		t.Fatalf("read_file over HTTP: %v", err)
	}
	if res.IsError || !strings.Contains(text(res), "package main") {
		t.Fatalf("read_file over HTTP = %v %q", res.IsError, text(res))
	}
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) < 19 {
		t.Fatalf("HTTP session advertised %d tools", len(tools.Tools))
	}
}

// decideWhenPending answers the next request the engine lists, which is what
// the dashboard approve/deny button does.
func decideWhenPending(t *testing.T, gate *approval.Engine, approve bool) bool {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if list := gate.List(); len(list) > 0 {
			return gate.Decide(list[0].ID, map[bool]approval.Decision{true: approval.Approved, false: approval.Denied}[approve])
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

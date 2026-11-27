package mcpserver

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

func testWorkspace(t *testing.T, p workspace.Policy) *workspace.Workspace {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n\ntype T struct{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w, err := workspace.Open(dir, p)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func connect(t *testing.T, w *workspace.Workspace) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	srv := New(w, Version)
	t1, t2 := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, t1, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := c.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

func text(res *mcp.CallToolResult) string {
	var sb strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	return sb.String()
}

func TestToolListShape(t *testing.T) {
	cs := connect(t, testWorkspace(t, workspace.Policy{}))
	want := []string{"list_files", "read_file", "search_files", "inspect_symbols", "workspace_status",
		"git_status", "git_diff", "inspect_patch", "apply_patch", "write_file", "run_command",
		"run_build", "run_tests", "discover_skills", "read_agents_instructions",
		"session_status", "context_summary", "cancel_operation"}
	seen := map[string]bool{}
	for tool, err := range cs.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		seen[tool.Name] = true
	}
	for _, n := range want {
		if !seen[n] {
			t.Errorf("tool %q not advertised", n)
		}
	}
}

func TestReadToolsAndJail(t *testing.T) {
	w := testWorkspace(t, workspace.Policy{})
	cs := connect(t, w)
	if res := call(t, cs, "read_file", map[string]any{"path": "main.go"}); !strings.Contains(text(res), "func main") {
		t.Fatalf("read_file: %s", text(res))
	}
	res := call(t, cs, "read_file", map[string]any{"path": "../secret.txt"})
	if !res.IsError {
		t.Fatal("path traversal was not refused")
	}
	if res := call(t, cs, "inspect_symbols", map[string]any{}); !strings.Contains(text(res), "type T") {
		t.Fatalf("inspect_symbols: %s", text(res))
	}
	if res := call(t, cs, "search_files", map[string]any{"pattern": "func main"}); !strings.Contains(text(res), "main.go:3") {
		t.Fatalf("search_files: %s", text(res))
	}
}

func TestWriteToolsRespectPolicy(t *testing.T) {
	readOnly := connect(t, testWorkspace(t, workspace.Policy{}))
	if res := call(t, readOnly, "write_file", map[string]any{"path": "x.txt", "content": "x"}); !res.IsError {
		t.Fatal("write_file succeeded without --allow-write")
	}
	if res := call(t, readOnly, "run_command", map[string]any{"command": "echo hi"}); !res.IsError {
		t.Fatal("run_command succeeded without --allow-exec")
	}

	rw := connect(t, testWorkspace(t, workspace.Policy{Write: true, Exec: true}))
	if res := call(t, rw, "write_file", map[string]any{"path": "x.txt", "content": "hello"}); res.IsError {
		t.Fatalf("write_file: %s", text(res))
	}
	res := call(t, rw, "run_command", map[string]any{"command": "echo hi"})
	if res.IsError || !strings.Contains(text(res), "hi") {
		t.Fatalf("run_command: %s", text(res))
	}
}

func TestPromptsAndResources(t *testing.T) {
	cs := connect(t, testWorkspace(t, workspace.Policy{}))
	ctx := context.Background()
	n := 0
	for p, err := range cs.Prompts(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		if p.Name == "" {
			t.Error("prompt without a name")
		}
		n++
	}
	if n == 0 {
		t.Fatal("no prompts advertised")
	}
	res, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "cwl://file/main.go"})
	if err != nil {
		t.Fatalf("read template: %v", err)
	}
	if len(res.Contents) != 1 || !strings.Contains(res.Contents[0].Text, "package main") {
		t.Fatalf("template content: %+v", res.Contents)
	}
	if _, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "cwl://file/../escape"}); err == nil {
		t.Fatal("template read escaped the workspace")
	}
}

func TestNoCredentialReads(t *testing.T) {
	// The server must work with no credential present at all.
	for _, k := range []string{"OPENAI_API_KEY", "CWL_MCP_TOKEN", "CWL_CODEX"} {
		t.Setenv(k, "")
	}
	cs := connect(t, testWorkspace(t, workspace.Policy{}))
	res := call(t, cs, "workspace_status", map[string]any{})
	if !strings.Contains(text(res), "no Codex, SIWC or API key is read") {
		t.Fatalf("status: %s", text(res))
	}
}

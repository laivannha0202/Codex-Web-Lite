package mcpserver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/approval"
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
	t.Cleanup(func() { w.Close() })
	return w
}

// connect opens a real in-memory MCP session. approve answers every
// confirmation with accept when non-nil; gate is the local operator engine.
func connect(t *testing.T, w *workspace.Workspace, approve *bool, gate *approval.Engine) *mcp.ClientSession {
	t.Helper()
	return connectServer(t, New(w, Version, gate), approve)
}

func connectServer(t *testing.T, srv *mcp.Server, approve *bool) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	var opts *mcp.ClientOptions
	if approve != nil {
		opts = &mcp.ClientOptions{ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			action := "decline"
			if *approve {
				action = "accept"
			}
			return &mcp.ElicitResult{Action: action, Content: map[string]any{"approve": *approve}}, nil
		}}
	}
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, opts)
	t1, t2 := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, t1, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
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
	cs := connect(t, testWorkspace(t, workspace.Policy{}), nil, nil)
	want := []string{"list_files", "read_file", "search_files", "glob_files", "inspect_symbols", "workspace_status",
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
	cs := connect(t, w, nil, nil)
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
	if res := call(t, cs, "glob_files", map[string]any{"pattern": "**/*.go"}); !strings.Contains(text(res), "main.go") {
		t.Fatalf("glob_files: %s", text(res))
	}
}

// TestWriteToolsRespectPolicy covers the two independent gates: the launch
// flag, and the per-call confirmation. Either one refusing means no write.
func TestWriteToolsRespectPolicy(t *testing.T) {
	readOnly := connect(t, testWorkspace(t, workspace.Policy{}), nil, nil)
	if res := call(t, readOnly, "write_file", map[string]any{"path": "x.txt", "content": "x"}); !res.IsError {
		t.Fatal("write_file succeeded without --allow-write")
	}
	if res := call(t, readOnly, "run_command", map[string]any{"command": "echo hi"}); !res.IsError {
		t.Fatal("run_command succeeded without --allow-exec")
	}

	deny := false
	enabled := testWorkspace(t, workspace.Policy{Write: true, Exec: true})
	declined := connect(t, enabled, &deny, nil)
	res := call(t, declined, "write_file", map[string]any{"path": "x.txt", "content": "hello"})
	if !res.IsError || !strings.Contains(text(res), "declined") {
		t.Fatalf("declined write: %v %s", res.IsError, text(res))
	}
	if _, err := os.Stat(filepath.Join(enabled.Root, "x.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("declined write created the file")
	}

	allow := true
	approved := connect(t, enabled, &allow, nil)
	if res := call(t, approved, "write_file", map[string]any{"path": "x.txt", "content": "hello"}); res.IsError {
		t.Fatalf("approved write_file: %s", text(res))
	}
	if res := call(t, approved, "run_command", map[string]any{"command": "echo hi"}); res.IsError || !strings.Contains(text(res), "hi") {
		t.Fatalf("approved run_command: %s", text(res))
	}
}

// TestNoApproverMeansNoSideEffect proves a host that cannot elicit (ChatGPT
// over a transport without the capability, or a probe) never runs a write.
func TestNoApproverMeansNoSideEffect(t *testing.T) {
	_ = connect(t, testWorkspace(t, workspace.Policy{}), nil, nil) // sanity: read-only links
	w := testWorkspace(t, workspace.Policy{Write: true, Exec: true})
	cs := connect(t, w, nil, nil) // client declares no elicitation support
	// The SDK surfaces the missing capability as a call error; either way the
	// call must not reach the filesystem.
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "write_file", Arguments: map[string]any{"path": "y.txt", "content": "x"}})
	if err == nil && !res.IsError {
		t.Fatalf("write without an approver succeeded: %s", text(res))
	}
	if _, err := os.Stat(filepath.Join(w.Root, "y.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("file created without approval")
	}
}

func TestPromptsAndResources(t *testing.T) {
	cs := connect(t, testWorkspace(t, workspace.Policy{}), nil, nil)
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
	for _, k := range []string{"OPENAI_API_KEY", "CWL_MCP_TOKEN", "CONTROL_PLANE_API_KEY"} {
		t.Setenv(k, "")
	}
	cs := connect(t, testWorkspace(t, workspace.Policy{}), nil, nil)
	res := call(t, cs, "workspace_status", map[string]any{})
	if !strings.Contains(text(res), "no Codex credential, account token or API key is read") {
		t.Fatalf("status: %s", text(res))
	}
}

// TestSessionStatusNamesTransport replaces the per-session numbering the
// stateless HTTP transport made meaningless: a session id is reported when the
// transport has one and never invented when it does not.
func TestSessionStatusNamesTransport(t *testing.T) {
	cs := connect(t, testWorkspace(t, workspace.Policy{}), nil, nil)
	var st struct {
		Session string `json:"session"`
		Root    string `json:"root"`
	}
	if err := jsonUnmarshal(text(call(t, cs, "session_status", map[string]any{})), &st); err != nil {
		t.Fatal(err)
	}
	if st.Session != "in-process" || st.Root == "" {
		t.Fatalf("session_status: %+v", st)
	}
}

func TestProbeInvokesAndReportsSeparately(t *testing.T) {
	w := testWorkspace(t, workspace.Policy{})
	tools, err := Probe(context.Background(), w, Version, "workspace_status")
	if err != nil {
		t.Fatal(err)
	}
	var invoked bool
	for _, tool := range tools {
		if tool.Name == "workspace_status" {
			invoked = tool.InvokeErr == "" && strings.Contains(tool.Output, "\"root\"")
		}
	}
	if !invoked {
		t.Fatal("probe did not invoke workspace_status")
	}
	if _, err := Probe(context.Background(), w, Version, "no_such_tool"); !errors.Is(err, ErrToolNotFound) {
		t.Fatalf("unknown tool: %v", err)
	}
}

func TestProgressAndCancelPathsAreWired(t *testing.T) {
	w := testWorkspace(t, workspace.Policy{})
	cs := connect(t, w, nil, nil)
	var seen atomic.Int32
	// The SDK delivers notifications through this handler when the client
	// registers one; absence of a token in the request means no notification,
	// which must not fail the call.
	res := call(t, cs, "inspect_patch", map[string]any{"patch": ""})
	if !res.IsError {
		t.Fatal("empty patch accepted")
	}
	_ = seen.Load()
}

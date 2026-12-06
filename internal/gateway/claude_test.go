package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/chatgptplan"
	"github.com/laivannha0202/codex-web-lite/internal/secret"
)

const fixtureModel = "gateway-coding-fixture"

// fixtureProvider supplies deterministic events exclusively to tests.
type fixtureProvider struct {
	open func(InferenceRequest) func(context.Context, func(InferenceEvent) error) error
}

func (fixtureProvider) Models() []Model {
	return []Model{{ID: fixtureModel, Name: "Coding fixture", Owner: "test-fixture", Created: time.Unix(0, 0)}}
}

func (fixtureProvider) Capabilities() ProviderCapabilities {
	return ProviderCapabilities{Mode: "test_fixture", Authorization: "fixture", Ready: true, ToolCalls: true, Incremental: true, TokenCounting: "estimated"}
}

func (fixtureProvider) CountTokens(_ context.Context, req InferenceRequest) (int, error) {
	return estimateInput(req), nil
}

func (f fixtureProvider) Open(_ context.Context, req InferenceRequest) (Turn, error) {
	return &fixtureTurn{id: "msg_" + token(), run: f.open(req)}, nil
}

type fixtureTurn struct {
	id  string
	run func(context.Context, func(InferenceEvent) error) error
}

func (f *fixtureTurn) ID() string { return f.id }
func (f *fixtureTurn) Close()     {}
func (f *fixtureTurn) Run(ctx context.Context, emit func(InferenceEvent) error) error {
	return f.run(ctx, emit)
}

type fixturePlanStream []chatgptplan.ResponseEvent

func (s fixturePlanStream) Run(emit func(chatgptplan.ResponseEvent) error) error {
	for _, event := range s {
		if err := emit(event); err != nil {
			return err
		}
	}
	return nil
}

func (fixturePlanStream) Close() {}

func scriptedBlocks(content ...block) (planStream, error) {
	var events fixturePlanStream
	for i, b := range content {
		id := fmt.Sprintf("fixture_item_%d", i)
		item := chatgptplan.ResponseItem{ID: id, Type: "message", Status: "completed"}
		if b.Type == "tool_use" {
			item.Type, item.Namespace = "function_call", nativeNamespace
			item.CallID, item.Name, item.Arguments = b.ID, b.Name, string(b.Input)
		} else {
			middle := len(b.Text) / 2
			events = append(events,
				chatgptplan.ResponseEvent{Type: "response.output_text.delta", ItemID: id, Delta: b.Text[:middle]},
				chatgptplan.ResponseEvent{Type: "response.output_text.delta", ItemID: id, Delta: b.Text[middle:]})
		}
		events = append(events, chatgptplan.ResponseEvent{Type: "response.output_item.done", Item: item})
	}
	last := chatgptplan.ResponseEvent{Type: "response.completed"}
	last.Response.Status = "completed"
	last.Response.Usage = &chatgptplan.Usage{InputTokens: 120, OutputTokens: 60}
	return append(events, last), nil
}

func TestClaudeCodeFixtureCodingTask(t *testing.T) {
	bin := os.Getenv("GATEWAY_CLAUDE_BIN")
	if bin == "" {
		t.Skip("set GATEWAY_CLAUDE_BIN to the official Claude Code binary")
	}
	bin, err := filepath.Abs(bin)
	if err != nil {
		t.Fatal(err)
	}
	root, configDir := t.TempDir(), t.TempDir()
	const bad = "package fixture\n\nfunc Add(a, b int) int { return a - b }\n"
	const fixed = "package fixture\n\nfunc Add(a, b int) int { return a + b }\n"
	const mcpTool = "mcp__gateway_fixture__verify_workspace"
	for name, body := range map[string]string{
		"go.mod":      "module example.test/fixture\n\ngo 1.25.0\n",
		"add.go":      bad,
		"add_test.go": "package fixture\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) { if Add(2, 3) != 5 { t.Fatal(\"addition is broken\") } }\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	before := exec.Command("go", "test", "./...")
	before.Dir = root
	if output, err := before.CombinedOutput(); err == nil || !bytes.Contains(output, []byte("addition is broken")) {
		t.Fatalf("fixture did not fail for the expected reason: %v %s", err, output)
	}

	peer := mcp.NewServer(&mcp.Implementation{Name: "gateway-coding-fixture", Version: "1"}, nil)
	mcp.AddTool(peer, &mcp.Tool{Name: "verify_workspace", Description: "Verify the isolated fixture source"},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			content, err := os.ReadFile(filepath.Join(root, "add.go"))
			if err != nil || string(content) != fixed {
				return nil, nil, fmt.Errorf("fixture workspace verification failed")
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "MCP_WORKSPACE_VERIFIED"}}}, nil, nil
		})
	mcpHTTP := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return peer }, nil))
	defer mcpHTTP.Close()
	mcpConfig := filepath.Join(configDir, "fixture-mcp.json")
	configJSON, err := json.Marshal(map[string]any{"mcpServers": map[string]any{
		"gateway_fixture": map[string]string{"type": "http", "url": mcpHTTP.URL + "/mcp"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mcpConfig, configJSON, 0600); err != nil {
		t.Fatal(err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	observe := func(format string, args ...any) {
		t.Logf(format, args...)
	}
	call := func(id, name string, input map[string]string) block {
		data, _ := json.Marshal(input)
		return block{Type: "tool_use", ID: id, Name: name, Input: data}
	}
	route, stopRoute := context.WithCancel(t.Context())
	defer stopRoute()
	vault, err := secret.OpenAt(filepath.Join(configDir, "gateway-fixture-vault"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := chatgptplan.OpenStoreAt(filepath.Join(configDir, "gateway-fixture-plan"), vault)
	if err != nil {
		t.Fatal(err)
	}
	provider := &PlanProvider{store: store, slots: make(chan struct{}, 8), state: planState{
		account: "fixture", model: fixtureModel, models: fixtureProvider{}.Models(), status: "VERIFIED", ctx: route, cancel: stopRoute,
	}}
	type compactionFixtureKey struct{}
	var compacted atomic.Bool
	provider.open = func(ctx context.Context, account string, req chatgptplan.ResponsesRequest) (planStream, error) {
		if account != "fixture" || req.Model != fixtureModel {
			return nil, fmt.Errorf("unexpected fixture route")
		}
		serialized, _ := json.Marshal(req.Input)
		if ctx.Value(compactionFixtureKey{}) == true {
			compacted.Store(true)
			return scriptedBlocks(block{Type: "text", Text: "GATEWAY_FIXTURE_COMPACT_SUMMARY"})
		}
		if bytes.Contains(serialized, []byte("GATEWAY_FIXTURE_POST_COMPACT_REQUEST")) {
			if !bytes.Contains(serialized, []byte("GATEWAY_FIXTURE_COMPACT_SUMMARY")) {
				return nil, fmt.Errorf("native session did not carry the fixture compaction summary")
			}
			return scriptedBlocks(block{Type: "text", Text: "GATEWAY_FIXTURE_AFTER_COMPACT"})
		}
		if bytes.Contains(serialized, []byte("GATEWAY_FIXTURE_RESUME_REQUEST")) {
			if !bytes.Contains(serialized, []byte("GATEWAY_FIXTURE_COMPLETE")) {
				return nil, fmt.Errorf("native resume did not carry the previous turn")
			}
			return scriptedBlocks(block{Type: "text", Text: "GATEWAY_FIXTURE_RESUMED"})
		}
		results := map[string]string{}
		for _, entry := range req.Input {
			item := entry.(map[string]any)
			if item["type"] == "function_call_output" {
				results[item["call_id"].(string)] = item["output"].(string)
			}
		}
		if output, ok := results["toolu_fixture_agent"]; ok {
			if !strings.Contains(output, "GATEWAY_FIXTURE_CHILD_RESULT") {
				return nil, fmt.Errorf("Agent did not return the foreground fixture child result")
			}
			return scriptedBlocks(block{Type: "text", Text: "GATEWAY_FIXTURE_AGENT_COMPLETE"})
		}
		if bytes.Contains(serialized, []byte("GATEWAY_FIXTURE_AGENT_CHILD")) {
			return scriptedBlocks(block{Type: "text", Text: "GATEWAY_FIXTURE_CHILD_RESULT"})
		}
		if bytes.Contains(serialized, []byte("GATEWAY_FIXTURE_AGENT_REQUEST")) {
			return scriptedBlocks(call("toolu_fixture_agent", "Agent", map[string]string{
				"description": "Check fixture workspace", "prompt": "GATEWAY_FIXTURE_AGENT_CHILD", "subagent_type": "general-purpose",
			}))
		}
		observedTools := map[string]bool{}
		for _, entry := range req.Tools {
			namespace := entry.(map[string]any)
			for _, definition := range namespace["tools"].([]any) {
				observedTools[definition.(map[string]any)["name"].(string)] = true
			}
		}
		observe("fixture model=%s input_items=%d tools=%d results=%d", req.Model, len(req.Input), len(observedTools), len(results))
		if !observedTools["Read"] || !observedTools["Write"] || !observedTools["Bash"] || !observedTools[mcpTool] {
			return nil, fmt.Errorf("missing native or MCP tool in the fixture request")
		}
		writeResult, wrote := results["toolu_fixture_write"]
		if wrote && strings.HasPrefix(writeResult, "Tool execution failed:") {
			observe("fixture Write was refused: %.300s", writeResult)
		}
		switch {
		case len(results) == 0:
			return scriptedBlocks(block{Type: "text", Text: "I’ll inspect the two fixture files."},
				call("toolu_fixture_read_source", "Read", map[string]string{"file_path": filepath.Join(root, "add.go")}),
				call("toolu_fixture_read_test", "Read", map[string]string{"file_path": filepath.Join(root, "add_test.go")}))
		case len(results) == 2 && strings.Contains(results["toolu_fixture_read_source"], "return a - b") &&
			strings.Contains(results["toolu_fixture_read_test"], "TestAdd"):
			return scriptedBlocks(call("toolu_fixture_baseline", "Bash", map[string]string{"command": "go test ./...", "description": "Reproduce the failing Go test"}))
		case len(results) == 3 && strings.Contains(results["toolu_fixture_baseline"], "addition is broken"):
			return scriptedBlocks(call("toolu_fixture_write", "Write", map[string]string{"file_path": filepath.Join(root, "add.go"), "content": fixed}))
		case len(results) == 4 && wrote && !strings.HasPrefix(writeResult, "Tool execution failed:"):
			return scriptedBlocks(call("toolu_fixture_bash", "Bash", map[string]string{"command": "go test ./...", "description": "Run the fixture Go tests"}))
		case len(results) == 5 && strings.Contains(results["toolu_fixture_bash"], "example.test/fixture") &&
			!strings.HasPrefix(results["toolu_fixture_bash"], "Tool execution failed:"):
			return scriptedBlocks(call("toolu_fixture_mcp", mcpTool, map[string]string{}))
		case len(results) == 6 && strings.Contains(results["toolu_fixture_mcp"], "MCP_WORKSPACE_VERIFIED"):
			return scriptedBlocks(block{Type: "text", Text: "GATEWAY_FIXTURE_COMPLETE"})
		default:
			return nil, fmt.Errorf("unexpected fixture tool result sequence")
		}
	}

	host := listener.Addr().String()
	s, err := NewWithProvider(host, fixtureBootstrapKey, 30*time.Second, provider)
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + host
	cookie := fixtureAdminCookie(t, s)
	keyResponse := form(t, s, "/admin/keys", cookie, url.Values{"action": {"create"}}, base).Body.String()
	_, tail, ok := strings.Cut(keyResponse, "gw_")
	if !ok || len(tail) < 64 {
		t.Fatal("fixture key was not issued")
	}
	key := "gw_" + tail[:64]
	handler := s.Handler()
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/messages") {
			body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
			if err != nil {
				w.WriteHeader(400)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			var fields map[string]json.RawMessage
			_ = json.Unmarshal(body, &fields)
			keys := make([]string, 0, len(fields))
			for name := range fields {
				keys = append(keys, name)
			}
			slices.Sort(keys)
			observe("%s %s fields=%v stream=%s", r.Method, r.URL.Path, keys, fields["stream"])
		} else {
			observe("%s %s", r.Method, r.URL.Path)
		}
		if hints := requestHints(r.Header); hints.Class == "compaction" && hints.Compaction == "manual" {
			r = r.WithContext(context.WithValue(r.Context(), compactionFixtureKey{}, true))
		}
		handler.ServeHTTP(w, r)
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	run := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = root
		for _, name := range []string{"PATH", "SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT", "LANG", "GOROOT", "GOCACHE"} {
			if value, ok := os.LookupEnv(name); ok {
				cmd.Env = append(cmd.Env, name+"="+value)
			}
		}
		cmd.Env = append(cmd.Env, "USERPROFILE="+configDir, "APPDATA="+configDir, "LOCALAPPDATA="+configDir,
			"TMP="+configDir, "TEMP="+configDir, "TMPDIR="+configDir, "CLAUDE_CONFIG_DIR="+configDir,
			"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS=1",
			"MAX_THINKING_TOKENS=0", "ENABLE_TOOL_SEARCH=false",
			"ANTHROPIC_BASE_URL="+base, "ANTHROPIC_AUTH_TOKEN="+key, "ANTHROPIC_MODEL="+fixtureModel,
			"ANTHROPIC_CUSTOM_MODEL_OPTION="+fixtureModel, "CLAUDE_CODE_MAX_CONTEXT_TOKENS=100000",
			"CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY=1", "CLAUDE_CODE_GATEWAY_HINT_HEADERS=1",
			"CLAUDE_CODE_SUBAGENT_MODEL="+fixtureModel, "CLAUDE_CODE_SUBAGENT_MODEL_FORCE=1",
			"CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1")
		if bash := os.Getenv("GATEWAY_CLAUDE_BASH"); bash != "" {
			cmd.Env = append(cmd.Env, "CLAUDE_CODE_GIT_BASH_PATH="+bash)
		}
		return cmd.CombinedOutput()
	}
	version, err := run("--version")
	if err != nil || !bytes.Contains(version, []byte("Claude Code")) {
		t.Fatalf("Claude Code version check: %v", err)
	}
	t.Logf("%s using a loopback fixture provider", bytes.TrimSpace(version))
	output, err := run("--print", "--model", fixtureModel, "--setting-sources", "", "--strict-mcp-config", "--mcp-config", mcpConfig,
		"--permission-mode", "default", "--max-turns", "8", "--output-format", "json",
		"--tools", "Read,Write,Bash", "--allowedTools", "Read", "Write", "Bash(go test ./...)", mcpTool,
		"--", "Fix the failing sum function, run Go tests, then report the result.")
	if err != nil || !bytes.Contains(output, []byte("GATEWAY_FIXTURE_COMPLETE")) {
		t.Fatalf("Claude Code did not finish the fixture: %v: %s", err, strings.ReplaceAll(string(output), key, "[redacted]"))
	}
	var result struct {
		SessionID string `json:"session_id"`
		Result    string `json:"result"`
		IsError   bool   `json:"is_error"`
	}
	for _, line := range bytes.Split(output, []byte("\n")) {
		if json.Unmarshal(line, &result) == nil && result.SessionID != "" {
			break
		}
	}
	if result.SessionID == "" || result.Result != "GATEWAY_FIXTURE_COMPLETE" || result.IsError {
		t.Fatal("Claude Code did not report a completed native session")
	}
	resumed, err := run("--print", "--model", fixtureModel, "--setting-sources", "", "--strict-mcp-config", "--mcp-config", mcpConfig,
		"--permission-mode", "default", "--max-turns", "2", "--output-format", "json", "--resume", result.SessionID,
		"--", "GATEWAY_FIXTURE_RESUME_REQUEST")
	if err != nil || !bytes.Contains(resumed, []byte("GATEWAY_FIXTURE_RESUMED")) {
		t.Fatalf("Claude Code did not resume the fixture: %v: %s", err, strings.ReplaceAll(string(resumed), key, "[redacted]"))
	}
	agentResult, err := run("--print", "--model", fixtureModel, "--setting-sources", "", "--strict-mcp-config", "--mcp-config", mcpConfig,
		"--no-session-persistence", "--permission-mode", "default", "--max-turns", "5", "--output-format", "json",
		"--tools", "Agent,Read", "--allowedTools", "Agent", "Read", "--", "GATEWAY_FIXTURE_AGENT_REQUEST")
	if err != nil || !bytes.Contains(agentResult, []byte("GATEWAY_FIXTURE_AGENT_COMPLETE")) {
		t.Fatalf("Claude Code did not complete the foreground subagent fixture: %v: %s", err, strings.ReplaceAll(string(agentResult), key, "[redacted]"))
	}
	compactResult, err := run("--print", "--model", fixtureModel, "--setting-sources", "", "--strict-mcp-config", "--mcp-config", mcpConfig,
		"--permission-mode", "default", "--output-format", "json", "--resume", result.SessionID, "--", "/compact")
	if err != nil || !compacted.Load() {
		t.Fatalf("Claude Code did not request native compaction: %v: %s", err, strings.ReplaceAll(string(compactResult), key, "[redacted]"))
	}
	afterCompact, err := run("--print", "--model", fixtureModel, "--setting-sources", "", "--strict-mcp-config", "--mcp-config", mcpConfig,
		"--permission-mode", "default", "--max-turns", "2", "--output-format", "json", "--resume", result.SessionID,
		"--", "GATEWAY_FIXTURE_POST_COMPACT_REQUEST")
	if err != nil || !bytes.Contains(afterCompact, []byte("GATEWAY_FIXTURE_AFTER_COMPACT")) {
		t.Fatalf("Claude Code did not carry forward the fixture compaction: %v: %s", err, strings.ReplaceAll(string(afterCompact), key, "[redacted]"))
	}
	saved, err := os.ReadFile(filepath.Join(root, "add.go"))
	if err != nil || string(saved) != fixed {
		t.Fatal("Claude Code did not write the correct source")
	}
	after := exec.CommandContext(ctx, "go", "test", "./...")
	after.Dir = root
	if output, err := after.CombinedOutput(); err != nil {
		t.Fatalf("the corrected Go project did not pass: %v %s", err, output)
	}
}

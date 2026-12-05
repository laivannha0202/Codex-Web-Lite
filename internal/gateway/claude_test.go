package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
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

func scriptedBlocks(content ...block) func(context.Context, func(InferenceEvent) error) error {
	return func(_ context.Context, emit func(InferenceEvent) error) error {
		reason := "end_turn"
		for _, b := range content {
			start := block{Type: b.Type, ID: b.ID, Name: b.Name}
			kind, delta := TextDelta, b.Text
			if b.Type == "tool_use" {
				reason, kind, delta = "tool_use", ToolInputDelta, string(b.Input)
			}
			middle := len(delta) / 2
			for _, e := range []InferenceEvent{{Kind: BlockStart, Block: start}, {Kind: kind, Delta: delta[:middle]}, {Kind: kind, Delta: delta[middle:]}, {Kind: BlockStop}} {
				if err := emit(e); err != nil {
					return err
				}
			}
		}
		return emit(InferenceEvent{Kind: InferenceStop, StopReason: reason})
	}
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
	provider := fixtureProvider{open: func(req InferenceRequest) func(context.Context, func(InferenceEvent) error) error {
		results := map[string]block{}
		for _, message := range req.Messages {
			for _, b := range message.Content {
				if b.Type == "tool_result" {
					results[b.ToolUseID] = b
				}
			}
		}
		observe("version=%s beta=%s model=%s system=%d tools=%d max_tokens=%d results=%d",
			req.AnthropicVersion, req.AnthropicBeta, req.Model, len(req.System), len(req.Tools), req.MaxTokens, len(results))
		for _, id := range []string{"toolu_fixture_write", "toolu_fixture_bash"} {
			if result := results[id]; result.IsError {
				observe("fixture tool %s error: %.280s", id, result.Content)
			}
		}
		if !req.hasTool("Read") || !req.hasTool("Write") || !req.hasTool("Bash") {
			return scriptedBlocks(block{Type: "text", Text: "Fixture connection probe OK."})
		}
		switch {
		case len(results) == 0:
			return scriptedBlocks(block{Type: "text", Text: "I’ll inspect the two fixture files."},
				call("toolu_fixture_read_source", "Read", map[string]string{"file_path": filepath.Join(root, "add.go")}),
				call("toolu_fixture_read_test", "Read", map[string]string{"file_path": filepath.Join(root, "add_test.go")}))
		case len(results) == 2 && strings.Contains(string(results["toolu_fixture_read_source"].Content), "return a - b") &&
			strings.Contains(string(results["toolu_fixture_read_test"].Content), "TestAdd"):
			return scriptedBlocks(call("toolu_fixture_write", "Write", map[string]string{"file_path": filepath.Join(root, "add.go"), "content": fixed}))
		case len(results) == 3 && results["toolu_fixture_write"].Type == "tool_result" && !results["toolu_fixture_write"].IsError:
			return scriptedBlocks(call("toolu_fixture_bash", "Bash", map[string]string{"command": "go test ./...", "description": "Run the fixture Go tests"}))
		case len(results) == 4 && !results["toolu_fixture_bash"].IsError &&
			strings.Contains(string(results["toolu_fixture_bash"].Content), "example.test/fixture"):
			return scriptedBlocks(block{Type: "text", Text: "GATEWAY_FIXTURE_COMPLETE"})
		default:
			return func(context.Context, func(InferenceEvent) error) error {
				return fmt.Errorf("unexpected tool result sequence")
			}
		}
	}}

	host := listener.Addr().String()
	s, err := NewWithProvider(host, fixturePassword, 30*time.Second, provider)
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + host
	cookie := form(t, s, "/admin/login", nil, url.Values{"password": {fixturePassword}}, base).Result().Cookies()[0]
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
			"CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY=1")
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
	output, err := run("--print", "--model", fixtureModel, "--setting-sources", "", "--strict-mcp-config",
		"--no-session-persistence", "--permission-mode", "default", "--max-turns", "8", "--output-format", "json",
		"--tools", "Read,Write,Bash", "--allowedTools", "Read", "Write", "Bash(go test ./...)",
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

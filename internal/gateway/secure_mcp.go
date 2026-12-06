package gateway

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
	"github.com/laivannha0202/codex-web-lite/internal/proc"
)

const (
	fixtureFile = "secure-tunnel-check.txt"
	fixtureTTL  = 30 * time.Minute
)

var liveTools = []string{"workspace_status", "list_files", "read_file", "search_files", "git_status",
	"write_file", "create_file", "apply_patch", "run_command", "run_build", "run_tests"}

type tunnelFixture struct {
	turn      *manualTurn
	root      harnessWorkspace
	path      string
	challenge string
	cancel    context.CancelFunc
	git       bool
	calls     sync.WaitGroup // Add under secureTunnel.mu while the fixture is active.

	// Guarded by secureTunnel.mu.
	hits      map[string]time.Time
	confirmed map[string]time.Time
}

func (f *tunnelFixture) active() bool {
	return f.turn.task.toolsCtx.Err() == nil
}

func (f *tunnelFixture) close() {
	f.cancel()
	f.turn.Close()
	f.calls.Wait()
	_ = f.root.root.Close()
	_ = os.RemoveAll(f.path)
}

type tunnelIngress struct{}

type tunnelTurnSource struct {
	secure *secureTunnel
	run    *secureTunnelRun
	base   *readHarness
}

func (src tunnelTurnSource) source(handle string) *readHarness {
	src.secure.mu.Lock()
	defer src.secure.mu.Unlock()
	if src.run.ctx.Err() != nil {
		return nil
	}
	if f := src.run.fixture; f != nil && equalSecret(f.turn.task.capability, handle) {
		if !f.active() {
			return nil
		}
		return &readHarness{provider: f.turn.provider, workspace: f.root.root}
	}
	if src.base != nil && src.base.provider.Capabilities().GatewayHarness {
		return src.base
	}
	return nil
}

func (src tunnelTurnSource) Bind(ctx context.Context, handle string) (mcpserver.Turn, bool) {
	if h := src.source(handle); h != nil {
		turn, ok := h.Bind(ctx, handle)
		if ok {
			// Disconnect terminates requests even if the manual handoff remains open.
			return turn, src.run.ctx.Err() == nil
		}
	}
	return mcpserver.Turn{}, false
}

func (src tunnelTurnSource) TaskPrompt(handle string) (string, error) {
	if h := src.source(handle); h != nil {
		return h.TaskPrompt(handle)
	}
	return "", errors.New("turn is unavailable")
}

func (src tunnelTurnSource) Deliver(ctx context.Context, handle, text string) error {
	if h := src.source(handle); h != nil {
		if h != src.base {
			return errors.New("the tunnel check has no waiting coding client")
		}
		return h.Deliver(ctx, handle, text)
	}
	return errors.New("turn is unavailable")
}

func equalSecret(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (c *secureTunnel) secureMCPHandler(run *secureTunnelRun, runner *proc.AppContainer, host, local, remote string) http.Handler {
	src := tunnelTurnSource{secure: c, run: run}
	if p := c.server.manual; p != nil {
		src.base = &readHarness{provider: p}
	}
	peer := mcpserver.NewConnServer(src, c.approvals, "", mcpserver.Trust{LocalApprovalOnly: true, CreateFileTool: true})
	peer.AddReceivingMiddleware(c.server.observeTools(src, true))
	peer.AddReceivingMiddleware(trackWorkspaceCalls(src.source))
	var anyExec, anyGo bool
	if runner != nil {
		anyExec, anyGo = true, runner.SupportsGo()
	}
	c.server.mu.Lock()
	for _, scope := range c.server.harnessRoots {
		if scope.runner != nil {
			anyExec, anyGo = true, anyGo || scope.runner.SupportsGo()
		}
	}
	c.server.mu.Unlock()
	if !anyExec {
		peer.RemoveTools("run_command")
	}
	if !anyGo {
		peer.RemoveTools("run_build", "run_tests")
	}
	peer.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			remote, _ := ctx.Value(tunnelIngress{}).(bool)
			if method == "tools/call" && !remote {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "Discovery access only."}}}, nil
			}
			var fixture *tunnelFixture
			var args fixtureCallArgs
			call, _ := req.(*mcp.CallToolRequest)
			if remote && call != nil && call.Params != nil && json.Unmarshal(call.Params.Arguments, &args) == nil {
				c.mu.Lock()
				if f := run.fixture; f != nil && f.active() && equalSecret(f.turn.task.capability, args.Turn) {
					fixture = f
					fixture.calls.Add(1)
				}
				c.mu.Unlock()
			}
			if fixture != nil {
				defer fixture.calls.Done()
			}
			result, err := next(ctx, method, req)
			if remote && err == nil && result != nil {
				if catalog, ok := result.(*mcp.ListToolsResult); ok && len(catalog.Tools) != 0 {
					c.mu.Lock()
					if run.discovery.IsZero() {
						c.addLogLocked("Gateway đã trả catalog MCP qua tunnel.")
					}
					run.discovery = time.Now()
					c.mu.Unlock()
				}
				if fixture != nil {
					if reply, ok := result.(*mcp.CallToolResult); ok && !reply.IsError {
						c.recordTunnelCall(run, fixture, call.Params.Name, args, reply)
					}
				}
			}
			return result, err
		}
	})
	stream := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return peer },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	slots := make(chan struct{}, 8)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host || r.URL.Path != "/mcp" || r.URL.RawQuery != "" || r.Header.Get("Origin") != "" {
			http.NotFound(w, r)
			return
		}
		auth := r.Header.Values("Authorization")
		if len(auth) != 1 {
			http.Error(w, "MCP bearer required", http.StatusUnauthorized)
			return
		}
		value, bearer := strings.CutPrefix(auth[0], "Bearer ")
		viaTunnel := equalSecret(remote, value)
		if !bearer || (!viaTunnel && !equalSecret(local, value)) {
			http.Error(w, "MCP bearer required", http.StatusUnauthorized)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "MCP busy", http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		stop := context.AfterFunc(run.ctx, cancel)
		defer stop()
		stream.ServeHTTP(w, r.WithContext(context.WithValue(ctx, tunnelIngress{}, viaTunnel)))
	})
}

type fixtureCallArgs struct {
	Turn  string          `json:"turn"`
	Path  json.RawMessage `json:"path"`
	Apply json.RawMessage `json:"apply"`
}

func (c *secureTunnel) recordTunnelCall(run *secureTunnelRun, f *tunnelFixture, name string, args fixtureCallArgs, reply *mcp.CallToolResult) {
	switch name {
	case "run_command", "run_build", "run_tests":
		data, _ := json.Marshal(reply.StructuredContent)
		var output struct {
			ExitCode *int `json:"exit_code"`
		}
		if json.Unmarshal(data, &output) != nil || output.ExitCode == nil || *output.ExitCode != 0 {
			return
		}
	case "read_file":
		var path string
		if json.Unmarshal(args.Path, &path) != nil || path != fixtureFile {
			return
		}
	case "apply_patch":
		if string(args.Apply) != "true" {
			return
		}
	case "workspace_status", "list_files", "search_files", "git_status", "write_file", "create_file":
	default:
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if run.fixture != f || !f.active() {
		return
	}
	if name == "read_file" {
		var matched bool
		for _, content := range reply.Content {
			if text, ok := content.(*mcp.TextContent); ok && equalSecret(strings.TrimSpace(text.Text), f.challenge) {
				matched = true
				break
			}
		}
		if !matched {
			return
		}
		run.fixtureRead = true
	}
	if f.hits[name].IsZero() {
		f.hits[name] = time.Now()
		c.addLogLocked("MCP qua tunnel trả kết quả thành công · " + name)
	}
}

func (c *secureTunnel) newFixture(run *secureTunnelRun, runner *proc.AppContainer, mode string) (*tunnelFixture, error) {
	dir, err := os.MkdirTemp(filepath.Dir(c.dir), "cwl-mcp-fixture-")
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(dir)
		}
	}()
	if err := config.EnsurePrivateDir(dir); err != nil {
		return nil, err
	}
	marker := token()
	files := map[string]string{
		fixtureFile:        marker + "\n",
		"patch-target.txt": "before\n",
		"go.mod":           "module example.com/mcpfixture\n\ngo 1.25.0\n",
		"main.go":          "package main\n\nfunc main() {}\n",
		"main_test.go":     "package main\n\nimport \"testing\"\n\nfunc TestFixture(t *testing.T) {}\n",
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			return nil, err
		}
	}
	gitCtx, cancelGit := context.WithTimeout(run.ctx, 5*time.Second)
	defer cancelGit()
	cmd := exec.CommandContext(gitCtx, "git", "init", "--quiet", "--template=", dir)
	cmd.Env = append(proc.ChildEnv(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	gitOK := cmd.Run() == nil
	entry, err := openHarnessRoot(HarnessRoot{Path: dir, Write: true}, c.dir, c.server.harnessRoots)
	if err != nil {
		return nil, err
	}
	entry.runner = runner
	entry = (executionGrant{Mode: mode, Write: true, Exec: runner != nil}).apply(entry)
	provider := &manualProvider{tasks: make(map[string]*task), fullHarness: true, defaultWorkspace: entry}
	ctx, cancel := context.WithTimeout(run.ctx, fixtureTTL)
	turn, err := provider.Open(ctx, InferenceRequest{Model: Route})
	if err != nil {
		cancel()
		_ = entry.root.Close()
		return nil, err
	}
	keep = true
	return &tunnelFixture{turn: turn.(*manualTurn), root: entry, path: dir, challenge: marker, cancel: cancel, git: gitOK,
		hits: make(map[string]time.Time), confirmed: make(map[string]time.Time)}, nil
}

func (f *tunnelFixture) prompt(plugin string) string {
	return "Trong plugin " + plugin + ", dùng MCP read_file với path=" + fixtureFile +
		" và turn=" + f.turn.task.capability +
		". Hãy trả lại chính xác dòng trong file để tôi đối chiếu. Chờ tôi yêu cầu trước khi gọi công cụ khác."
}

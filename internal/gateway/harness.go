package gateway

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/approval"
	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
	"github.com/laivannha0202/codex-web-lite/internal/proc"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

type readHarness struct {
	provider  *manualProvider
	workspace *workspace.Workspace
}

const defaultHarnessWorkspace = "default"

type harnessWorkspace struct {
	root   *workspace.Workspace
	scope  string
	write  bool
	runner *proc.AppContainer
	mode   string
}

// HarnessRoot is a directory and its operator-selected write policy.
type HarnessRoot struct {
	Path  string
	Write bool
	Exec  bool
}

type harnessWorkspaceKey struct{}

type taskInput struct {
	Turn string `json:"turn" jsonschema:"the capability in the administrator's handoff prompt"`
}

type readInput struct {
	Turn string `json:"turn"`
	Path string `json:"path" jsonschema:"UTF-8 file path relative to the configured workspace"`
}

type deliverInput struct {
	Turn string `json:"turn"`
	Text string `json:"text"`
}

// EnableReadHarness selects Gateway-owned file reads in place of client tools.
// The workspace and independent MCP credential are supplied by the operator.
func (s *Server) EnableReadHarness(root, credential string) (func() error, error) {
	return s.enableHarness(HarnessRoot{Path: root}, credential, false, nil, nil)
}

// EnableWorkspaceHarness reuses the turn-bound MCP catalog. The operator can
// opt into writes and approves each mutation from the authenticated Dashboard.
func (s *Server) EnableWorkspaceHarness(root, credential string, write bool) (func() error, error) {
	return s.EnableNamedWorkspaceHarness(root, credential, write, nil)
}

// EnableNamedWorkspaceHarness admits a default root and additional roots.
// Additional roots are selected through local API keys issued in Web Admin.
func (s *Server) EnableNamedWorkspaceHarness(root, credential string, write bool, named map[string]HarnessRoot) (func() error, error) {
	return s.EnableWorkspaceHarnessWithCommands(HarnessRoot{Path: root, Write: write}, credential, named, nil)
}

// EnableWorkspaceHarnessWithCommands admits the same turn-bound roots and
// optionally gives selected roots a fail-closed native runner.
func (s *Server) EnableWorkspaceHarnessWithCommands(root HarnessRoot, credential string, named map[string]HarnessRoot, runner *proc.AppContainer) (func() error, error) {
	return s.enableHarness(root, credential, true, named, runner)
}

func (s *Server) enableHarness(root HarnessRoot, credential string, full bool, named map[string]HarnessRoot, runner *proc.AppContainer) (func() error, error) {
	if s.manual == nil || s.harness != nil || len(credential) < 32 || len(credential) > 1024 {
		return nil, errors.New("Gateway harness requires manual handoff and an independent MCP credential of 32–1024 bytes")
	}
	roots, err := s.openHarnessRoots(root, named, runner)
	if err != nil {
		return nil, err
	}
	w := roots[defaultHarnessWorkspace].root
	harness := &readHarness{provider: s.manual, workspace: w}
	var peer *mcp.Server
	if full {
		var anyWrite, anyExec bool
		for _, scope := range roots {
			anyWrite = anyWrite || scope.write
			anyExec = anyExec || scope.runner != nil
		}
		if anyWrite || anyExec {
			s.harnessApprovals = approval.NewSilent()
		}
		peer = mcpserver.NewConnServer(harness, s.harnessApprovals, "", mcpserver.Trust{LocalApprovalOnly: true, CreateFileTool: anyWrite})
		peer.AddReceivingMiddleware(s.observeTools(harness, false))
		peer.AddReceivingMiddleware(trackWorkspaceCalls(func(string) *readHarness { return harness }))
		if !anyExec {
			peer.RemoveTools("run_command", "run_build", "run_tests")
		} else if !runner.SupportsGo() {
			peer.RemoveTools("run_build", "run_tests")
		}
		if !anyWrite {
			peer.RemoveTools("write_file", "apply_patch")
		}
	} else {
		peer = harness.server()
	}
	stream := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return peer },
		&mcp.StreamableHTTPOptions{Stateless: true})
	expected := sha256.Sum256([]byte(credential))
	slots := make(chan struct{}, 8)
	s.harness = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		value, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		actual := sha256.Sum256([]byte(value))
		if len(r.Header.Values("Authorization")) != 1 || !ok || subtle.ConstantTimeCompare(actual[:], expected[:]) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="gateway-mcp"`)
			http.Error(w, "Gateway MCP credential required", http.StatusUnauthorized)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "Gateway harness is busy", http.StatusTooManyRequests)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		stream.ServeHTTP(w, r)
	})
	s.manual.readHarness, s.manual.fullHarness = !full, full
	if full {
		s.harnessRoots = roots
		s.manual.defaultWorkspace = roots[defaultHarnessWorkspace]
	}
	return func() error {
		if s.harnessApprovals != nil {
			s.harnessApprovals.Close()
		}
		return closeHarnessRoots(roots)
	}, nil
}

func (s *Server) openHarnessRoots(root HarnessRoot, named map[string]HarnessRoot, runner *proc.AppContainer) (map[string]harnessWorkspace, error) {
	if len(named) > 7 {
		return nil, errors.New("Gateway harness supports up to eight workspace roots")
	}
	paths := map[string]HarnessRoot{defaultHarnessWorkspace: root}
	for name, entry := range named {
		if name == defaultHarnessWorkspace || !config.ValidName(name) || !filepath.IsAbs(entry.Path) {
			return nil, errors.New("invalid named workspace; use a unique name and an absolute directory")
		}
		paths[name] = entry
	}
	var data string
	if s.statePath != "" {
		var err error
		data, err = filepath.EvalSymlinks(filepath.Dir(s.statePath))
		if err != nil {
			return nil, err
		}
	}
	roots := make(map[string]harnessWorkspace, len(paths))
	for name, config := range paths {
		if config.Exec && runner == nil {
			return nil, errors.Join(errors.New("workspace commands require a Windows AppContainer runner"), closeHarnessRoots(roots))
		}
		entry, err := openHarnessRoot(config, data, roots)
		if err != nil {
			return nil, errors.Join(err, closeHarnessRoots(roots))
		}
		if config.Exec {
			entry.runner = runner
		}
		roots[name] = entry
	}
	return roots, nil
}

func openHarnessRoot(config HarnessRoot, data string, existing map[string]harnessWorkspace) (harnessWorkspace, error) {
	abs, err := filepath.Abs(config.Path)
	if err != nil {
		return harnessWorkspace{}, err
	}
	root, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return harnessWorkspace{}, err
	}
	if data != "" && (within(root, data) || within(data, root)) {
		return harnessWorkspace{}, errors.New("Gateway data directory must stay separate from the harness workspace")
	}
	for _, entry := range existing {
		if within(entry.root.Root, root) || within(root, entry.root.Root) {
			return harnessWorkspace{}, errors.New("Gateway harness workspace roots must not overlap")
		}
	}
	w, err := workspace.Open(root, workspace.Policy{})
	if err != nil {
		return harnessWorkspace{}, err
	}
	scope := sha256.Sum256([]byte(w.Root))
	return harnessWorkspace{root: w, scope: hex.EncodeToString(scope[:]), write: config.Write}, nil
}

func closeHarnessRoots(roots map[string]harnessWorkspace) error {
	var err error
	for _, entry := range roots {
		err = errors.Join(err, entry.root.Close())
	}
	return err
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (h *readHarness) lookup(ctx context.Context, handle string) (*task, error) {
	if handle == "" || ctx.Err() != nil {
		return nil, errors.New("task capability is missing or cancelled")
	}
	h.provider.mu.Lock()
	defer h.provider.mu.Unlock()
	if t := h.provider.activeTaskLocked(handle); t != nil {
		return t, nil
	}
	return nil, errors.New("task capability expired or was not issued to this task")
}

func trackWorkspaceCalls(source func(string) *readHarness) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			call, ok := req.(*mcp.CallToolRequest)
			if method == "tools/call" && ok && call.Params != nil {
				switch call.Params.Name {
				case "task_context", "task_deliver", "connector_status":
				default:
					var in taskInput
					if json.Unmarshal(call.Params.Arguments, &in) == nil && in.Turn != "" {
						if h := source(in.Turn); h != nil {
							finish := h.beginWorkspaceCall(in.Turn)
							defer finish()
						}
					}
				}
			}
			return next(ctx, method, req)
		}
	}
}

func (h *readHarness) beginWorkspaceCall(handle string) func() {
	p := h.provider
	p.mu.Lock()
	defer p.mu.Unlock()
	t := p.activeTaskLocked(handle)
	if t == nil {
		return func() {}
	}
	t.toolCalls++
	return func() {
		p.mu.Lock()
		t.toolCalls--
		p.mu.Unlock()
	}
}

func (h *readHarness) Bind(ctx context.Context, handle string) (mcpserver.Turn, bool) {
	t, err := h.lookup(ctx, handle)
	if err != nil || t.workspace.root == nil {
		return mcpserver.Turn{}, false
	}
	return mcpserver.Turn{
		Handle: handle, Task: t.ID, Root: t.workspace.root.Root, Context: t.toolsCtx,
		Trusted:              t.workspace.mode == config.PolicyAutonomous,
		WorkspaceRevision:    t.revision.Load(),
		RecordWorkspaceWrite: func() { t.revision.Add(1) },
		Policy:               workspace.Policy{Write: t.workspace.write, Exec: t.workspace.runner != nil, AppContainer: t.workspace.runner}, OpenWorkspace: t.workspace.root.OpenSession,
		ClaimMutation: func(digest string) (func(bool), bool) {
			h.provider.mu.Lock()
			defer h.provider.mu.Unlock()
			_, replay := t.mutations[digest]
			if h.provider.tasks[t.ID] != t || t.context.Err() != nil || replay || len(t.mutations) >= 128 {
				return nil, false
			}
			t.mutations[digest] = struct{}{}
			return func(accepted bool) {
				if !accepted {
					h.provider.mu.Lock()
					delete(t.mutations, digest)
					h.provider.mu.Unlock()
				}
			}, true
		},
	}, true
}

func (h *readHarness) TaskPrompt(handle string) (string, error) {
	t, err := h.lookup(context.Background(), handle)
	if err != nil {
		return "", err
	}
	return t.input, nil
}

func (h *readHarness) Deliver(ctx context.Context, handle, text string) error {
	return h.provider.deliver(ctx, handle, text)
}

func (h *readHarness) server() *mcp.Server {
	peer := mcp.NewServer(&mcp.Implementation{Name: "gpt-web-gateway-read-harness", Version: "2"}, nil)
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true}
	mcp.AddTool(peer, &mcp.Tool{Name: "task_context", Annotations: readonly},
		func(ctx context.Context, _ *mcp.CallToolRequest, p taskInput) (*mcp.CallToolResult, any, error) {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			prompt, err := h.TaskPrompt(p.Turn)
			if err != nil {
				return nil, nil, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: prompt}}}, nil, nil
		})
	mcp.AddTool(peer, &mcp.Tool{Name: "read_file", Annotations: readonly},
		func(ctx context.Context, _ *mcp.CallToolRequest, p readInput) (*mcp.CallToolResult, workspace.ReadFileResult, error) {
			if _, err := h.lookup(ctx, p.Turn); err != nil {
				return nil, workspace.ReadFileResult{}, err
			}
			data, err := h.workspace.ReadFile(p.Path, 0, 0)
			if err != nil {
				return nil, workspace.ReadFileResult{}, err
			}
			if _, err := h.lookup(ctx, p.Turn); err != nil {
				return nil, workspace.ReadFileResult{}, err
			}
			return nil, data, nil
		})
	mcp.AddTool(peer, &mcp.Tool{Name: "task_deliver"},
		func(ctx context.Context, _ *mcp.CallToolRequest, p deliverInput) (*mcp.CallToolResult, any, error) {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
			if err := h.Deliver(ctx, p.Turn, p.Text); err != nil {
				return nil, nil, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Final answer accepted by the bridge."}}}, nil, nil
		})
	return peer
}

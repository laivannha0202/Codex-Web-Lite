package gateway

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

type readHarness struct {
	provider  *manualProvider
	workspace *workspace.Workspace
}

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
	if s.manual == nil || len(credential) < 32 || len(credential) > 1024 {
		return nil, errors.New("Gateway read harness requires manual handoff and an independent MCP credential of 32–1024 bytes")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	if s.statePath != "" {
		data, err := filepath.EvalSymlinks(filepath.Dir(s.statePath))
		if err != nil {
			return nil, err
		}
		if within(root, data) || within(data, root) {
			return nil, errors.New("Gateway data directory must stay separate from the read harness workspace")
		}
	}
	w, err := workspace.Open(root, workspace.Policy{})
	if err != nil {
		return nil, err
	}
	harness := &readHarness{provider: s.manual, workspace: w}
	peer := harness.server()
	stream := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return peer },
		&mcp.StreamableHTTPOptions{Stateless: true})
	expected := sha256.Sum256([]byte(credential))
	slots := make(chan struct{}, 8)
	s.harness = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		value, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		actual := sha256.Sum256([]byte(value))
		if !ok || subtle.ConstantTimeCompare(actual[:], expected[:]) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="gateway-mcp"`)
			http.Error(w, "Gateway MCP credential required", http.StatusUnauthorized)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "Gateway read harness is busy", http.StatusTooManyRequests)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		stream.ServeHTTP(w, r)
	})
	s.manual.readHarness = true
	return w.Close, nil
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
	for _, t := range h.provider.tasks {
		if t.capability == handle && t.context.Err() == nil {
			return t, nil
		}
	}
	return nil, errors.New("task capability expired or was not issued to this task")
}

func (h *readHarness) server() *mcp.Server {
	peer := mcp.NewServer(&mcp.Implementation{Name: "gpt-web-gateway-read-harness", Version: "2"}, nil)
	readonly := &mcp.ToolAnnotations{ReadOnlyHint: true}
	mcp.AddTool(peer, &mcp.Tool{Name: "task_context", Annotations: readonly},
		func(ctx context.Context, _ *mcp.CallToolRequest, p taskInput) (*mcp.CallToolResult, any, error) {
			t, err := h.lookup(ctx, p.Turn)
			if err != nil {
				return nil, nil, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: t.input}}}, nil, nil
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
			t, err := h.lookup(ctx, p.Turn)
			if err != nil {
				return nil, nil, err
			}
			if len(p.Text) > maxBody || strings.TrimSpace(p.Text) == "" {
				return nil, nil, errors.New("expected a bounded text reply")
			}
			if !h.provider.complete(t, handoffResult{blocks: []block{{Type: "text", Text: p.Text}}}) {
				return nil, nil, errors.New("task already ended")
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Delivered to the waiting Gateway request."}}}, nil, nil
		})
	return peer
}

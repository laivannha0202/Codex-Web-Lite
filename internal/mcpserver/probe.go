package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// ToolInfo is the read-only tool summary the probe prints.
type ToolInfo struct {
	Name        string
	Description string
	ReadOnly    bool
	InvokeErr   string
	Output      string
}

// ErrToolNotFound is returned when a requested probe tool is not advertised.
var ErrToolNotFound = errors.New("tool not advertised")

// Probe connects a real MCP client to a fresh server over in-memory transports
// and returns the advertised tool list. It proves protocol conformance without
// a network listener, a ChatGPT account or any credential. When invoke is not
// empty, that tool is called once with empty arguments: discovery and actual
// invocation are reported separately because a host may allow the first and
// refuse the second.
func Probe(ctx context.Context, w *workspace.Workspace, version, invoke string) ([]ToolInfo, error) {
	srv := New(w, version, nil) // nil approvals: a probe can never grant a side effect
	c := mcp.NewClient(&mcp.Implementation{Name: "cwl-probe", Version: version}, &mcp.ClientOptions{
		// A probe that cannot answer a confirmation cannot approve anything, so
		// writes and commands stay refused unless the operator runs one by hand.
		ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return &mcp.ElicitResult{Action: "decline"}, nil
		},
	})
	t1, t2 := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, t1, nil)
	if err != nil {
		return nil, fmt.Errorf("probe: server connect: %w", err)
	}
	defer ss.Close()
	cs, err := c.Connect(ctx, t2, nil)
	if err != nil {
		return nil, fmt.Errorf("probe: client connect: %w", err)
	}
	defer cs.Close()

	var out []ToolInfo
	found := false
	for t, err := range cs.Tools(ctx, nil) {
		if err != nil {
			return nil, fmt.Errorf("probe: list tools: %w", err)
		}
		info := ToolInfo{Name: t.Name, Description: t.Description}
		if t.Annotations != nil {
			info.ReadOnly = t.Annotations.ReadOnlyHint
		}
		if invoke != "" && t.Name == invoke {
			found = true
			info.InvokeErr, info.Output = invokeOnce(ctx, cs, t.Name)
		}
		out = append(out, info)
	}
	if invoke != "" && !found {
		return out, fmt.Errorf("%w: %s", ErrToolNotFound, invoke)
	}
	return out, nil
}

func invokeOnce(ctx context.Context, cs *mcp.ClientSession, name string) (string, string) {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := cs.CallTool(cctx, &mcp.CallToolParams{Name: name, Arguments: map[string]any{}})
	if err != nil {
		return err.Error(), ""
	}
	var text string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text += tc.Text
		}
	}
	if res.IsError {
		return text, ""
	}
	if len(text) > 800 {
		text = text[:800] + "…"
	}
	return "", text
}

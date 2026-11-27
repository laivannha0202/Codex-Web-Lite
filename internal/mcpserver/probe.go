package mcpserver

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// ToolInfo is the read-only tool summary the probe prints.
type ToolInfo struct {
	Name        string
	Description string
	ReadOnly    bool
}

// Probe connects a real MCP client to a fresh server over in-memory transports
// and returns the advertised tool list. It proves protocol conformance without
// a network listener, a ChatGPT account or any credential.
func Probe(ctx context.Context, w *workspace.Workspace, version string) ([]ToolInfo, error) {
	srv := New(w, version)
	c := mcp.NewClient(&mcp.Implementation{Name: "cwl-probe", Version: version}, nil)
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
	for t, err := range cs.Tools(ctx, nil) {
		if err != nil {
			return nil, fmt.Errorf("probe: list tools: %w", err)
		}
		info := ToolInfo{Name: t.Name, Description: t.Description}
		if t.Annotations != nil {
			info.ReadOnly = t.Annotations.ReadOnlyHint
		}
		out = append(out, info)
	}
	return out, nil
}

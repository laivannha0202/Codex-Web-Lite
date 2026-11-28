package app

import (
	"context"
	"os"

	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// Tools lists the advertised MCP tool registry exactly as a host would see it:
// a real in-memory MCP session against a read-only workspace, so the page can
// never drift from the server. Nothing is invoked.
func (m *Manager) Tools(ctx context.Context) ([]mcpserver.ToolInfo, error) {
	m.mu.Lock()
	r := m.run
	m.mu.Unlock()
	if r != nil && r.ws != nil {
		return mcpserver.Probe(ctx, r.ws, m.opt.Version, "")
	}
	dir, err := os.MkdirTemp("", "cwl-tools-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	w, err := workspace.Open(dir, workspace.Policy{})
	if err != nil {
		return nil, err
	}
	defer w.Close()
	return mcpserver.Probe(ctx, w, m.opt.Version, "")
}

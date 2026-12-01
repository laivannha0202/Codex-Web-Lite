package app

import (
	"context"

	"github.com/laivannha0202/codex-web-lite/internal/events"
	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
)

// eventCaps adapts the MCP Events capability store to mcpserver's
// CapabilityResolver, so an authenticated event recipient can act on exactly
// the task its subscription was told about. mcpserver still re-checks the turn
// is live, so a cancelled or delivered task is refused regardless.
type eventCaps struct{ srv *events.Server }

func (e eventCaps) ResolveCapability(ctx context.Context, token string) (mcpserver.CapabilityGrant, bool) {
	g, ok := e.srv.ResolveCapability(ctx, token)
	if !ok {
		return mcpserver.CapabilityGrant{}, false
	}
	return mcpserver.CapabilityGrant{
		Turn: g.Turn, Task: g.Task, Workspace: g.Workspace, Policy: g.Policy,
		Subscriber: g.Subscriber, SubID: g.SubID, Owner: g.Owner,
		Write: g.Write, Exec: g.Exec, Trusted: g.Trusted,
	}, true
}

func (e eventCaps) RevokeCapability(token string) { e.srv.RevokeCapability(token) }

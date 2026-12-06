package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/approval"
	"github.com/laivannha0202/codex-web-lite/internal/security"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// sideEffect is one operation waiting for consent, as the tool described it.
type sideEffect struct {
	tool    string // MCP tool name
	action  string // human sentence: "write this file"
	target  string // exact path or command line
	preview string // diff, content excerpt or arguments
	bind    []any  // canonical arguments the consent is bound to
}

// confirm gets consent for one side effect over whichever channel this client
// supports, and returns a result to hand straight back when it is not granted.
//
//   - A client that advertises form elicitation gets the protocol's
//     multi-round-trip question: the first call answers "input required" and
//     the retry carries the answer.
//   - Any other client goes to the local operator console, which needs a human
//     at this machine. No console, no human, a deny, an expiry or a cancelled
//     call all mean "no": the action never runs unattended.
//
// The model cannot assert approval: its arguments are bound into the request
// identity, so an answered request cannot be replayed for other content.
func confirm(ctx context.Context, req *mcp.CallToolRequest, b *bindings, e sideEffect) (*mcp.CallToolResult, bool) {
	if b.trust.LocalApprovalOnly && !b.trust.Trusted {
		return awaitLocal(b, e, ctx)
	}
	// A trusted workspace runs its policy without asking: the operator already
	// authorized this root and these flags. The workspace layer applies the same
	// policy, so nothing here widens what a tool may touch.
	if b.trust.Trusted && (!commandTool(e.tool) || b.trust.Contained) {
		if err := isolationGate(b, e); err != nil {
			return denyResult(err)
		}
		return nil, true
	}
	if b.trust.LocalApprovalOnly {
		return denyResult(fmt.Errorf("%w: %s requires verified command isolation in autonomous mode", workspace.ErrDenied, e.action))
	}
	// "Manual approval" policy: the first call of a tool kind asks, and the
	// operator's yes then covers the rest of that kind in this run.
	if t := b.trust; t.Remembered != nil && t.Remembered(e.tool) {
		if err := isolationGate(b, e); err != nil {
			return denyResult(err)
		}
		return nil, true
	}
	if !elicitable(req) {
		return awaitLocal(b, e, ctx)
	}
	state := approval.Digest(e.bind...)
	if req.Params.InputResponses != nil {
		res, ok := req.Params.InputResponses[approvalKey].(*mcp.ElicitResult)
		if !ok || !stateMatches(state, req.Params.RequestState) {
			return denied(e.action + " (the answer did not match this operation)"), false
		}
		if v, _ := res.Content[approvalKey].(bool); res.Action != "accept" || !v {
			return declined(e.action), false
		}
		return nil, true
	}
	return &mcp.CallToolResult{
		RequestState: state,
		InputRequests: mcp.InputRequestMap{approvalKey: &mcp.ElicitParams{
			Message: security.Redact(fmt.Sprintf("Allow cwl to %s?\n\n%s", e.action, e.preview)),
			RequestedSchema: map[string]any{
				"type":     "object",
				"required": []string{approvalKey},
				"properties": map[string]any{
					approvalKey: map[string]any{"type": "boolean", "title": "Approve", "default": false},
				},
			},
		}},
	}, false
}

// stateMatches reports whether a retry answers the operation this call is
// performing. Empty or different state means the answer belongs elsewhere, and
// reusing it for other arguments is exactly the replay this refuses.
func stateMatches(want, got string) bool { return got != "" && got == want }

// pending reports the operations still waiting for a human, for the model's own
// status checks. It exposes no way to decide them.
func pending(b *bindings) []map[string]any {
	if b.approvals == nil {
		return nil
	}
	list := b.approvals.List()
	out := make([]map[string]any, 0, len(list))
	for _, r := range list {
		out = append(out, map[string]any{
			"id": r.ID, "tool": r.Tool, "risk": r.Risk,
			"target": r.Detail, "ttl_s": int64(r.TTL.Seconds()),
		})
	}
	return out
}

// riskOf classifies the effect the tool is about to have.
func riskOf(e sideEffect) string {
	switch e.tool {
	case "write_file", "create_file", "apply_patch":
		if strings.HasSuffix(e.target, "go.mod") || strings.HasSuffix(e.target, "go.sum") || strings.Contains(e.target, ".git") {
			return "high: build or repository configuration"
		}
		return "medium: workspace file write"
	case "run_command":
		return "high: arbitrary command execution"
	case "run_build", "run_tests":
		return "medium: project command execution"
	}
	return "medium: side effect"
}

// approvalWindow is how long one call waits for a human. It stays below the
// tunnel's request deadline, so a pending decision is never reported as a
// transport failure. It is a variable so tests can shorten the wait.
var approvalWindow = 100 * time.Second

// approvalPoll is how often a waiting call re-checks the decision.
var approvalPoll = 250 * time.Millisecond

// elicitable reports the capability the client declared at initialize. The
// client's claim only selects which consent channel to use; it never decides
// whether consent is needed.
func elicitable(req *mcp.CallToolRequest) bool {
	if req == nil || req.Session == nil {
		return false
	}
	p := req.Session.InitializeParams()
	return p != nil && p.Capabilities != nil && p.Capabilities.Elicitation != nil
}

// isolationGate refuses a command about to run with no human in the loop on a
// host whose sandbox still allows reads outside the workspace. A write-only
// confinement bounds where a process writes, not what it reads: this install's
// token and the operator's Codex credentials stay reachable, and nobody is
// there to see it. Unattended execution needs measured read isolation (MXC) and
// fails closed without it. An interactive approval is the other path, so this
// gate covers the two standing-consent branches.
func isolationGate(b *bindings, e sideEffect) error {
	if !commandTool(e.tool) || b.w == nil || b.w.Policy.AppContainer != nil || b.w.ReadIsolated() {
		return nil
	}
	return fmt.Errorf("%w: %s needs a sandbox that also refuses reads outside this workspace (MXC read isolation); this host has none, so it is refused here rather than run unattended", workspace.ErrDenied, e.action)
}

// awaitLocal submits the request to the operator console and blocks, bounded,
// until it is decided. Every failure path is a refusal.
func awaitLocal(b *bindings, e sideEffect, ctx context.Context) (*mcp.CallToolResult, bool) {
	if b.approvals == nil {
		return denyResult(fmt.Errorf("%w: %s needs your approval, but this client cannot ask for it and cwl was started without an approval terminal; restart cwl from an interactive terminal", workspace.ErrDenied, e.action))
	}
	id := approval.NewID()
	if err := b.approvals.Submit(approval.Request{
		ID: id, Tool: e.tool, Risk: riskOf(e), Workspace: b.w.Root,
		Detail: security.Redact(e.target), Preview: security.Redact(e.preview), TTL: approvalWindow,
	}); err != nil {
		return denyResult(fmt.Errorf("%w: approval unavailable: %v", workspace.ErrDenied, err))
	}
	approved := false
	defer func() {
		if !approved {
			b.approvals.Withdraw(id)
			return
		}
		// The standing answer is recorded only after the human said yes, so a
		// refusal is never remembered. A local flag, not a re-read of the
		// decision: the withdraw defer used to run first and poll the request it
		// had just removed, so "once per kind" never actually held.
		if b.trust.Remember != nil {
			b.trust.Remember(e.tool)
		}
	}()

	wake, stopWatch := b.approvals.Hub().Watch(id)
	defer stopWatch()
	deadline := time.NewTimer(approvalWindow)
	tick := time.NewTicker(approvalPoll)
	defer tick.Stop()
	for {
		switch b.approvals.Poll(id) {
		case approval.Approved:
			approved = true
			return nil, true
		case approval.Denied:
			return declined(e.action), false
		case approval.Expired:
			return denyResult(fmt.Errorf("%w: %s was not approved on this machine in time; it did not run", workspace.ErrDenied, e.action))
		case approval.Unknown:
			return denyResult(fmt.Errorf("%w: the approval for %s was withdrawn; it did not run", workspace.ErrDenied, e.action))
		}
		select {
		case <-ctx.Done():
			return denyResult(fmt.Errorf("%w: approval for %s was cancelled; it did not run", workspace.ErrDenied, e.action))
		case <-wake: // a dashboard or console decision landed; re-read it
		case <-deadline.C:
			return denyResult(fmt.Errorf("%w: %s was not approved on this machine in time; it did not run", workspace.ErrDenied, e.action))
		}
	}
}

// denyResult renders an approval refusal as the (result, granted) pair a tool
// handler returns. The reason already carries the policy sentinel, so it is
// printed once.
func denyResult(err error) (*mcp.CallToolResult, bool) {
	res, _, _ := toolResult(err)
	return res, false
}

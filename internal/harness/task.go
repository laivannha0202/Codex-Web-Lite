package harness

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// Turns is the provider's side of one turn: the text Codex asked a conversation
// to answer, the delivery of that answer back into the same Codex turn, and
// whether that turn is still waiting.
type Turns interface {
	TaskPrompt(task string) (string, error)
	Deliver(task, text string) error
	Live(task string) bool
}

// MintTurn mints the capability one Codex turn carries. The token is delivered
// only inside that turn's own prompt, so whoever presents it is answering that
// turn and nothing else: no tool argument can name another task.
func (b *Broker) MintTurn(task, dir string) (string, string, error) {
	if b.tasks == nil {
		return "", "", errors.New("harness: the turn bridge is off")
	}
	if task == "" || !b.tasks.Live(task) {
		return "", "", errors.New("harness: that turn is not waiting")
	}
	root, err := b.resolveRoot(dir)
	if err != nil {
		return "", "", err
	}
	tok := randomCap() + randomCap()
	c := mcpserver.Capability{
		Token:  tok,
		Task:   task,
		Root:   root,
		Policy: b.turnPolicy(),
		Until:  time.Now().Add(TTL),
	}
	b.pMu.Lock()
	if b.caps == nil {
		b.caps = map[string]mcpserver.Capability{}
	}
	for old, stale := range b.caps {
		if old != tok && (time.Now().After(stale.Until) || !b.tasks.Live(stale.Task)) {
			delete(b.caps, old)
		}
	}
	b.caps[tok] = c
	b.pMu.Unlock()
	b.logf("harness: turn capability minted for task %s in %s", task, root)
	return tok, root, nil
}

// bind resolves a capability token to the turn it was minted for.
func (b *Broker) bind(_ context.Context, capability string) (mcpserver.Capability, bool) {
	b.pMu.Lock()
	c, ok := b.caps[capability]
	b.pMu.Unlock()
	if !ok || time.Now().After(c.Until) || !b.tasks.Live(c.Task) {
		return mcpserver.Capability{}, false
	}
	return c, true
}

// Live reports whether that turn still waits for its answer.
func (b *Broker) Live(task string) bool {
	return b.tasks != nil && b.tasks.Live(task)
}

// TaskPrompt is the turn as the conversation reads it back.
func (b *Broker) TaskPrompt(task string) (string, error) {
	if b.tasks == nil {
		return "", errors.New("harness: the turn bridge is off")
	}
	return b.tasks.TaskPrompt(task)
}

// Deliver takes the conversation's final answer into that Codex task.
func (b *Broker) Deliver(task, text string) error {
	if b.tasks == nil {
		return errors.New("harness: the turn bridge is off")
	}
	return b.tasks.Deliver(task, text)
}

// turnPolicy is the operator's standing consent, expressed once so the endpoint,
// the in-process session and the capability all agree.
func (b *Broker) turnPolicy() workspace.Policy {
	pol := workspace.Policy{Write: b.opt.AllowWrite, Exec: b.opt.AllowExec}
	if b.opt.Trusted {
		return pol // no approver: the trusted root and these flags were the consent
	}
	pol.AllowApprove = b.remembered
	return pol
}

// TurnTools is the sentence a turn's prompt carries so the conversation can reach
// its own tools.
func TurnTools(endpoint, token string) string {
	return strings.Join([]string{
		"## Your own tools",
		"This turn has a tool endpoint on this machine: " + endpoint,
		"Authenticate with the bearer " + token + " (header `Authorization: Bearer …`).",
		"It carries the workspace tools plus `task_context` (read this turn again) and",
		"`task_deliver` (send your final answer straight into the Codex task).",
		"Call `task_deliver` exactly once, with the complete answer, when the work is done.",
	}, "\n")
}

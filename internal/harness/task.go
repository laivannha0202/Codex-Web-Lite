package harness

import (
	"context"
	"errors"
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

// MintTurn mints the secret handle one Codex turn carries. The handle is
// delivered only inside that turn's own prompt, so whoever presents it is
// answering that turn and nothing else: no tool argument can name another task.
//
// Re-minting for the same turn replaces its handle and keeps the old one
// pointing at the same turn, because a conversation may still hold the first
// prompt it was shown.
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
	c := mcpserver.Turn{
		Handle:  tok,
		Task:    task,
		Root:    root,
		Policy:  b.turnPolicy(root),
		Trusted: b.opt.Trusted,
		Until:   time.Now().Add(TTL),
	}
	b.pMu.Lock()
	if b.caps == nil {
		b.caps, b.prev = map[string]mcpserver.Turn{}, map[string]string{}
	}
	for old, held := range b.caps {
		dead := !b.tasks.Live(held.Task) || time.Now().After(held.Until)
		switch {
		case dead:
			delete(b.caps, old)
			delete(b.prev, old)
		case held.Task == task && old != tok:
			// The conversation may still hold this older prompt: keep it
			// answering the same turn rather than fail a mid-flight call.
			b.caps[old] = c
			b.prev[old] = tok
		}
	}
	b.caps[tok] = c
	b.pMu.Unlock()
	b.logf("harness: turn handle minted for %s in %s", task, root)
	return tok, root, nil
}

// bind resolves a handle to the turn it was minted for. A superseded handle
// reads as its successor, so an older prompt keeps answering its own turn.
func (b *Broker) bind(_ context.Context, handle string) (mcpserver.Turn, bool) {
	b.pMu.Lock()
	c, ok := b.caps[handle]
	if !ok {
		if next, superseded := b.prev[handle]; superseded {
			c, ok = b.caps[next]
		}
	}
	b.pMu.Unlock()
	if !ok || time.Now().After(c.Until) || !b.tasks.Live(c.Task) {
		return mcpserver.Turn{}, false
	}
	return c, true
}

// Live reports whether that turn still waits for its answer.
func (b *Broker) Live(task string) bool {
	return b.tasks != nil && b.tasks.Live(task)
}

// TaskPrompt is the turn as the conversation reads it back.
func (b *Broker) TaskPrompt(handle string) (string, error) {
	c, ok := b.bind(context.Background(), handle)
	if !ok {
		return "", errors.New("this Codex turn already ended; nothing to read")
	}
	return b.tasks.TaskPrompt(c.Task)
}

// Deliver takes the conversation's final answer into that Codex task.
func (b *Broker) Deliver(ctx context.Context, handle, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c, ok := b.bind(ctx, handle)
	if !ok {
		return errors.New("this Codex turn already ended; the answer was not delivered")
	}
	return b.tasks.Deliver(c.Task, text)
}

// turnPolicy is the operator's standing consent, expressed once so the endpoint,
// the in-process session and the handle all agree.
func (b *Broker) turnPolicy(root string) workspace.Policy {
	pol := workspace.Policy{Write: b.opt.AllowWrite, Exec: b.opt.AllowExec, Sandbox: b.sandboxFor(root), Home: b.opt.Home}
	if b.opt.Trusted {
		pol.ExecRequiresIsolation = true
		return pol
	}
	pol.AllowApprove = b.RememberedTool
	return pol
}

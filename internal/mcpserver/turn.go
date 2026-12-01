package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// A turn is named by an argument, not by an HTTP credential.
//
// Why: the ChatGPT connector's `Authorization: Bearer …` is fixed when the
// operator installs the connector, and nothing a prompt says can change it.
// Binding a turn to a header therefore only works for a client that rewrites
// headers mid-conversation, which ChatGPT does not do. So the connector's
// bearer authenticates the machine (it reaches this tool server and nothing
// else), and the secret `turn` argument names which Codex turn a call belongs
// to.
//
// A task id is not authorization. The handle is 32 random bytes minted per
// turn, written only into that turn's own prompt, and it dies on delivery,
// expiry, cancellation or broker shutdown.

// Turn is the resolved binding behind one handle.
type Turn struct {
	Handle string
	Task   string // Codex task, for display only; never authorization
	Root   string // absolute workspace root, already checked against the trusted roots
	Policy workspace.Policy
	// Trusted is the operator's standing policy: side effects allowed by the
	// write and exec flags run without a per-call question.
	Trusted bool
	Until   time.Time
}

// TurnSource resolves handles for turns that are still waiting. The harness
// broker implements it; nil serves no turn tools and no per-turn workspace.
type TurnSource interface {
	// Bind resolves one handle. False means it names no waiting turn: never
	// issued, delivered, expired or cancelled.
	Bind(ctx context.Context, handle string) (Turn, bool)
	TaskPrompt(handle string) (string, error)
	Deliver(handle, text string) error
}

// CapabilityGrant is a resolved event capability: the turn it authorizes plus
// the binding it was minted for. It carries no secret.
// The capability was minted for one subscriber, task, workspace and policy, so
// resolving it never widens what the turn may do.
type CapabilityGrant struct {
	Turn       string
	Task       string
	Workspace  string
	Policy     string
	Subscriber string
	SubID      string
	Owner      string
	Write      bool
	Exec       bool
	Trusted    bool
	ExpiresAt  time.Time
}

// CapabilityResolver validates a short-lived event capability. It returns a
// grant bound to subscriber, workspace, task and permission policy, or false.
type CapabilityResolver interface {
	ResolveCapability(ctx context.Context, token string) (CapabilityGrant, bool)
	// RevokeCapability revokes a capability; unknown tokens are a no-op.
	RevokeCapability(token string)
}

// openTurn resolves a handle and opens that turn's workspace for one call. The
// handle is opened per call and closed by the caller, so a finished turn never
// keeps a directory handle alive (which on Windows also blocks its deletion).
func openTurn(ctx context.Context, src TurnSource, handle string) (*workspace.Workspace, Turn, error) {
	if src == nil {
		return nil, Turn{}, errors.New("this tool server serves no Codex turn; start `cwl provider` with the harness on")
	}
	if handle == "" {
		return nil, Turn{}, errors.New("`turn` is required: copy the value from this turn's own prompt")
	}
	t, ok := src.Bind(ctx, handle)
	if !ok {
		return nil, Turn{}, errors.New("this turn is not live: it finished, expired or was cancelled; nothing was run")
	}
	if t.Root == "" {
		return nil, Turn{}, errors.New("this turn names no workspace")
	}
	w, err := workspace.Open(t.Root, t.Policy)
	if err != nil {
		return nil, Turn{}, fmt.Errorf("workspace %s: %w", t.Root, err)
	}
	return w, t, nil
}

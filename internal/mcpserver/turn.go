package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// Capability is one authenticated binding between a caller and one Codex turn.
// The task it names, the workspace its tools may act on and its expiry are fixed
// when it is minted, so a call that arrives after another turn started can only
// ever reach the turn it was issued for. It is the sole source of turn identity:
// no tool argument can name a task.
type Capability struct {
	Token  string // opaque secret, delivered only inside that turn's prompt
	Task   string // Codex task this capability answers
	Root   string // absolute workspace root, already resolved against the trusted roots
	Policy workspace.Policy
	Until  time.Time
}

// CapabilitySource mints and resolves capabilities for turns that are actually
// waiting. The harness broker implements it; a plain tool server passes nil and
// serves no task tools.
type CapabilitySource interface {
	// Bind resolves one capability token. False means it names no waiting turn:
	// released, expired, already delivered, or never issued.
	Bind(ctx context.Context, capability string) (Capability, bool)
	// Live reports whether that turn is still waiting, so a session ends with
	// its turn instead of lingering until expiry.
	Live(task string) bool
	TaskPrompt(task string) (string, error)
	Deliver(task, text string) error
}

// Endpoint is the stateless MCP route the connector reaches. Which workspace a
// request acts on is decided by the capability it authenticated with, never by
// the order the roots were configured in.
type Endpoint struct {
	mu    sync.Mutex
	plain func() *workspace.Workspace
	src   CapabilitySource

	sess  *mcp.Server                     // no capability: the shared tool server
	slots map[string]*turnSession         // capability: that turn's own server
	wsc   map[string]*workspace.Workspace // one open workspace per live turn
}

// turnSession is one turn's tool server, kept for the life of that turn.
type turnSession struct {
	srv   *mcp.Server
	task  string
	until time.Time
}

// NewEndpoint builds the route. plain is the shared workspace a caller without a
// capability gets; src mints capabilities and answers for their turns.
func NewEndpoint(plain func() *workspace.Workspace, src CapabilitySource) *Endpoint {
	return &Endpoint{plain: plain, src: src, slots: map[string]*turnSession{}, wsc: map[string]*workspace.Workspace{}}
}

// Server answers one HTTP request. A request that presents a live capability gets
// that turn's session; anything else gets the shared one. Both are built once.
func (e *Endpoint) Server(ctx context.Context, token string) (*mcp.Server, bool) {
	e.mu.Lock()
	if s, ok := e.slots[token]; ok && e.live(s.task) {
		e.mu.Unlock()
		return s.srv, true
	}
	if tok := e.tokenOf(ctx, token); tok != "" {
		e.mu.Unlock()
		return e.turnServer(ctx, tok, token), true
	}
	e.mu.Unlock()
	return e.plainServer(token), true
}

// tokenOf reports whether this bearer names a live turn.
func (e *Endpoint) tokenOf(ctx context.Context, token string) string {
	if e.src == nil || len(token) < 32 {
		return ""
	}
	if _, ok := e.src.Bind(ctx, token); ok {
		return token
	}
	return ""
}

func (e *Endpoint) live(task string) bool { return e.src != nil && e.src.Live(task) }

// plainServer is the shared tool server: no capability, no task tools.
func (e *Endpoint) plainServer(token string) *mcp.Server {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sess != nil {
		return e.sess
	}
	e.sess = NewServer(serverConfig{w: e.shared(), src: nil})
	return e.sess
}

// turnServer builds the session for one capability on that capability's own
// workspace, so two turns in two projects never share files.
func (e *Endpoint) turnServer(ctx context.Context, token, raw string) *mcp.Server {
	c, ok := e.src.Bind(ctx, raw)
	if !ok {
		return nil
	}
	w, err := e.workspaceFor(c)
	if err != nil {
		return nil
	}
	e.mu.Lock()
	if s, ok := e.slots[token]; ok {
		e.mu.Unlock()
		return s.srv
	}
	srv := NewServer(serverConfig{w: w, src: e.src, capability: c.Token})
	if len(e.slots) > 64 {
		e.slots = map[string]*turnSession{}
		for tok, ws := range e.wsc {
			if !e.live(c.Task) || tok != c.Token {
				_ = ws.Close()
				delete(e.wsc, tok)
			}
		}
	}
	e.slots[token] = &turnSession{srv: srv, task: c.Task, until: c.Until}
	e.mu.Unlock()
	return srv
}

// workspaceFor opens (once) the root the capability names.
func (e *Endpoint) workspaceFor(c Capability) (*workspace.Workspace, error) {
	e.mu.Lock()
	if w := e.wsc[c.Token]; w != nil {
		e.mu.Unlock()
		return w, nil
	}
	e.mu.Unlock()
	if c.Root == "" {
		return nil, errors.New("this capability names no workspace")
	}
	w, err := workspace.Open(c.Root, c.Policy)
	if err != nil {
		return nil, fmt.Errorf("workspace %s: %w", c.Root, err)
	}
	e.mu.Lock()
	e.wsc[c.Token] = w
	e.mu.Unlock()
	return w, nil
}

// Close releases every workspace this endpoint opened. The shared one is the
// caller's, so it is left alone.
func (e *Endpoint) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	for tok, w := range e.wsc {
		_ = w.Close()
		delete(e.wsc, tok)
	}
	e.slots = map[string]*turnSession{}
}

func (e *Endpoint) shared() *workspace.Workspace {
	if e.plain == nil {
		return nil
	}
	return e.plain()
}

// capabilityBridge is one capability seen as the turn bridge: the task is the
// capability's own, never the caller's argument.
type capabilityBridge struct {
	src        CapabilitySource
	capability string
}

func (b capabilityBridge) TaskContext(ctx context.Context) (string, error) {
	c, ok := b.src.Bind(ctx, b.capability)
	if !ok {
		return "", errors.New("this Codex turn already ended; nothing to read")
	}
	return b.src.TaskPrompt(c.Task)
}

func (b capabilityBridge) TaskDeliver(ctx context.Context, text string) error {
	c, ok := b.src.Bind(ctx, b.capability)
	if !ok {
		return errors.New("this Codex turn already ended; the answer was not delivered")
	}
	return b.src.Deliver(c.Task, text)
}

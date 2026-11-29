// Package harness is the Full Harness broker: it owns the local capability that
// lets a ChatGPT Web conversation act on a workspace through the same native
// MCP tool server a local client gets, and nothing else.
//
// Shape: one broker per provider process, bound to one workspace root at
// construction, with the write/exec policy the operator already consented to.
// Acquiring capability starts an in-memory MCP session over the tool server and
// hands back an opaque capability string. Every invoke must present it; it dies
// on release, expiry, or broker shutdown.
//
// Guards, all fail-closed:
//   - workspace identity: the root is fixed at New; a capability names one task.
//   - write/exec: only when the operator's policy allows it. Each write and
//     command still passes the tool server's approval gate, which the broker
//     holds in-process and the operator answers over /harness/approvals and
//     /harness/approval. Unanswered means refused: no side effect runs
//     unattended, and the model's arguments are bound to the request id so an
//     answer cannot be replayed for different content.
//   - replay: a mutation (same tool, same arguments, same capability) runs once;
//     a repeat is refused, never executed twice.
//   - expiry: a capability older than TTL is refused.
package harness

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/approval"
	"github.com/laivannha0202/codex-web-lite/internal/localapi"
	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// TTL bounds one capability; the operator's conversation takes minutes, not
// hours, and a stale grant must not outlive the tab that asked for it.
const TTL = 15 * time.Minute

// Options is the operator's consented policy for this broker.
type Options struct {
	Root       string // absolute workspace root; every tool resolves inside it
	AllowWrite bool
	AllowExec  bool
	Version    string
	Log        func(string)
}

// Grant and Tool re-export the provider-side wire types, so one definition
// describes what ChatGPT sees and what the broker holds.
type (
	Grant  = localapi.Grant
	Tool   = localapi.Tool
	Result = localapi.ToolResult
)

// Broker owns the single tool session and the live grants.
type Broker struct {
	opt  Options
	gate *approval.Engine

	mu     sync.Mutex
	ws     *workspace.Workspace
	grants map[string]*grant
	sess   *mcp.ClientSession
	used   map[string]bool // replay ledger, per grant
	closed bool
}

type grant struct {
	view    Grant
	expires time.Time
}

// New prepares a broker for one workspace; nothing is served until Acquire.
func New(opt Options) (*Broker, error) {
	abs, err := filepath.Abs(opt.Root)
	if err != nil {
		return nil, fmt.Errorf("harness: workspace %q: %w", opt.Root, err)
	}
	if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("harness: workspace %q is not a directory", opt.Root)
	}
	opt.Root = abs
	if opt.Version == "" {
		opt.Version = "dev"
	}
	return &Broker{opt: opt, grants: map[string]*grant{}, used: map[string]bool{}}, nil
}

// Root reports the workspace every capability is bound to.
func (b *Broker) Root() string { return b.opt.Root }

func (b *Broker) logf(format string, args ...any) {
	if b.opt.Log != nil {
		b.opt.Log(fmt.Sprintf(format, args...))
	}
}

// Acquire opens the tool session and mints a capability for one Codex task.
func (b *Broker) Acquire(ctx context.Context, task string) (*Grant, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ensureLocked(ctx); err != nil {
		return nil, err
	}
	tools, err := b.listLocked(ctx)
	if err != nil {
		b.dropLocked()
		return nil, err
	}
	cap := randomCap()
	g := &grant{
		view: Grant{
			Capability: cap, Task: task, Workspace: b.opt.Root,
			Write: b.opt.AllowWrite, Exec: b.opt.AllowExec,
			Tools: tools, ExpiresAt: time.Now().Add(TTL),
		},
		expires: time.Now().Add(TTL),
	}
	b.grants[cap] = g
	b.logf("harness: capability for task %q minted (%d tools, write %v, exec %v)", task, len(tools), b.opt.AllowWrite, b.opt.AllowExec)
	return &g.view, nil
}

// Release retires one capability and forgets its replay ledger.
func (b *Broker) Release(capability string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.grants[capability]; !ok {
		return false
	}
	delete(b.grants, capability)
	for k := range b.used {
		if strings.HasPrefix(k, capability+"\x00") {
			delete(b.used, k)
		}
	}
	return true
}

// Invoke runs one native tool under a capability.
func (b *Broker) Invoke(ctx context.Context, capability, name string, args map[string]any) (*Result, error) {
	if args == nil {
		args = map[string]any{}
	}
	b.mu.Lock()
	g, ok := b.grants[capability]
	if !ok {
		b.mu.Unlock()
		return nil, errors.New("harness: this capability is not live (released, expired or never issued)")
	}
	if time.Now().After(g.expires) || b.closed {
		delete(b.grants, capability)
		b.mu.Unlock()
		return nil, errors.New("harness: this capability expired; acquire a new one")
	}
	tool := g.tool(name)
	if tool == nil {
		b.mu.Unlock()
		return nil, fmt.Errorf("harness: %q is not advertised by this workspace's tool server", name)
	}
	if !tool.ReadOnly {
		key := capability + "\x00" + name + "\x00" + canonical(args)
		if b.used[key] {
			b.mu.Unlock()
			return nil, fmt.Errorf("harness: %s with these arguments already ran under this capability; an identical mutation is refused", name)
		}
		b.used[key] = true
	}
	sess := b.sess
	b.mu.Unlock()
	if sess == nil {
		return nil, errors.New("harness: the tool session is not running")
	}
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return nil, fmt.Errorf("harness: %s: %w", name, err)
	}
	var sb strings.Builder
	for _, c := range res.Content {
		switch v := c.(type) {
		case *mcp.TextContent:
			sb.WriteString(v.Text)
		case *mcp.EmbeddedResource:
			if v.Resource != nil && v.Resource.Text != "" {
				sb.WriteString(v.Resource.Text)
			}
		}
	}
	if res.StructuredContent != nil && sb.Len() == 0 {
		if raw, err := json.Marshal(res.StructuredContent); err == nil {
			sb.Write(raw)
		}
	}
	return &Result{Output: truncate(sb.String(), 256<<10), Error: res.IsError}, nil
}

// Pending lists the side effects waiting for the operator's answer. Each entry
// carries the id a decision names; nothing here can approve itself.
func (b *Broker) Pending(capability string) []any {
	b.mu.Lock()
	_, ok := b.grants[capability]
	gate := b.gate
	b.mu.Unlock()
	if !ok || gate == nil {
		return nil
	}
	list := gate.List()
	out := make([]any, 0, len(list))
	for _, r := range list {
		out = append(out, r)
	}
	return out
}

// Decide records the operator's answer for one pending side effect.
func (b *Broker) Decide(capability, id string, allow bool) bool {
	b.mu.Lock()
	_, ok := b.grants[capability]
	gate := b.gate
	b.mu.Unlock()
	if !ok || gate == nil {
		return false
	}
	d := approval.Denied
	if allow {
		d = approval.Approved
	}
	return gate.Decide(id, d)
}

// Grants lists live capabilities with their secrets masked.
func (b *Broker) Grants() []Grant {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Grant, 0, len(b.grants))
	for _, g := range b.grants {
		v := g.view
		v.Tools = nil
		v.Capability = v.Capability[:8] + "…"
		out = append(out, v)
	}
	return out
}

// Close kills the tool session and forgets every grant (emergency stop).
func (b *Broker) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	b.grants = map[string]*grant{}
	b.used = map[string]bool{}
	b.dropLocked()
}

func (b *Broker) ensureLocked(ctx context.Context) error {
	if b.sess != nil {
		return nil
	}
	w, err := workspace.Open(b.opt.Root, workspace.Policy{Write: b.opt.AllowWrite, Exec: b.opt.AllowExec})
	if err != nil {
		return err
	}
	b.gate = approval.NewSilent()
	b.ws = w
	srv := mcpserver.New(w, b.opt.Version, b.gate)
	t1, t2 := mcp.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, t1, nil)
	if err != nil {
		return fmt.Errorf("harness: start the tool server: %w", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "cwl-harness", Version: b.opt.Version}, &mcp.ClientOptions{})
	sess, err := client.Connect(ctx, t2, nil)
	if err != nil {
		_ = ss.Close()
		return fmt.Errorf("harness: connect to the tool server: %w", err)
	}
	b.sess = sess
	b.logf("harness: native tool server ready for %s (write %v, exec %v)", b.opt.Root, b.opt.AllowWrite, b.opt.AllowExec)
	return nil
}

func (b *Broker) listLocked(ctx context.Context) ([]Tool, error) {
	var out []Tool
	for t, err := range b.sess.Tools(ctx, nil) {
		if err != nil {
			return nil, fmt.Errorf("harness: list tools: %w", err)
		}
		tool := Tool{Name: t.Name, Description: t.Description}
		if t.Annotations != nil {
			tool.ReadOnly = t.Annotations.ReadOnlyHint
		}
		out = append(out, tool)
	}
	return out, nil
}

func (b *Broker) dropLocked() {
	if b.sess != nil {
		_ = b.sess.Close()
	}
	if b.gate != nil {
		b.gate.Close()
	}
	if b.ws != nil {
		_ = b.ws.Close()
	}
	b.sess, b.gate, b.ws = nil, nil, nil
}

func (g *grant) tool(name string) *Tool {
	for i := range g.view.Tools {
		if g.view.Tools[i].Name == name {
			return &g.view.Tools[i]
		}
	}
	return nil
}

// canonical hashes the arguments; encoding/json emits object keys sorted, so
// reordering cannot fool the replay ledger.
func canonical(v map[string]any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n… (truncated)"
}

func randomCap() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strings.Repeat("0", 32)
	}
	return hex.EncodeToString(b[:])
}

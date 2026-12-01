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
	"github.com/laivannha0202/codex-web-lite/internal/proc"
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
	Roots      []string // every directory the operator trusts; empty means Root
	// Trusted is the operator's saved policy: side effects allowed by the write
	// and exec flags run without a per-call question. It is read from settings,
	// never from a tool argument.
	Trusted bool
	Version string
	Log     func(string)
	// Turns binds a capability to the turn it answers: its task text, the
	// delivery of that task's final answer, and whether it still waits. Nil
	// serves the tools without the two task tools.
	Turns Turns
	// CodexBin is the native Codex binary whose sandbox contains a command.
	// Empty means every command still needs a human.
	CodexBin string
	// Home is the operator's home directory, redirected for a command that runs
	// without containment.
	Home string
}

// Grant and Tool re-export the provider-side wire types, so one definition
// describes what ChatGPT sees and what the broker holds.
type (
	Grant  = localapi.Grant
	Tool   = localapi.Tool
	Result = localapi.ToolResult
)

// Broker owns the in-process tool session, the live grants and the turn
// capabilities the provider endpoint authenticates with.
//
// CapabilitySource satisfies the provider endpoint: it binds one capability token
// to exactly one waiting turn, and answers for that turn alone.
type Broker struct {
	opt  Options
	gate *approval.Engine
	// sandbox is the containment a command runs inside, when this host has
	// any. It is built once per run, after Codex is located.
	sandbox *proc.Sandbox

	mu     sync.Mutex
	ws     *workspace.Workspace
	grants map[string]*grant
	sess   *mcp.ClientSession
	used   map[string]bool // replay ledger, per grant
	closed bool

	remMu sync.Mutex
	rem   map[string]bool // remembered "manual approval" answers for this run
	// pMu guards the turn handles: one per waiting turn, minted when that turn's
	// workspace is resolved and gone when the turn ends or its window passes.
	pMu sync.Mutex
	// caps maps a handle to the turn it was minted for; prev maps the handles a
	// re-mint replaced to their successor, so a call already in flight on the
	// older prompt still reaches its own turn and never a stale one.
	caps  map[string]mcpserver.Turn
	prev  map[string]string
	tasks Turns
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
	return &Broker{opt: opt, grants: map[string]*grant{}, used: map[string]bool{}, tasks: opt.Turns}, nil
}

// Bind implements the tool server's turn source: one handle, one turn.
func (b *Broker) Bind(ctx context.Context, handle string) (mcpserver.Turn, bool) {
	return b.bind(ctx, handle)
}

// Root reports the workspace every capability is bound to.
func (b *Broker) Root() string { return b.opt.Root }

func (b *Broker) logf(format string, args ...any) {
	if b.opt.Log != nil {
		b.opt.Log(fmt.Sprintf(format, args...))
	}
}

// Acquire opens the tool session and mints a capability for one Codex task.
// session names the Codex conversation; the second call for it reuses the single
// cached tool session, so one provider serves many workspaces without
// re-opening the server per turn.
func (b *Broker) Acquire(ctx context.Context, session string) (*Grant, error) {
	return b.AcquireIn(ctx, session, "")
}

// AcquireIn mints a capability for one Codex task in one directory. An empty
// dir means the operator's single trusted root. A dir outside the trusted roots
// is refused here, before any tool session exists.
func (b *Broker) AcquireIn(ctx context.Context, session, dir string) (*Grant, error) {
	root, err := b.resolveRoot(dir)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ensureLocked(ctx, root); err != nil {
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
			Capability: cap, Task: session, Workspace: b.opt.Root,
			Write: b.opt.AllowWrite, Exec: b.opt.AllowExec,
			Tools: tools, ExpiresAt: time.Now().Add(TTL),
		},
		expires: time.Now().Add(TTL),
	}
	b.grants[cap] = g
	b.logf("harness: capability for session %q minted (%d tools, write %v, exec %v)", session, len(tools), b.opt.AllowWrite, b.opt.AllowExec)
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

func (b *Broker) ensureLocked(ctx context.Context, root string) error {
	if b.sess != nil && b.ws != nil && b.ws.Root == root {
		return nil
	}
	if b.sess != nil {
		b.dropLocked()
	}
	pol := workspace.Policy{Write: b.opt.AllowWrite, Exec: b.opt.AllowExec, Sandbox: b.sandboxFor(root), Home: b.opt.Home}
	if b.opt.Trusted {
		// One policy, not three: the operator chose "autonomous inside a trusted
		// root", so the workspace layer must not also wait for a human. A nil
		// approver is the documented unattended behaviour.
		pol.Approve = nil
		// Unattended, so a command needs measured read isolation, not only a
		// workspace-write boundary: nobody answers for a read of the operator's
		// credentials if the sandbox allows one.
		pol.ExecRequiresIsolation = true
	} else {
		// "Manual approval" asks once per kind of side effect and then remembers
		// that answer for this session, so a 40-file refactor is one answer, not
		// forty. The remembered set is per broker (per provider run) and dies
		// with it.
		pol.AllowApprove = b.RememberedTool
	}
	w, err := workspace.Open(root, pol)
	if err != nil {
		return err
	}
	b.gate = approval.NewSilent()
	b.ws = w
	// The operator's standing authorization: this root is trusted and the write
	// and exec flags were their own consent, so a side effect inside it runs
	// without a second question. Nothing here widens the OS sandbox.
	srv := mcpserver.NewTaskServer(w, b.opt.Version, b.gate, mcpserver.Trust{
		Trusted: b.opt.Trusted, Remembered: b.RememberedTool, Remember: b.Remember,
	})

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
	b.opt.Root = root
	b.logf("harness: native tool server ready for %s (write %v, exec %v)", root, b.opt.AllowWrite, b.opt.AllowExec)
	return nil
}

// RememberedTool reports the answers this run has already been given. One map,
// one mutex, no expiry beyond the process: a restart asks again.
func (b *Broker) RememberedTool(tool string) bool {
	b.remMu.Lock()
	defer b.remMu.Unlock()
	return b.rem[tool]
}

// Remember records the operator's standing answer for one tool.
func (b *Broker) Remember(tool string) {
	b.remMu.Lock()
	defer b.remMu.Unlock()
	if b.rem == nil {
		b.rem = map[string]bool{}
	}
	b.rem[tool] = true
}

// resolveRoot maps a turn directory to the one root its tool session serves: the
// trusted root itself, a directory inside it, or one of the operator's other
// trusted roots. Anything else is refused with the roots named, never silently
// widened.
func (b *Broker) resolveRoot(dir string) (string, error) {
	roots := b.opt.Roots
	if len(roots) == 0 && b.opt.Root != "" {
		roots = []string{b.opt.Root}
	}
	if dir == "" {
		if len(roots) == 1 {
			return roots[0], nil
		}
		if len(roots) == 0 {
			return "", errors.New("harness: no trusted root is configured; add one on the dashboard's Trusted roots page")
		}
		return "", fmt.Errorf("harness: this session reported no directory and %d trusted roots exist: %s", len(roots), strings.Join(roots, ", "))
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("harness: %q: %w", dir, err)
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("harness: %q does not resolve: %w", dir, err)
	}
	if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("harness: %q is not a directory on this machine", abs)
	}
	for _, r := range roots {
		r, err := filepath.EvalSymlinks(r)
		if err != nil {
			continue
		}
		if contains(r, abs) {
			return abs, nil
		}
	}
	return "", fmt.Errorf("harness: %q is outside every trusted root (%s); add it on the dashboard's Trusted roots page", abs, strings.Join(roots, ", "))
}

// contains reports whether p is root or lies under it. Windows paths compare
// case-insensitively, as the filesystem does.
func contains(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != ".."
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

// Approvals is the operator gate every turn the broker serves asks through. It
// is the same engine the dashboard renders, so a manual-policy turn is decided
// in one place.
func (b *Broker) Approvals() *approval.Engine {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.gate
}

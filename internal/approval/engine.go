// Package approval is the local, out-of-band operator gate. It exists because
// a host may have no way to ask its user for consent (ChatGPT Web offers no MCP
// elicitation), and a question that cannot be asked is never a "yes".
//
// The engine prints a request to a terminal the MCP transport does not use, and
// the decision comes from a line typed there: keyed by the request id, once,
// before it expires. No MCP tool exposes an approval, so the model cannot
// approve its own request.
package approval

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/security"
)

// Decision is the operator's answer for one request.
type Decision int

const (
	Pending Decision = iota // still waiting
	Approved
	Denied
	Expired // the window closed before anyone answered
	Unknown // no such request: answered, withdrawn, or never issued
)

func (d Decision) String() string {
	switch d {
	case Approved:
		return "approved"
	case Denied:
		return "denied"
	case Expired:
		return "expired"
	case Unknown:
		return "unknown"
	default:
		return "pending"
	}
}

// Request is one operation waiting for a human. Callers pass redacted, bounded
// text: every field is shown verbatim.
type Request struct {
	ID        string        `json:"id"`   // opaque nonce the operator must type back
	Tool      string        `json:"tool"` // MCP tool name
	Risk      string        `json:"risk"` // short risk class
	Workspace string        `json:"workspace"`
	Detail    string        `json:"detail"`  // exact path or command line
	Preview   string        `json:"preview"` // diff, content excerpt or arguments
	TTL       time.Duration `json:"ttl"`
}

type entry struct {
	req     Request
	expires time.Time
	result  Decision // Pending until decided
}

// Engine serves approval requests over one terminal, one line per answer, and
// publishes every decision on a hub so the dashboard sees the same answer.
type Engine struct {
	mu     sync.Mutex
	wmu    sync.Mutex
	out    io.Writer
	items  map[string]*entry
	order  []string
	clock  func() time.Time
	closed bool
	closer func()
	hub    *Hub
}

// New reads answers from in and writes prompts to out.
func New(in io.Reader, out io.Writer) *Engine {
	e := &Engine{out: out, items: map[string]*entry{}, clock: time.Now, hub: NewHub()}
	go e.read(in)
	return e
}

// NewSilent is the dashboard-only engine: no prompt is printed anywhere, and
// decisions arrive from Decide.
func NewSilent() *Engine {
	e := New(strings.NewReader(""), io.Discard)
	e.closer = func() {}
	return e
}

// Hub is the decision fan-out, so a UI awaits the same answer a console
// decision produced.
func (e *Engine) Hub() *Hub { return e.hub }

// Decide records an operator decision for a pending request and reports false
// when the request is gone, already answered or past its window. It is the
// only path a UI has to grant consent, and it cannot bypass the engine's
// single-use rule.
func (e *Engine) Decide(id string, d Decision) bool {
	if d != Approved && d != Denied {
		return false
	}
	e.mu.Lock()
	it, ok := e.items[id]
	if !ok {
		e.mu.Unlock()
		return false
	}
	if e.clock().After(it.expires) || it.result != Pending {
		e.mu.Unlock()
		return false
	}
	it.result = d
	tool := it.req.Tool
	e.mu.Unlock()
	e.hub.Publish(id, d)
	e.notef("%s %s (%s)", d, id, tool)
	return true
}

// Open attaches the engine to the controlling terminal. It fails when there is
// none, which is what makes a non-interactive runtime fail closed.
func Open() (*Engine, error) {
	t, err := openTerminal()
	if err != nil {
		return nil, err
	}
	e := New(t.in, t.out)
	e.closer = t.close
	return e, nil
}

// Submit records a request and shows it. It never blocks.
func (e *Engine) Submit(r Request) error {
	if r.ID == "" {
		return errors.New("approval: request id is required")
	}
	if r.TTL <= 0 {
		r.TTL = 10 * time.Minute
	}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return errors.New("approval: engine closed")
	}
	if _, dup := e.items[r.ID]; dup {
		e.mu.Unlock()
		return errors.New("approval: duplicate request id")
	}
	e.items[r.ID] = &entry{req: r, expires: e.clock().Add(r.TTL), result: Pending}
	e.order = append(e.order, r.ID)
	e.mu.Unlock()
	e.show(r)
	return nil
}

// Poll reports the decision for id and retires the request once decided.
func (e *Engine) Poll(id string) Decision {
	e.mu.Lock()
	it, ok := e.items[id]
	if !ok {
		e.mu.Unlock()
		return Unknown
	}
	if it.result != Pending {
		d := it.result
		delete(e.items, id)
		e.drop(id)
		e.mu.Unlock()
		return d
	}
	if e.clock().After(it.expires) {
		d := Expired
		delete(e.items, id)
		e.drop(id)
		e.mu.Unlock()
		e.notef("expired %s (%s); run the tool again", id, it.req.Tool)
		return d
	}
	e.mu.Unlock()
	return Pending
}

// Withdraw retires a request the caller no longer wants, so a late "y" cannot
// approve it.
func (e *Engine) Withdraw(id string) {
	e.mu.Lock()
	_, ok := e.items[id]
	delete(e.items, id)
	e.drop(id)
	e.mu.Unlock()
	if ok {
		e.notef("withdrawn %s", id)
	}
}

// Close refuses new requests, expires the outstanding ones and releases the
// terminal.
func (e *Engine) Close() {
	e.mu.Lock()
	e.closed = true
	for id := range e.items {
		delete(e.items, id)
	}
	e.order = nil
	c := e.closer
	e.closer = nil
	e.mu.Unlock()
	if c != nil {
		c()
	}
}

// List returns pending requests without consuming another caller's decision.
func (e *Engine) List() []Request {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.clock()
	var out []Request
	for _, id := range e.order {
		if it := e.items[id]; it != nil && it.result == Pending && now.Before(it.expires) {
			out = append(out, it.req)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (e *Engine) drop(id string) {
	for i, v := range e.order {
		if v == id {
			e.order = append(e.order[:i], e.order[i+1:]...)
			return
		}
	}
}

func (e *Engine) read(in io.Reader) {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 4096), 64<<10)
	for sc.Scan() {
		e.answer(sc.Text())
	}
}

// answer applies one typed line: "y <id>" approves, "n <id>" denies.
func (e *Engine) answer(line string) {
	f := strings.Fields(strings.ToLower(strings.TrimSpace(line)))
	if len(f) != 2 || len(f[1]) != idLen {
		return
	}
	var d Decision
	switch f[0] {
	case "y", "yes", "a", "approve", "allow":
		d = Approved
	case "n", "no", "d", "deny":
		d = Denied
	default:
		return
	}
	e.mu.Lock()
	it, ok := e.items[f[1]]
	if !ok {
		e.mu.Unlock()
		e.notef("no pending request %q", f[1])
		return
	}
	if e.clock().After(it.expires) {
		delete(e.items, f[1])
		e.drop(f[1])
		e.mu.Unlock()
		e.notef("request %s expired; run the tool again", f[1])
		return
	}
	done := it.result != Pending
	if !done {
		it.result = d
	}
	tool := it.req.Tool
	e.mu.Unlock()
	if done {
		e.notef("request %s was already answered", f[1])
		return
	}
	e.hub.Publish(f[1], d)
	e.notef("%s %s (%s)", d, f[1], tool)
}

func (e *Engine) show(r Request) {
	var sb strings.Builder
	fmt.Fprintf(&sb, "\n%s\n", strings.Repeat("-", 68))
	fmt.Fprintf(&sb, " cwl approval required   [%s]\n", r.ID)
	fmt.Fprintf(&sb, " tool       %s\n", security.Sanitize(r.Tool))
	fmt.Fprintf(&sb, " risk       %s\n", security.Sanitize(r.Risk))
	fmt.Fprintf(&sb, " workspace  %s\n", security.Sanitize(r.Workspace))
	if r.Detail != "" {
		fmt.Fprintf(&sb, " target     %s\n", security.Sanitize(r.Detail))
	}
	if p := strings.TrimRight(security.Sanitize(r.Preview), "\n"); p != "" {
		for _, ln := range strings.Split(p, "\n") {
			fmt.Fprintf(&sb, "   | %s\n", ln)
		}
	}
	fmt.Fprintf(&sb, " allow once: y %s      deny: n %s      expires in %s\n",
		r.ID, r.ID, r.TTL.Round(time.Second))
	e.wmu.Lock()
	fmt.Fprint(e.out, security.Redact(sb.String()))
	e.wmu.Unlock()
}

func (e *Engine) notef(format string, args ...any) {
	e.wmu.Lock()
	fmt.Fprintf(e.out, "cwl: "+format+"\n", args...)
	e.wmu.Unlock()
}

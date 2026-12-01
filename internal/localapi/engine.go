package localapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// DefaultAddr is the loopback listener Codex is configured to reach.
const DefaultAddr = "127.0.0.1:8766"

// maxBody bounds one Responses request. Codex compacts its own history, and a
// handoff copy of it is the only large thing here.
const maxBody = 64 << 20

// Version names the provider in /v1/models and logs.
const Version = "0.6.1"

// DefaultTimeout bounds one turn's wait for the operator.
const DefaultTimeout = 15 * time.Minute

// manualDispatchGrace is how long a turn waits for a paste before saying that
// nothing will arrive automatically. A variable so a test pins the behaviour
// without sleeping a minute.
var manualDispatchGrace = 60 * time.Second

// Provider serves the Responses protocol for the ChatGPT Web handoff. It holds
// its own loopback bearer — never a ChatGPT or Codex credential — and performs
// no inference: every turn waits for the operator's real Web conversation.
type Provider struct {
	// Token is the model bearer Codex holds: /v1/models and /v1/responses.
	Token string
	// ControlToken is the operator bearer: everything that reads a prompt,
	// writes an answer or decides a side effect. It is separate so the half
	// given to Codex can never author an answer into a task.
	ControlToken string
	// Settings returns the current configuration, read per request so a
	// dashboard edit applies without a restart.
	Settings func() Settings
	Log      func(string)
	// Harness brokers native tools for the Web conversation; nil serves none.
	Harness Harness
	// Turns is the same broker seen as the turn it is answering: it can mint the
	// capability that lets the conversation read and finish that turn. Nil when
	// the broker is off.
	Turns TurnBridge
	// ToolsURL is the loopback MCP endpoint a turn's capability is served on,
	// written into that turn's prompt. Empty serves no automatic tools.
	ToolsURL string
	// Sessions maps a Codex session id to the directory its turns came from,
	// so a capability is minted for that session's own workspace.
	Sessions *Dirs
	// CreatedAt is when this process started, so the dashboard can tell a live
	// provider from a stale record.
	CreatedAt time.Time
	// Publisher announces a waiting task through an active MCP Events
	// subscription, so the subscribed chat starts the turn with no paste. Nil
	// publishes nothing and the labelled manual handoff stays available.
	Publisher func(taskID, workspace string) int
	// Store holds the conversation each response id answered, so a delta turn
	// that names its predecessor still renders a complete paste. The zero value
	// works: the map is created on first Record.
	Store Store
	board *Board
	once  sync.Once
}

// Harness is the capability broker behind /harness/*. It is an interface so the
// provider package stays free of the tool server it brokers.
type Harness interface {
	Acquire(ctx context.Context, task string) (*Grant, error)
	AcquireIn(ctx context.Context, task, dir string) (*Grant, error)
	Invoke(ctx context.Context, capability, tool string, args map[string]any) (*ToolResult, error)
	Release(capability string) bool
	Pending(capability string) []any
	Decide(capability, id string, allow bool) bool
	// MintTurn mints the capability one waiting turn carries: the token the
	// conversation presents, and the workspace that turn's tools act on.
	MintTurn(task, dir string) (token, root string, err error)
}

// TurnBridge mints the capability a waiting turn carries. Its token is written
// into that turn's own prompt and nowhere else, so the caller that presents it
// is answering that turn: no tool argument can name another task.
//
// The provider only ever sees the two strings it needs; the tool server owns the
// capability itself, so no second copy of a token or a root can drift.
type TurnBridge interface {
	MintTurn(task, dir string) (token, root string, err error)
}

// Grant is what `/harness/acquire` returns: an opaque capability plus the tool
// surface it can reach for one task, in one workspace.
type Grant struct {
	Capability string    `json:"capability"`
	Task       string    `json:"task"`
	Workspace  string    `json:"workspace"`
	Write      bool      `json:"write"`
	Exec       bool      `json:"exec"`
	Tools      []Tool    `json:"tools"`
	ExpiresAt  time.Time `json:"expires_at"`
}

// Tool is one native tool the broker advertises.
type Tool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	ReadOnly    bool   `json:"read_only"`
}

// ToolResult is one native tool invocation's answer.
type ToolResult struct {
	Output string `json:"output"`
	Error  bool   `json:"is_error,omitempty"`
}

// Settings is what the provider needs from the saved configuration. It is read
// per request, so a dashboard edit applies without a restart.
type Settings struct {
	// Timeout bounds one turn's wait for the operator; 0 means the default.
	Timeout time.Duration
	// Policy, Roots, Write, Exec and Harness describe the operator's standing
	// authorization; they are reported, never inferred.
	Policy  string
	Roots   []string
	Write   bool
	Exec    bool
	Harness bool
	// Tunnel is the live tunnel client's state in the process that supervises
	// it, or "" when there is none. It is read per request like the rest.
	Tunnel func() (state, detail string)
}

// StatusReport is the live state of one running provider: what every client
// must show, so the CLI and the dashboard cannot disagree.
type StatusReport struct {
	OK        bool      `json:"ok"`
	Version   string    `json:"version"`
	Addr      string    `json:"addr"`
	StartedAt time.Time `json:"started_at"`
	UptimeS   int64     `json:"uptime_s"`
	Harness   bool      `json:"harness"`
	Policy    string    `json:"policy"`
	Roots     []string  `json:"roots"`
	Write     bool      `json:"write"`
	Exec      bool      `json:"exec"`
	// Tunnel is the supervised tunnel client's live state, "" when none runs.
	Tunnel    string            `json:"tunnel,omitempty"`
	TunnelWhy string            `json:"tunnel_detail,omitempty"`
	Tasks     []Task            `json:"tasks"`
	Sessions  map[string]string `json:"sessions"`
	Inference string            `json:"inference"`
}

// Dirs returns the session table, creating it on first use.
func (p *Provider) Dirs() *Dirs {
	if p.Sessions == nil {
		p.Sessions = NewDirs()
	}
	return p.Sessions
}

// Board exposes the task registry (for the dashboard and CLI).
func (p *Provider) Board() *Board {
	p.once.Do(func() { p.board = NewBoard() })
	return p.board
}

func (p *Provider) timeout() time.Duration {
	if p.Settings == nil {
		return DefaultTimeout
	}
	if s := p.Settings(); s.Timeout > 0 {
		return s.Timeout
	}
	return DefaultTimeout
}

// notesSuffix renders why an automatic turn had no tools, in the one error a
// person reads.
func notesSuffix(notes []string) string {
	if len(notes) == 0 {
		return ""
	}
	return " (" + strings.Join(notes, "; ") + ")"
}

// toolsEndpoint is where this provider serves a turn's tools, or "".
func (p *Provider) toolsEndpoint() string { return p.ToolsURL }

// Catalog is the fixed Web catalog: one backend, nothing to discover.
func (p *Provider) Catalog(context.Context) Catalog { return WebCatalog() }

// Invalidate exists for callers that cache catalogs; nothing is cached here.
func (p *Provider) Invalidate() {}

// Handler is the whole surface.
func (p *Provider) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/models", p.auth(p.models))
	mux.HandleFunc("/v1/responses", p.auth(p.responses))
	// Codex's remote compaction. Same handoff; the answer becomes the retained
	// history, so it is routed before the "/v1/responses/" prefix handler.
	mux.HandleFunc("/v1/responses/compact", p.auth(p.compaction))
	mux.HandleFunc("/v1/responses/", p.auth(p.cancelRoute))
	mux.HandleFunc("/control/tasks", p.control(p.tasks))
	mux.HandleFunc("/control/claim", p.control(p.claim))
	mux.HandleFunc("/control/push", p.control(p.push))
	mux.HandleFunc("/control/finish", p.control(p.finish))
	mux.HandleFunc("/control/cancel", p.control(p.cancel))
	mux.HandleFunc("/prompt/", p.control(p.promptPage))
	mux.HandleFunc("/harness/acquire", p.control(p.harnessAcquire))
	mux.HandleFunc("/harness/invoke", p.control(p.harnessInvoke))
	mux.HandleFunc("/harness/release", p.control(p.harnessRelease))
	mux.HandleFunc("/harness/state", p.control(p.harnessState))
	mux.HandleFunc("/harness/approvals", p.control(p.harnessApprovals))
	mux.HandleFunc("/harness/approval", p.control(p.harnessApproval))
	mux.HandleFunc("/status", p.control(p.status))
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "provider": "codex-web-lite", "version": Version,
			"backend": BackendName, "inference": "none", "tasks": len(p.Board().Tasks()),
		})
	})
	return mux
}

// auth requires the model bearer on the two Responses routes Codex calls. That
// bearer must never also open the control plane, where an answer is written
// into a task.
func (p *Provider) auth(next http.HandlerFunc) http.HandlerFunc {
	return p.bearer(p.Token, next)
}

// control gates the operator's own endpoints: reading a prompt, answering it and
// deciding a side effect. It accepts only the control bearer, which stays in the
// OS keystore and is never given to Codex; no query string is read, so the key
// cannot leak into a URL, a shell history or a proxy log.
func (p *Provider) control(next http.HandlerFunc) http.HandlerFunc {
	return p.bearer(p.ControlToken, next)
}

func (p *Provider) bearer(want string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !tokenOK(want, headerToken(r)) {
			writeErr(w, http.StatusUnauthorized, "invalid or missing bearer for this endpoint")
			return
		}
		next(w, r)
	}
}

// tokenOK compares in constant time and refuses an unset expectation.
func tokenOK(want, got string) bool {
	if want == "" || len(got) != len(want) {
		return false
	}
	var diff byte
	for i := range got {
		diff |= got[i] ^ want[i]
	}
	return diff == 0
}

func headerToken(r *http.Request) string {
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}

// status is the one runtime truth: the dashboard, the CLI and the tray all read
// this instead of guessing from local fields.
func (p *Provider) status(w http.ResponseWriter, r *http.Request) {
	s := Settings{}
	if p.Settings != nil {
		s = p.Settings()
	}
	tunnel, why := "", ""
	if s.Tunnel != nil {
		tunnel, why = s.Tunnel()
	}
	writeJSON(w, http.StatusOK, StatusReport{
		OK: true, Version: Version, Addr: r.Host, StartedAt: p.CreatedAt,
		UptimeS: int64(time.Since(p.CreatedAt).Seconds()),
		Harness: p.Harness != nil, Policy: s.Policy, Roots: s.Roots, Write: s.Write, Exec: s.Exec,
		Tunnel: tunnel, TunnelWhy: why,
		Tasks: p.Board().Tasks(), Sessions: p.Dirs().All(), Inference: "none",
	})
}

// models answers the listing Codex reads.
func (p *Provider) models(w http.ResponseWriter, r *http.Request) {
	cat := p.Catalog(r.Context())
	data := make([]map[string]any, 0, len(cat.Entries))
	for _, e := range cat.Entries {
		data = append(data, map[string]any{
			"id": e.Slug, "object": "model", "owned_by": "codex-web-lite",
			"created": cat.FetchedAt.Unix(), "backend": e.Backend,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

// request is the subset of a Responses body this provider reads. Nothing is
// forwarded anywhere: the fields become the handoff prompt. Tools are read only
// so the provider can tell Codex truthfully that this backend runs none itself.
type request struct {
	Model          string            `json:"model"`
	Stream         bool              `json:"stream"`
	Input          json.RawMessage   `json:"input"`
	ToolChoice     string            `json:"tool_choice"`
	Tools          json.RawMessage   `json:"tools"`
	Instructions   string            `json:"instructions"`
	Metadata       map[string]string `json:"metadata"`
	ClientMetadata map[string]any    `json:"client_metadata"`
	// PreviousResponseID is the Responses protocol's context continuation: this
	// turn's input is a delta on the conversation that response id answered.
	PreviousResponseID string `json:"previous_response_id"`
	// Compact marks the answer as the post-compaction history rather than a task
	// answer; the summary itself still comes from the Web conversation.
	Compact bool `json:"-"`
}

// responses hands one turn over and streams the Web answer back.
func (p *Provider) responses(w http.ResponseWriter, r *http.Request) { p.serveTurn(w, r, false) }

// compaction serves Codex's /responses/compact: same handoff, but the answer is
// installed as the thread's replacement history instead of being returned as
// an assistant message.
func (p *Provider) compaction(w http.ResponseWriter, r *http.Request) { p.serveTurn(w, r, true) }

func (p *Provider) serveTurn(w http.ResponseWriter, r *http.Request, compact bool) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "unreadable request body")
		return
	}
	if len(raw) > maxBody {
		writeErr(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("request body exceeds %d bytes; compact the thread first", maxBody))
		return
	}
	var in request
	if err := json.Unmarshal(raw, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "malformed request body: "+err.Error())
		return
	}
	in.Compact = compact || isCompactionRequest(in, inputItems(in))
	if _, err := p.Catalog(r.Context()).Resolve(in.Model); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error()+"; run `cwl codex install` then restart Codex")
		return
	}
	// One protocol per turn. With the harness there is a real MCP surface for
	// the conversation, so the legacy text `tool_call` line is not advertised at
	// all: a prompt that describes two protocols makes the Web model alternate
	// between them and the Codex side sees calls it cannot dispatch.
	// A delta turn names the response it continues; the stored conversation is
	// prepended so the paste still carries everything the Codex thread has, not
	// only this turn's new messages.
	view, err := turnViewWith(in, p.Harness != nil, p.Store.Previous)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(view.Prompt) > PromptMaxBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("the handoff prompt is %d bytes, over the %d byte bound; compact the Codex thread first", len(view.Prompt), PromptMaxBytes))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), p.timeout())
	defer cancel()

	p.Dirs().Set(view.Session, view.Workspace)
	id, created, err := p.Board().Register(Profile{Log: p.Log, Tools: in.Tools}, view)

	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	// Remember what this response answered, so a later turn that names it as
	// `previous_response_id` is rendered with this conversation in front.
	p.Store.Record(id, view.Items, view.Session)
	if created {
		// The event recipient needs this task's own handle, so it can read the task
		// and deliver its answer without a paste. The task id names the task; the
		// handle authorizes it, and it is minted before the event is sent.
		if p.Turns != nil {
			if handle, root, err := p.Turns.MintTurn(id, view.Workspace); err != nil {
				p.logf("turn %s: no task grant for the event recipient: %v", id, err)
			} else {
				p.Board().SetTurn(id, handle, root, turnBlock(p.toolsEndpoint(), handle))
			}
		}
		if p.Publisher != nil {
			// The subscribed chat starts this turn by itself: it receives
			// task.ready, reads the task with task_context and answers with
			// task_deliver. A failure here is recorded, never swallowed into a
			// silent wait.
			reached := p.Publisher(id, view.Workspace)
			p.Board().Dispatch(id, reached)
			if reached > 0 {
				p.logf("turn %s: task.ready published to %d subscription(s) (%s)", id, reached, view.Workspace)
			} else {
				p.logf("turn %s: no MCP Events subscription received task.ready; the labelled manual handoff is the only path for this turn", id)
			}
		} else {
			p.Board().NoteDispatch(id, "MCP Events is off in this provider")
		}
	}

	s := &sink{w: w, stream: in.Stream, model: in.Model, id: id, broker: p.Harness, turn: p.Turns, toolsURL: p.toolsEndpoint(),
		compact: in.Compact, conversation: view.Items}
	// The harness path (native tools for the Web conversation) or a turn that
	// declared no tools: either way Codex must not be told it has a tool
	// surface this backend will never dispatch.
	s.toolsOff = p.Harness != nil || in.ToolChoice == "none"
	if f, ok := w.(http.Flusher); ok {
		s.flusher = f
	}
	if err := s.drive(ctx, p.Board(), id); err != nil {
		p.Board().Cancel(id, err.Error())
		s.fail(err.Error())
		return
	}
	p.logf("turn %s: %s", id, s.ending)
}

// ---- response emission ----

// sink emits either an SSE stream or one buffered JSON response. Headers are
// written on the first event, so a refusal before any output is still a plain
// HTTP error Codex can report.
type sink struct {
	w        http.ResponseWriter
	stream   bool
	model    string
	id       string
	started  bool
	textSeen bool
	msgID    string
	textIdx  int
	text     strings.Builder
	items    []map[string]any
	flusher  http.Flusher
	ending   string
	seq      int
	toolsOff bool // Codex's tools were withheld, so their calls are echoed back locally
	// broker runs a tool call the Web conversation asked for. When it is set the
	// call never reaches Codex: its result goes back to the Web task, so one
	// turn can read, write and test through several rounds.
	broker Harness
	grant  string
	turn   TurnBridge
	notes  []string
	// compact turns the answer into replacement history; conversation is the
	// thread it was rendered from, so the retained messages match the summary.
	compact bool
	// summary keeps the compaction answer across closeText, which clears the
	// message builder every round.
	summary      strings.Builder
	conversation []map[string]any
	// toolsURL is where this provider serves a turn's tools, or "".
	toolsURL string
}

func (s *sink) emit(event string, v any) {
	if !s.stream {
		return
	}
	if !s.started {
		h := s.w.Header()
		h.Set("Content-Type", "text/event-stream")
		h.Set("Cache-Control", "no-cache")
		h.Set("X-Accel-Buffering", "no")
		s.w.WriteHeader(http.StatusOK)
		s.started = true
		s.emit("response.created", map[string]any{
			"response": map[string]any{"id": s.id, "object": "response", "status": "in_progress", "model": s.model, "output": []any{}},
		})
	}
	// Codex deserializes each data line as the typed event, so a frame carries
	// its own `type` and the response-scoped sequence number; a frame missing
	// either is dropped and the turn reports "Reconnecting".
	b, _ := json.Marshal(withType(v, event, s.seq))
	s.seq++
	fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", event, b)
	if s.flusher != nil {
		s.flusher.Flush()
	}
}

// withType stamps the two fields the Responses stream schema requires at the
// top level of every event payload.
func withType(v any, kind string, seq int) map[string]any {
	m, ok := v.(map[string]any)
	if !ok {
		return map[string]any{"type": kind, "sequence_number": seq, "value": v}
	}
	out := make(map[string]any, len(m)+2)
	for k, x := range m {
		out[k] = x
	}
	out["type"], out["sequence_number"] = kind, seq
	return out
}

// textOut appends assistant text, emitting one message item per contiguous run.
func (s *sink) textOut(add string) {
	if !s.textSeen {
		s.textSeen = true
		s.msgID = "msg_" + randomID()
		s.textIdx = len(s.items)
		s.items = append(s.items, map[string]any{
			"type": "message", "id": s.msgID, "role": "assistant", "status": "in_progress",
			"content": []any{map[string]any{"type": "output_text", "text": add, "annotations": []any{}}},
		})
		s.emit("response.output_item.added", map[string]any{"output_index": s.textIdx, "item": s.items[s.textIdx]})
		s.emit("response.content_part.added", map[string]any{
			"item_id": s.msgID, "output_index": s.textIdx, "content_index": 0,
			"part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}},
		})
	} else {
		s.items[s.textIdx]["content"] = []any{map[string]any{"type": "output_text", "text": s.text.String() + add, "annotations": []any{}}}
	}
	s.text.WriteString(add)
	if s.compact {
		s.summary.WriteString(add)
	}
	s.emit("response.output_text.delta", map[string]any{
		"item_id": s.msgID, "output_index": s.textIdx, "content_index": 0, "delta": add,
	})
}

// closeText finishes the open message item. The content_part.done frame is
// what makes Codex commit the part; without it the message renders truncated.
func (s *sink) closeText() {
	if !s.textSeen {
		return
	}
	full := s.text.String()
	part := map[string]any{"type": "output_text", "text": full, "annotations": []any{}}
	item := s.items[s.textIdx]
	item["status"] = "completed"
	item["content"] = []any{part}
	s.emit("response.output_text.done", map[string]any{
		"item_id": s.msgID, "output_index": s.textIdx, "content_index": 0, "text": full,
	})
	s.emit("response.content_part.done", map[string]any{
		"item_id": s.msgID, "output_index": s.textIdx, "content_index": 0, "part": part,
	})
	s.emit("response.output_item.done", map[string]any{"output_index": s.textIdx, "item": item})
	s.textSeen = false
	s.text.Reset()
}

// callOut emits one function_call item for Codex to execute.
// callOut emits one function_call item. When Codex's tool surface was withheld
// (the harness path) the item names a name Codex never registered, so Codex
// echoes it back as an unknown tool instead of running it twice.
func (s *sink) callOut(c *call) {
	s.closeText()
	idx := len(s.items)
	name := c.name
	if s.toolsOff && !s.builtin(name) {
		name = "cwl_" + name
	}
	item := map[string]any{
		"type": "function_call", "id": c.id, "call_id": c.callID, "name": name,
		"arguments": string(c.args), "status": "completed",
	}
	s.items = append(s.items, item)
	s.emit("response.output_item.added", map[string]any{"output_index": idx, "item": item})
	s.emit("response.output_item.done", map[string]any{"output_index": idx, "item": item})
}

// builtin reports the tool names Codex implements itself rather than in its
// request's tool list, so a Web turn may always ask for them.
func (s *sink) builtin(name string) bool {
	switch name {
	case "exec_command", "write_stdin", "apply_patch", "view_image":
		return true
	}
	return false
}

// runCall executes one brokered tool call and renders the result the Web
// conversation reads. A refusal or a failed tool is text, never a silent drop:
// the conversation must be able to see why nothing happened.
func (s *sink) runCall(ctx context.Context, b *Board, id string, c *call) string {
	if s.grant == "" {
		g, err := s.broker.AcquireIn(ctx, id, b.WorkspaceOf(id))
		if err != nil {
			return "[tool " + c.name + " refused] " + err.Error()
		}
		s.grant = g.Capability
	}
	want := strings.TrimPrefix(c.name, "cwl_")
	var args map[string]any
	if err := json.Unmarshal(c.args, &args); err != nil {
		return "[tool " + c.name + " failed] arguments are not a JSON object: " + err.Error()
	}
	res, err := s.broker.Invoke(ctx, s.grant, want, args)
	if err != nil {
		// A pending approval is not a failure of the turn: say what the operator
		// must decide, then let the task wait for the next round.
		return "[tool " + c.name + " not run yet] " + err.Error()
	}
	return "[tool " + c.name + " result]\n" + renderToolResult(res)
}

// renderToolResult keeps the tool's own answer verbatim, bounded: it is the
// evidence the conversation reasons about.
func renderToolResult(res *ToolResult) string {
	if res == nil {
		return "(no output)"
	}
	out := res.Output
	if res.Error {
		out = "error: " + out
	}
	const max = 20000
	if len(out) > max {
		return out[:max] + "\n…(truncated)"
	}
	return out
}

func (s *sink) complete(status string) {
	if s.compact {
		// A compaction answer is written after the history is rebuilt; sending it
		// now would report the raw summary as the turn's output.
		s.closeText()
		s.ending = status
		return
	}
	s.closeText()
	s.ending = status
	if !s.stream {
		writeJSON(s.w, http.StatusOK, s.response(status))
		return
	}
	s.emit("response.completed", map[string]any{"response": s.response(status)})
}

func (s *sink) response(status string) map[string]any {
	out := []any{}
	for _, it := range s.items {
		out = append(out, it)
	}
	m := map[string]any{
		"id": s.id, "object": "response", "status": status, "model": s.model, "output": out,
		// No token accounting exists for a Web conversation; zero here means
		// "not measured", never "no usage".
		"usage": nil,
	}
	if s.toolsOff {
		m["tools"] = []any{}
	}
	return m
}

func (s *sink) fail(msg string) {
	s.ending = "failed"
	if s.started && s.stream {
		s.emit("response.failed", map[string]any{
			"response": map[string]any{"id": s.id, "object": "response", "status": "failed", "model": s.model,
				"error": map[string]any{"code": "web_handoff_failed", "message": msg}},
		})
		return
	}
	writeErr(s.w, http.StatusServiceUnavailable, msg)
}

// drive mirrors the task into the Codex response until the Web conversation
// answers, asks for a tool, or ends. A compaction turn keeps only the summary
// and the recent user messages: that is the history Codex installs next.
func (s *sink) drive(ctx context.Context, b *Board, id string) error {
	if err := s.driveTurn(ctx, b, id); err != nil {
		return err
	}
	if s.compact {
		s.closeText()
		summary := strings.TrimSpace(s.summary.String())
		if summary == "" {
			return errors.New("the Web conversation returned no summary, so the thread was not compacted")
		}
		s.items = compactOutput(s.conversation, summary)
		// The raw summary is scaffolding for the rebuilt history, not output.
		s.closeText()
		s.text.Reset()
		s.textSeen = false
		if !s.stream {
			writeJSON(s.w, http.StatusOK, s.response("completed"))
			return nil
		}
		s.emit("response.completed", map[string]any{"response": s.response("completed")})
		return nil
	}
	return nil
}

// driveTurn is the round loop: drain prose, run or forward tool calls, and wait.
func (s *sink) driveTurn(ctx context.Context, b *Board, id string) error {
	// The handle exists before the prompt is rendered, so the first request the
	// conversation makes already names its own turn and its own workspace. It is
	// a tool argument, not a bearer: the connector's Authorization header cannot
	// be changed from a prompt, and the operator installed it once.
	auto := false
	if s.turn != nil {
		// A handle minted before the event was published already names this turn;
		// re-minting would replace the grant the recipient holds.
		if t, ok := b.Task(id); ok && t.TurnHandle != "" {
			auto = s.toolsURL != ""
		} else if handle, root, err := s.turn.MintTurn(id, b.WorkspaceOf(id)); err != nil {
			s.notes = append(s.notes, "tools: "+err.Error())
		} else {
			b.SetTurn(id, handle, root, turnBlock(s.toolsURL, handle))
			auto = s.toolsURL != ""
		}
	}
	deadline := time.Now().Add(ClaimTTL)
	// manualGrace bounds the wait when no subscription was ever handed this
	// task. Waiting the full claim window in that state is the silent hang the
	// operator reported, so the blocker is named inside Codex instead.
	manualGrace := time.Now().Add(manualDispatchGrace)
	for {
		t, ok := b.Task(id)
		if !ok {
			return errors.New("the task disappeared before the Web conversation answered")
		}
		// PROCESSING means the recipient already read the task: its grant works,
		// so a delivery this provider cannot prove is not a stall.
		if !t.Dispatched && t.State == "new" && t.Answer == "" && time.Now().After(manualGrace) {
			note := t.DispatchNote
			if note == "" {
				note = "no live MCP Events subscription"
			}
			return fmt.Errorf("automatic Web dispatch is unavailable for this turn: %s. Subscribe once from a ChatGPT Work chat (`cwl events show` prints the steps), or use `cwl web claim %s`", note, id)
		}
		if !auto && t.State == "new" && t.Answer == "" && time.Now().After(deadline) {
			return fmt.Errorf("nothing claimed task %s in %s: in a terminal run `cwl web claim %s`, or open the dashboard", id, ClaimTTL, id)
		}
		if t.State == "failed" {
			return errors.New(t.Answer)
		}
		// Texts hands over only what Codex has not seen, so each round adds its
		// own prose once, whatever number of rounds the task runs. A blank piece
		// is not prose: it must not become an empty answer.
		for _, p := range b.Texts(id) {
			if strings.TrimSpace(p) != "" {
				s.textOut(p)
			}
		}
		task, calls := b.Claimed(id)
		if len(calls) > 0 {
			if s.broker == nil {
				for _, c := range calls {
					s.callOut(c)
				}
				s.complete("completed")
				return nil
			}
			// Full Harness: the provider owns the tool, so it runs the call here
			// and hands the result back to the same Web task. Codex sees only the
			// final prose, which is what a single Responses turn can carry.
			for _, c := range calls {
				out := s.runCall(ctx, b, id, c)
				b.Push(id, Piece{Kind: "text", Text: out})
			}
			continue
		}
		if auto && task.State != "done" && task.State != "delivered" {
			// The conversation runs its own tools over its own capability; a round
			// with nothing queued is not the end. Only task_deliver, or the
			// operator's finish, completes the turn.
			continue
		}
		if task.State == "done" {
			// The answer may have landed between the drain above and this state
			// read: one more drain, so a delivered turn never reports empty.
			for _, p := range b.Texts(id) {
				if strings.TrimSpace(p) != "" {
					s.textOut(p)
				}
			}
			if len(s.items) == 0 {
				if task.Answer == "" {
					return fmt.Errorf("the ChatGPT Web turn ended without an answer, so nothing was sent to Codex%s", notesSuffix(s.notes))
				}
				s.textOut(task.Answer)
			}
			s.complete("completed")
			b.Delivered(id)
			return nil
		}
		if task.State == "delivered" {
			// This request is a retry of a turn Codex already saw finish. The
			// undelivered-text cursor is per task, so a second request for it finds
			// nothing to drain: answering nothing would look like an empty model
			// reply and Codex would retry forever. The recorded answer is the
			// answer to every request for this turn.
			if len(s.items) == 0 && strings.TrimSpace(task.Answer) != "" {
				s.textOut(task.Answer)
			}
			s.complete("completed")
			return nil
		}
		select {
		case <-ctx.Done():
			if t.DispatchNote != "" && t.State == "new" {
				return fmt.Errorf("the Codex turn timed out waiting for the Web conversation; automatic dispatch: %s", t.DispatchNote)
			}
			return errors.New("the Codex turn was cancelled while waiting for the Web conversation")
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// turnViewWith builds what a conversation receives. harness selects which tool
// protocol the prompt describes: the real MCP surface, or the labelled text
// fallback for a session that has none. prev resolves `previous_response_id` to
// the conversation that response answered; nil keeps this turn self-contained.
func turnViewWith(in request, harness bool, prev func(string) ([]map[string]any, bool)) (TurnView, error) {
	var before []map[string]any
	if prev != nil && in.PreviousResponseID != "" {
		before, _ = prev(in.PreviousResponseID)
	}
	full, items, err := renderPrompt(in, harness, before)
	if err != nil {
		return TurnView{}, err
	}
	owner := ownerOf(in.Metadata)
	return TurnView{
		Owner: owner, Session: sessionOf(in), Workspace: workspaceOf(owner, in),
		Key: turnKey(in), Prompt: full, Items: items,
	}, nil
}

// sessionOf is the Codex conversation id, the identity a harness capability is
// bound to: every turn of one Codex session resolves to one workspace.
func sessionOf(in request) string {
	if tm := turnMeta(in.ClientMetadata); tm != nil {
		if v, _ := tm["thread_id"].(string); v != "" {
			return v
		}
		if v, _ := tm["session_id"].(string); v != "" {
			return v
		}
	}
	return ""
}

// turnMeta decodes Codex's own turn metadata. In 0.172 the session and
// workspace facts live in `client_metadata.x-codex-turn-metadata`, not in the
// old `metadata` field.
func turnMeta(cm map[string]any) map[string]any {
	raw, ok := cm["x-codex-turn-metadata"].(string)
	if !ok || raw == "" {
		return nil
	}
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil {
		return nil
	}
	return m
}

// turnKey is the id Codex reports for this turn, used only to recognise a
// retried request. It is never an authorization: the task is still reachable by
// its own unguessable id.
//
// Codex 0.172 sends the id twice: flat `client_metadata.turn_id` and the same
// value inside `x-codex-turn-metadata`. Reading only the nested copy made a
// retried request register a second task for one turn, which is the duplicate
// pending-task defect the operator saw. The flat field is read first.
func turnKey(in request) string {
	for _, k := range []string{"turn_id", "client_turn_id", "request_id", "call_id"} {
		if v, _ := in.ClientMetadata[k].(string); v != "" {
			return v
		}
	}
	if tm := turnMeta(in.ClientMetadata); tm != nil {
		for _, k := range []string{"turn_id", "root_turn_id", "call_id", "request_id", "response_id"} {
			if v, _ := tm[k].(string); v != "" {
				return v
			}
		}
	}
	return ""
}

// workspaceOf resolves the absolute directory this turn belongs to: Codex's own
// reported directory first (0.172 lists the working tree under `workspaces`),
// then the provider's launch record for that session. A resolved path is not
// authorization: the broker checks it against the operator's trusted roots
// before serving any tool, and a model-supplied path is never trusted.
func workspaceOf(owner string, in request) string {
	if filepath.IsAbs(owner) {
		return filepath.Clean(owner)
	}
	// Codex's own environment context carries the working directory. It is the
	// most precise source and needs no state: 0.172 sends it in the first user
	// message of every turn.
	if dir := cwdOf(in.Input); dir != "" {
		return dir
	}
	cm := in.ClientMetadata
	if tm := turnMeta(cm); tm != nil {
		if dirs, ok := tm["workspaces"].(map[string]any); ok {
			var abs []string
			for dir := range dirs {
				if filepath.IsAbs(dir) {
					abs = append(abs, filepath.Clean(dir))
				}
			}
			sort.Strings(abs)
			if len(abs) > 0 {
				return abs[0]
			}
		}
	}
	return ""
}

// cwdOf reads the working directory out of Codex's environment context, which
// 0.172 sends as text inside the turn input. A relative or absent value yields
// "" so the caller falls through; JSON escapes `<`, so the input is decoded
// rather than scanned.
func cwdOf(input json.RawMessage) string {
	if len(input) == 0 {
		return ""
	}
	var items []struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(input, &items) != nil {
		return ""
	}
	for _, it := range items {
		for _, c := range it.Content {
			const open, close = "<cwd>", "</cwd>"
			i := strings.Index(c.Text, open)
			if i < 0 {
				continue
			}
			rest := c.Text[i+len(open):]
			j := strings.Index(rest, close)
			if j < 0 {
				continue
			}
			if dir := strings.TrimSpace(rest[:j]); filepath.IsAbs(dir) {
				return filepath.Clean(dir)
			}
		}
	}
	return ""
}

// ownerOf reads the identity Codex reports for the session, for the operator.
func ownerOf(m map[string]string) string {
	for _, k := range []string{"session_name", "thread_name", "session_id", "cwd"} {
		if v := strings.TrimSpace(m[k]); v != "" {
			return v
		}
	}
	return "codex"
}

// renderPrompt turns the Responses input into the text a person pastes into
// ChatGPT. It keeps instructions, the transcript and tool results; images are
// named and their bytes are never copied.
//
// harness says whether this session has a native MCP surface. Exactly one tool
// protocol is described: the connector's tools, or — when there is none — the
// text `tool_call` line as a labelled fallback.
func renderPrompt(in request, harness bool, before []map[string]any) (string, []map[string]any, error) {
	var b strings.Builder
	b.WriteString("You are my coding partner, continuing a Codex task in my own workspace.\n")
	if harness {
		b.WriteString("The tool calls you make through your connected `cwl` MCP connector run on my machine;\n")
		b.WriteString("their results come back in the next message. Never claim you ran something you did\n")
		b.WriteString("not see in a tool result. Finish with prose only: the prose is the answer.\n\n")
	} else {
		b.WriteString("This session has no tool connector, so every action goes through my terminal.\n")
		b.WriteString("Ask for one command per reply by writing a line like\n")
		b.WriteString("`tool_call <name> {\"argument\": ...}`; I run it and send the result back.\n")
		b.WriteString("Text in a reply that also carries a tool call is not passed on, so finish with prose only.\n")
		b.WriteString("Never claim you ran something you did not see in a tool result.\n\n")
	}
	if strings.TrimSpace(in.Instructions) != "" {
		b.WriteString("## Codex harness instructions\n")
		b.WriteString(strings.TrimSpace(in.Instructions))
		b.WriteString("\n\n")
	}
	items := before
	if len(in.Input) > 0 {
		var s string
		var delta []map[string]any
		if json.Unmarshal(in.Input, &s) == nil {
			delta = append(delta, map[string]any{"role": "user", "content": s})
		} else if err := json.Unmarshal(in.Input, &delta); err != nil {
			return "", nil, errors.New("input must be a string or an array of items")
		}
		items = append(items, delta...)
	}
	if in.Compact {
		// A compaction turn asks for a checkpoint, not for the task.
		b.WriteString("## Context checkpoint\n")
		b.WriteString(compactTaskText + "\n")
	}
	b.WriteString("## Task\n")
	for _, it := range items {
		typ, _ := it["type"].(string)
		switch typ {
		case "compaction", "compaction_summary", "context_compaction":
			// A replayed summary is the thread's only memory after compaction; an
			// empty one is codex-rs's local marker and carries no text.
			enc, _ := it["encrypted_content"].(string)
			if typ == "context_compaction" && enc == "" {
				continue
			}
			b.WriteString("\n### summary of the earlier conversation\n" + compactionText(enc) + "\n")
		case "function_call":
			name, _ := it["name"].(string)
			args, _ := it["arguments"].(string)
			b.WriteString("\n[tool call " + name + "]\n" + args + "\n")
		case "function_call_output", "custom_tool_call_output":
			out, _ := it["output"].(string)
			b.WriteString("\n[tool result from my machine]\n" + out + "\n")
		default:
			role, _ := it["role"].(string)
			if txt := itemText(it); txt != "" {
				b.WriteString("\n### " + roleOr(role) + "\n" + txt + "\n")
			}
		}
	}
	if strings.TrimSpace(b.String()) == "" {
		return "", nil, errors.New("this turn carries no prompt text to hand over")
	}
	return b.String(), items, nil
}

func roleOr(role string) string {
	return role
}

// itemText renders a message or content item as text. Images are named: their
// bytes are never copied into a paste buffer.
func itemText(it map[string]any) string {
	if s, ok := it["text"].(string); ok && s != "" {
		return s
	}
	// Responses accepts `content` as a plain string, which is what a one-line
	// turn from Codex looks like.
	if s, ok := it["content"].(string); ok {
		return s
	}
	content, ok := it["content"].([]any)
	if !ok {
		return ""
	}
	var parts []string
	for _, c := range content {
		m, ok := c.(map[string]any)
		if !ok {
			continue
		}
		switch t, _ := m["type"].(string); t {
		case "input_file":
			ref, _ := m["file_id"].(string)
			if ref == "" {
				ref, _ = m["filename"].(string)
			}
			if ref == "" {
				ref = "?"
			}
			parts = append(parts, "[a file was attached: "+ref+"; cwl does not copy its bytes]")
		case "input_image", "image":
			// Attachments are part of the turn. cwl copies only small, well-formed
			// images it can name honestly; anything else is stated, not guessed.
			if u, _ := m["image_url"].(string); inlineImageOK(u) {
				parts = append(parts, u)
				continue
			}
			parts = append(parts, "[an image was attached but its bytes were not copied; attach it in the Web chat]")

		case "refusal":
			if s, _ := m["refusal"].(string); s != "" {
				parts = append(parts, s)
			}
		default:
			if s, _ := m["text"].(string); s != "" {
				parts = append(parts, s)
			}
		}
	}
	return strings.Join(parts, "\n")
}

// ---- control plane, driven by `cwl web` and the dashboard ----

func (p *Provider) tasks(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"tasks": p.Board().Tasks()})
}

func (p *Provider) claim(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		writeErr(w, http.StatusBadRequest, "id is required")
		return
	}
	t, err := p.Board().Claim(id)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": t, "prompt": t.Prompt})
}

func (p *Provider) push(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID   string          `json:"id"`
		Turn json.RawMessage `json:"turn"`
		Text string          `json:"text"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var piece Piece
	var err error
	switch {
	case len(in.Turn) > 0:
		piece, err = ParsePiece(in.Turn)
	case in.Text != "":
		piece, err = ParsePiece([]byte(strconvQuote(in.Text)))
	default:
		writeErr(w, http.StatusBadRequest, "send `turn` with ChatGPT's JSON output, or `text`")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	t, err := p.Board().Push(in.ID, piece)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": t, "accepted": piece.Kind})
}

func (p *Provider) finish(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID     string `json:"id"`
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	t, err := p.Board().Finish(in.ID, in.Reason)
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": t})
}

func (p *Provider) cancel(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID     string `json:"id"`
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if in.ID == "" {
		writeErr(w, http.StatusBadRequest, "id is required")
		return
	}
	if !p.Board().Cancel(in.ID, orDefault(in.Reason, "cancelled by the operator")) {
		writeErr(w, http.StatusNotFound, "no such task")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// cancelRoute serves POST /v1/responses/{id}/cancel, the standard cancellation.
func (p *Provider) cancelRoute(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/v1/responses/")
	if !strings.HasSuffix(rest, "/cancel") || r.Method != http.MethodPost {
		writeErr(w, http.StatusNotFound, "use POST /v1/responses/{id}/cancel")
		return
	}
	id := strings.TrimSuffix(rest, "/cancel")
	if !p.Board().Cancel(id, "cancelled by Codex") {
		writeErr(w, http.StatusNotFound, "no such response")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "cancelled"})
}

// promptPage shows a paste-ready prompt in the browser, for an operator who
// would rather copy from a page than a terminal.
func (p *Provider) promptPage(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/prompt/")
	t, err := p.Board().Claim(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	// The harness note states the actual authority this turn has: the broker
	// checks the root, so telling the model "no" in the prompt is not enough,
	// and telling it "yes" in a root it does not have would be a lie.
	harness := ""
	if p.Harness != nil && t.Workspace != "" {
		harness = "<p>Tools: <b>enabled</b> for <code>" + html.EscapeString(t.Workspace) +
			"</code>. Call them with the <code>cwl_</code> prefix; the broker refuses anything outside a trusted root.</p>"
	} else if p.Harness != nil {
		harness = "<p>Tools: <b>off this turn</b> — Codex reported no workspace for it, so the broker grants nothing.</p>"
	} else {
		harness = "<p>Tools: <b>off</b> — the Full Harness is disabled; this is a text handoff.</p>"
	}
	fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>cwl task %s</title>
<style>body{font:14px/1.5 system-ui;margin:2rem}textarea{width:100%%;height:60vh;font:12px/1.4 ui-monospace}code{background:#eee}</style>
<h1>Task %s</h1><p>owner <code>%s</code> · workspace <code>%s</code> · %s</p>
%s
<p>Open <a href="https://chatgpt.com/" target="_blank" rel="noreferrer">ChatGPT</a>, <b>%s</b>, paste, pick your model and effort, then send.</p>
<textarea readonly>%s</textarea>
<p>Then hand the answer back with <code>cwl web push %s --file answer.txt</code>.</p>`,
		html.EscapeString(t.ID), html.EscapeString(t.ID), html.EscapeString(t.Owner),
		html.EscapeString(t.Workspace), harness, html.EscapeString(t.State), chatAction(t.State),
		html.EscapeString(t.Prompt), html.EscapeString(t.ID))
}

func chatAction(state string) string {
	if state == "new" || state == "failed" {
		return "start a new chat"
	}
	return "go back to the same conversation"
}

// ---- full harness broker ----

func (p *Provider) harnessAcquire(w http.ResponseWriter, r *http.Request) {
	if p.Harness == nil {
		writeErr(w, http.StatusNotFound, "the Full Harness broker is off; enable it in the dashboard (Settings → Harness) and restart the provider")
		return
	}
	var in struct {
		Task string `json:"task"`
		Dir  string `json:"dir"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	dir := in.Dir
	if dir == "" {
		dir = p.Dirs().Get(in.Task)
	}
	g, err := p.Harness.AcquireIn(r.Context(), in.Task, dir)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (p *Provider) harnessInvoke(w http.ResponseWriter, r *http.Request) {
	if p.Harness == nil {
		writeErr(w, http.StatusNotFound, "the Full Harness broker is off")
		return
	}
	var in struct {
		Capability string         `json:"capability"`
		Tool       string         `json:"tool"`
		Arguments  map[string]any `json:"arguments"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := p.Harness.Invoke(r.Context(), in.Capability, in.Tool, in.Arguments)
	if err != nil {
		writeErr(w, http.StatusForbidden, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (p *Provider) harnessRelease(w http.ResponseWriter, r *http.Request) {
	if p.Harness == nil {
		writeErr(w, http.StatusNotFound, "the Full Harness broker is off")
		return
	}
	var in struct {
		Capability string `json:"capability"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"released": p.Harness.Release(in.Capability)})
}

// harnessApprovals lists the side effects the Web conversation must decide.
func (p *Provider) harnessApprovals(w http.ResponseWriter, r *http.Request) {
	if p.Harness == nil {
		writeErr(w, http.StatusNotFound, "the Full Harness broker is off")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pending": p.Harness.Pending(r.URL.Query().Get("capability"))})
}

// harnessApproval records one allow/deny answer.
func (p *Provider) harnessApproval(w http.ResponseWriter, r *http.Request) {
	if p.Harness == nil {
		writeErr(w, http.StatusNotFound, "the Full Harness broker is off")
		return
	}
	var in struct {
		Capability string `json:"capability"`
		ID         string `json:"id"`
		Allow      bool   `json:"allow"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if !p.Harness.Decide(in.Capability, in.ID, in.Allow) {
		writeErr(w, http.StatusConflict, "that request is gone, already answered or past its window")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (p *Provider) harnessState(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"enabled": p.Harness != nil})
}

// ---- helpers ----

func (p *Provider) logf(format string, args ...any) {
	if p.Log != nil {
		p.Log(fmt.Sprintf(format, args...))
	}
}

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<20))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func orDefault(v, d string) string {
	if strings.TrimSpace(v) == "" {
		return d
	}
	return v
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": map[string]any{"message": msg, "type": "invalid_request_error", "code": http.StatusText(code)}})
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

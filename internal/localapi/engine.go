package localapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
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
const Version = "0.6.0"

// DefaultTimeout bounds one turn's wait for the operator.
const DefaultTimeout = 15 * time.Minute

// Provider serves the Responses protocol for the ChatGPT Web handoff. It holds
// its own loopback bearer — never a ChatGPT or Codex credential — and performs
// no inference: every turn waits for the operator's real Web conversation.
type Provider struct {
	Token string
	// Settings returns the current configuration, read per request so a
	// dashboard edit applies without a restart.
	Settings func() Settings
	Log      func(string)
	// Harness brokers native tools for the Web conversation; nil serves none.
	Harness Harness

	board *Board
	once  sync.Once
}

// Harness is the capability broker behind /harness/*. It is an interface so the
// provider package stays free of the tool server it brokers.
type Harness interface {
	Acquire(ctx context.Context, task string) (*Grant, error)
	Invoke(ctx context.Context, capability, tool string, args map[string]any) (*ToolResult, error)
	Release(capability string) bool
	Pending(capability string) []any
	Decide(capability, id string, allow bool) bool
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

// Settings is what the provider needs from the saved configuration.
type Settings struct {
	// Timeout bounds one turn's wait for the operator; 0 means the default.
	Timeout time.Duration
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

// Catalog is the fixed Web catalog: one backend, nothing to discover.
func (p *Provider) Catalog(context.Context) Catalog { return WebCatalog() }

// Invalidate exists for callers that cache catalogs; nothing is cached here.
func (p *Provider) Invalidate() {}

// Handler is the whole surface.
func (p *Provider) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/models", p.auth(p.models))
	mux.HandleFunc("/v1/responses", p.auth(p.responses))
	mux.HandleFunc("/v1/responses/", p.auth(p.cancelRoute))
	mux.HandleFunc("/control/tasks", p.auth(p.tasks))
	mux.HandleFunc("/control/claim", p.auth(p.claim))
	mux.HandleFunc("/control/push", p.auth(p.push))
	mux.HandleFunc("/control/finish", p.auth(p.finish))
	mux.HandleFunc("/control/cancel", p.auth(p.cancel))
	mux.HandleFunc("/prompt/", p.auth(p.promptPage))
	mux.HandleFunc("/harness/acquire", p.auth(p.harnessAcquire))
	mux.HandleFunc("/harness/invoke", p.auth(p.harnessInvoke))
	mux.HandleFunc("/harness/release", p.auth(p.harnessRelease))
	mux.HandleFunc("/harness/state", p.auth(p.harnessState))
	mux.HandleFunc("/harness/approvals", p.auth(p.harnessApprovals))
	mux.HandleFunc("/harness/approval", p.auth(p.harnessApproval))
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "provider": "codex-web-lite", "version": Version,
			"backend": BackendName, "inference": "none", "tasks": len(p.Board().Tasks()),
		})
	})
	return mux
}

// auth requires the provider's own bearer on every route, `?token=` included so
// a shell one-liner can drive a task.
func (p *Provider) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := headerToken(r)
		if tok == "" {
			tok = r.URL.Query().Get("token")
		}
		if !p.tokenOK(tok) {
			writeErr(w, http.StatusUnauthorized, "invalid or missing provider token: this endpoint accepts only the cwl provider key from the OS keystore")
			return
		}
		next(w, r)
	}
}

func (p *Provider) tokenOK(tok string) bool {
	if tok == "" || len(tok) != len(p.Token) {
		return false
	}
	var diff byte
	for i := range tok {
		diff |= tok[i] ^ p.Token[i]
	}
	return diff == 0
}

func headerToken(r *http.Request) string {
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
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

// request is the subset of the Responses body this provider reads. Nothing is
// forwarded anywhere: the fields become the handoff prompt.
type request struct {
	Model        string            `json:"model"`
	Stream       bool              `json:"stream"`
	Input        json.RawMessage   `json:"input"`
	Instructions string            `json:"instructions"`
	Metadata     map[string]string `json:"metadata"`
}

// responses hands one turn over and streams the Web answer back.
func (p *Provider) responses(w http.ResponseWriter, r *http.Request) {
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
	if _, err := p.Catalog(r.Context()).Resolve(in.Model); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error()+"; run `cwl codex install` then restart Codex")
		return
	}
	view, err := turnView(in)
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

	id, err := p.Board().Register(Profile{Log: p.Log}, view)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	p.logf("turn %s: waiting for the operator to claim the Web handoff (%s)", id, view.Owner)

	s := &sink{w: w, stream: in.Stream, model: in.Model, id: id}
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
	b, _ := json.Marshal(v)
	fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", event, b)
	if s.flusher != nil {
		s.flusher.Flush()
	}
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
	s.emit("response.output_text.delta", map[string]any{
		"item_id": s.msgID, "output_index": s.textIdx, "content_index": 0, "delta": add,
	})
}

// closeText finishes the open message item.
func (s *sink) closeText() {
	if !s.textSeen {
		return
	}
	s.items[s.textIdx]["status"] = "completed"
	s.emit("response.output_text.done", map[string]any{
		"item_id": s.msgID, "output_index": s.textIdx, "content_index": 0, "text": s.text.String(),
	})
	s.emit("response.output_item.done", map[string]any{"output_index": s.textIdx, "item": s.items[s.textIdx]})
	s.textSeen = false
	s.text.Reset()
}

// callOut emits one function_call item for Codex to execute.
func (s *sink) callOut(c *call) {
	s.closeText()
	idx := len(s.items)
	item := map[string]any{
		"type": "function_call", "id": c.id, "call_id": c.callID, "name": c.name,
		"arguments": string(c.args), "status": "completed",
	}
	s.items = append(s.items, item)
	s.emit("response.output_item.added", map[string]any{"output_index": idx, "item": item})
	s.emit("response.output_item.done", map[string]any{"output_index": idx, "item": item})
}

func (s *sink) complete(status string) {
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
	return map[string]any{
		"id": s.id, "object": "response", "status": status, "model": s.model, "output": out,
		"usage": map[string]any{"input_tokens": 0, "output_tokens": 0, "total_tokens": 0},
	}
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
// answers, asks for a tool, or ends.
func (s *sink) drive(ctx context.Context, b *Board, id string) error {
	deadline := time.Now().Add(ClaimTTL)
	flushed := 0 // text pieces already emitted for this response
	for {
		t, ok := b.Task(id)
		if !ok {
			return errors.New("the task disappeared before the Web conversation answered")
		}
		if t.State == "new" && t.Answer == "" && time.Now().After(deadline) {
			return fmt.Errorf("nothing claimed task %s in %s: in a terminal run `cwl web claim %s`, or open the dashboard", id, ClaimTTL, id)
		}
		if t.State == "failed" {
			return errors.New(t.Answer)
		}
		// Only text added after the last tool round belongs to this response;
		// the previous round was already answered and must not be repeated.
		texts := b.Texts(id)
		for _, p := range texts[flushed:] {
			s.textOut(p)
		}
		flushed = len(texts)
		task, calls := b.Claimed(id)
		if len(calls) > 0 {
			for _, c := range calls {
				s.callOut(c)
			}
			s.complete("completed")
			return nil
		}
		if task.State == "done" {
			if len(s.items) == 0 {
				return errors.New("the ChatGPT Web turn ended without an answer, so nothing was sent to Codex")
			}
			s.complete("completed")
			b.Delivered(id)
			return nil
		}
		if task.State == "delivered" {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("the Codex turn was cancelled while waiting for the Web conversation")
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// turnView builds what a conversation receives.
func turnView(in request) (TurnView, error) {
	full, err := renderPrompt(in)
	if err != nil {
		return TurnView{}, err
	}
	return TurnView{Owner: ownerOf(in.Metadata), Workspace: workspaceOf(in.Metadata), Prompt: full}, nil
}

// ownerOf and workspaceOf read Codex's metadata, the honest identity of the
// task a Web conversation is answering.
func ownerOf(m map[string]string) string {
	for _, k := range []string{"session_name", "thread_name", "session_id", "cwd"} {
		if v := strings.TrimSpace(m[k]); v != "" {
			return v
		}
	}
	return "codex"
}

func workspaceOf(m map[string]string) string {
	for _, k := range []string{"cwd", "workspace", "project"} {
		if v := strings.TrimSpace(m[k]); v != "" {
			return v
		}
	}
	return ""
}

// renderPrompt turns the Responses input into the text a person pastes into
// ChatGPT. It keeps instructions, the transcript and tool results; images are
// named and their bytes are never copied.
func renderPrompt(in request) (string, error) {
	var b strings.Builder
	b.WriteString("You are my coding partner, continuing a Codex task in my own workspace.\n")
	b.WriteString("Tool results below came from my machine. Reply with prose, or ask for exactly one tool call\n")
	b.WriteString("by writing a line like `tool_call <name> {\"argument\": ...}`; I run it and send the result back.\n")
	b.WriteString("Never claim you ran something you did not see in a tool result.\n\n")
	if strings.TrimSpace(in.Instructions) != "" {
		b.WriteString("## Codex harness instructions\n")
		b.WriteString(strings.TrimSpace(in.Instructions))
		b.WriteString("\n\n")
	}
	var items []map[string]any
	if len(in.Input) > 0 {
		var s string
		if json.Unmarshal(in.Input, &s) == nil {
			items = append(items, map[string]any{"role": "user", "content": s})
		} else if err := json.Unmarshal(in.Input, &items); err != nil {
			return "", errors.New("input must be a string or an array of items")
		}
	}
	b.WriteString("## Task\n")
	for _, it := range items {
		typ, _ := it["type"].(string)
		switch typ {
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
		return "", errors.New("this turn carries no prompt text to hand over")
	}
	return b.String(), nil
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
		case "input_image", "image":
			parts = append(parts, "[an image was attached to this turn; cwl does not copy image bytes — attach it in the Web chat yourself if the answer needs it]")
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
	fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>cwl task %s</title>
<style>body{font:14px/1.5 system-ui;margin:2rem}textarea{width:100%%;height:60vh;font:12px/1.4 ui-monospace}code{background:#eee}</style>
<h1>Task %s</h1><p>owner <code>%s</code> · workspace <code>%s</code> · %s</p>
<p>Open <a href="https://chatgpt.com/" target="_blank" rel="noreferrer">ChatGPT</a>, <b>%s</b>, paste, pick your model and effort, then send.</p>
<textarea readonly>%s</textarea>
<p>Then hand the answer back with <code>cwl web push %s --file answer.txt</code>.</p>`,
		html.EscapeString(t.ID), html.EscapeString(t.ID), html.EscapeString(t.Owner),
		html.EscapeString(t.Workspace), html.EscapeString(t.State), chatAction(t.State),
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
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	g, err := p.Harness.Acquire(r.Context(), in.Task)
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

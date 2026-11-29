package localapi

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

// DefaultAddr is the loopback listener Codex is configured to reach.
const DefaultAddr = "127.0.0.1:8766"

// maxReplyBytes bounds one model reply so a runaway backend cannot exhaust the
// process. Codex's own compaction limit is well below this.
const maxReplyBytes = 8 << 20

// Version names the provider in /v1/models and logs.
const Version = "0.4.0"

// Provider serves the Responses protocol for the local backend. It holds one
// credential (its own loopback bearer, never a ChatGPT or Codex token) and
// performs no inference itself.
type Provider struct {
	Token string
	// Settings returns the current provider configuration (address, default
	// model, timeout). Read on every request so the dashboard edits apply
	// without a restart.
	Settings func() config.Provider
	Log      func(string)

	mu      sync.Mutex
	cached  Catalog
	cacheAt time.Time
}

// Catalog returns the discovered model list, refreshing every 30 s.
func (p *Provider) Catalog(ctx context.Context) Catalog {
	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Since(p.cacheAt) < 30*time.Second && p.cacheAt.After(time.Time{}) {
		return p.cached
	}
	cfg := p.Settings()
	cat := Discover(ctx, cfg.Backend)
	cat.Efforts = []string{"low", "medium", "high"}
	// The operator's chosen default moves first, without changing the alias
	// that resolves to it: cwl-auto is still "the available default".
	if cfg.Default != "" {
		for i, e := range cat.Entries {
			if e.Model == cfg.Default {
				cat.Entries[0], cat.Entries[i] = cat.Entries[i], cat.Entries[0]
				break
			}
		}
	}
	p.cached, p.cacheAt = cat, time.Now()
	return cat
}

// Invalidate drops the discovery cache, for the dashboard's refresh button.
func (p *Provider) Invalidate() {
	p.mu.Lock()
	p.cacheAt = time.Time{}
	p.mu.Unlock()
}

// Handler is the whole surface: /v1/models, /v1/responses, /healthz. Every
// route requires the provider bearer; /healthz reports state without secrets.
func (p *Provider) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/models", p.auth(p.models))
	mux.HandleFunc("/v1/responses", p.auth(p.responses))
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		cat := p.Catalog(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": cat.Backend != "", "provider": "codex-web-lite", "version": Version,
			"backend": cat.Backend, "models": len(cat.Entries), "error": cat.Err,
		})
	})
	return mux
}

// auth requires the provider's own bearer on every model route.
func (p *Provider) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h := r.Header.Get("Authorization")
		tok := strings.TrimPrefix(h, "Bearer ")
		if tok == "" || subtle.ConstantTimeCompare([]byte(tok), []byte(p.Token)) != 1 {
			writeErr(w, http.StatusUnauthorized, "invalid or missing provider token: this endpoint accepts only the cwl provider key from the OS keystore")
			return
		}
		next(w, r)
	}
}

// models answers the model listing Codex and the dashboard read.
func (p *Provider) models(w http.ResponseWriter, r *http.Request) {
	cat := p.Catalog(r.Context())
	data := make([]map[string]any, 0, len(cat.Entries))
	for _, e := range cat.Entries {
		data = append(data, map[string]any{
			"id": e.Slug, "object": "model", "owned_by": "codex-web-lite",
			"created": cat.FetchedAt.Unix(), "backend_model": e.Model, "context_window": e.Context,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data, "backend": cat.Backend, "error": cat.Err})
}

// responsesRequest is the subset of the Responses API Codex sends that this
// provider consumes. Unknown fields are ignored, never guessed at.
type responsesRequest struct {
	Model             string            `json:"model"`
	Instructions      string            `json:"instructions"`
	Input             json.RawMessage   `json:"input"`
	Tools             []json.RawMessage `json:"tools"`
	ToolChoice        json.RawMessage   `json:"tool_choice"`
	ParallelToolCalls bool              `json:"parallel_tool_calls"`
	Stream            bool              `json:"stream"`
	Reasoning         struct {
		Effort string `json:"effort"`
	} `json:"reasoning"`
	Store *bool `json:"store"`
}

// responses handles one turn.
func (p *Provider) responses(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	var in responsesRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, 32<<20))
	if err := dec.Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "malformed request body: "+err.Error())
		return
	}
	if in.Store != nil && *in.Store {
		writeErr(w, http.StatusBadRequest, "store=true is not supported: this provider keeps no state on the backend")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), p.timeout())
	defer cancel()

	cat := p.Catalog(ctx)
	entry, err := cat.Resolve(in.Model)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	chat, custom, err := buildChat(in, p.instructions(in))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	rid := "resp_" + randomID()
	itemID := func(kind string) string { return kind + "_" + randomID() }

	if !in.Stream {
		out, err := p.complete(ctx, entry, chat)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, finishResponse(rid, in.Model, out, custom))
		return
	}

	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported by this connection")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	sw := &sseWriter{w: w, fl: fl}

	base := responseEnvelope(rid, in.Model, "in_progress")
	sw.event("response.created", map[string]any{"type": "response.created", "response": base})
	sw.event("response.in_progress", map[string]any{"type": "response.in_progress", "response": base})

	out, err := p.stream(ctx, entry, chat, sw, rid, itemID, custom)
	if err != nil {
		if ctx.Err() != nil {
			return // the client went away, or the deadline closed the stream
		}
		sw.event("response.failed", map[string]any{"type": "response.failed", "response": map[string]any{
			"id": rid, "object": "response", "model": in.Model, "status": "failed",
			"error": map[string]any{"code": "backend_error", "message": err.Error()},
		}})
		p.logf("request %s failed: %v", rid, err)
		return
	}
	sw.event("response.completed", map[string]any{"type": "response.completed", "response": finishResponse(rid, in.Model, out, custom)})
	p.logf("request %s served by %s model %s", rid, entry.Backend, entry.Model)
}

func (p *Provider) timeout() time.Duration {
	cfg := p.Settings()
	if cfg.TimeoutS > 0 {
		return time.Duration(cfg.TimeoutS) * time.Second
	}
	return 300 * time.Second
}

// instructions is the system text: the harness template Codex itself generated
// plus the truthful provider note and the requested effort.
func (p *Provider) instructions(in responsesRequest) string {
	text := in.Instructions
	note := "This turn is served locally by Codex Web Lite through " + p.backendName() + "."
	if in.Reasoning.Effort != "" {
		note += " The client asked for reasoning effort \"" + in.Reasoning.Effort + "\"; this backend has no separate reasoning channel, so respond with that level of care."
	}
	if text == "" {
		return note
	}
	return text + "\n\n" + note
}

func (p *Provider) backendName() string {
	cfg := p.Settings()
	if cfg.Backend == "" {
		return "a local inference server"
	}
	return cfg.Backend
}

func (p *Provider) logf(format string, args ...any) {
	if p.Log != nil {
		p.Log(fmt.Sprintf(format, args...))
	}
}

// sseWriter serialises one event per write and flushes each; backpressure is
// the HTTP connection itself.
type sseWriter struct {
	w  http.ResponseWriter
	fl http.Flusher
}

func (s *sseWriter) event(name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", name, b); err != nil {
		return err
	}
	s.fl.Flush()
	return nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": map[string]any{"message": msg, "type": "invalid_request_error", "code": http.StatusText(code)}})
}

func responseEnvelope(id, model, status string) map[string]any {
	return map[string]any{
		"id": id, "object": "response", "created_at": time.Now().Unix(),
		"model": model, "status": status, "output": []any{},
	}
}

// finishResponse is the terminal response object for both stream and buffered
// paths. Usage comes from the backend when it reported one and is omitted
// otherwise — never invented.
func finishResponse(id, model string, out *chatResult, custom map[string]bool) map[string]any {
	resp := responseEnvelope(id, model, "completed")
	items := make([]any, 0, len(out.ToolCalls)+1)
	if strings.TrimSpace(out.Text) != "" {
		msg := map[string]any{
			"type": "message", "id": "msg_" + randomID(), "role": "assistant", "status": "completed",
			"content": []any{map[string]any{"type": "output_text", "text": out.Text, "annotations": []any{}}},
		}
		items = append(items, msg)
	}
	for _, tc := range out.ToolCalls {
		if custom[tc.Function.Name] {
			items = append(items, map[string]any{
				"type": "custom_tool_call", "id": "ctc_" + randomID(), "call_id": tc.ID,
				"name": tc.Function.Name, "input": tc.Function.Arguments, "status": "completed",
			})
			continue
		}
		items = append(items, map[string]any{
			"type": "function_call", "id": "fc_" + randomID(), "call_id": tc.ID,
			"name": tc.Function.Name, "arguments": tc.Function.Arguments, "status": "completed",
		})
	}
	resp["output"] = items
	if out.Usage != nil {
		resp["usage"] = out.Usage
	}
	return resp
}

// errUpstream marks a backend failure the operator must see as such.
var errUpstream = errors.New("local inference backend error")

// readSSE consumes one event stream, invoking fn for each data payload.
func readSSE(ctx context.Context, body io.Reader, fn func([]byte) error) error {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := sc.Text()
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "" || data == "[DONE]" {
			continue
		}
		if err := fn([]byte(data)); err != nil {
			return err
		}
	}
	return sc.Err()
}

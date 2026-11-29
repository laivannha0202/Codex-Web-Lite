package localapi

import (
	"bytes"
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
	"github.com/laivannha0202/codex-web-lite/internal/secret"
)

// DefaultAddr is the loopback listener Codex is configured to reach.
const DefaultAddr = "127.0.0.1:8766"

// maxReplyBytes bounds one model reply so a runaway upstream cannot exhaust the
// process.
const maxReplyBytes = 16 << 20

// Version names the provider in /v1/models and logs.
const Version = "0.5.0"

// Provider serves the Responses protocol for the signed-in ChatGPT account. It
// holds its own loopback bearer (never the account credential) and forwards
// each turn to the documented plan-usage endpoint unchanged.
type Provider struct {
	Token string
	// Secrets is the keystore holding the ChatGPT account credential.
	Secrets *secret.Store
	// Settings returns the current provider configuration. Read on every
	// request so dashboard edits apply without a restart.
	Settings func() config.Provider
	Log      func(string)

	mu      sync.Mutex
	cached  Catalog
	cacheAt time.Time
}

// Catalog returns the account's model list, refreshing every 30 s.
func (p *Provider) Catalog(ctx context.Context) Catalog {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.cacheAt.IsZero() && time.Since(p.cacheAt) < 30*time.Second {
		return p.cached
	}
	cat := Discover(ctx, p.Secrets)
	if cfg := p.Settings(); cfg.Default != "" {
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

// Invalidate drops the model cache, for the dashboard's refresh button.
func (p *Provider) Invalidate() {
	p.mu.Lock()
	p.cacheAt = time.Time{}
	p.mu.Unlock()
}

// Handler is the whole surface: /v1/models, /v1/responses, /healthz. Every
// model route requires the provider bearer; /healthz reports state without
// secrets.
func (p *Provider) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/models", p.auth(p.models))
	mux.HandleFunc("/v1/responses", p.auth(p.responses))
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		cat := p.Catalog(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": cat.Backend != "" && len(cat.Entries) > 0, "provider": "codex-web-lite",
			"version": Version, "backend": cat.Backend, "models": len(cat.Entries),
			"account": cat.Account, "error": cat.Err,
		})
	})
	return mux
}

// auth requires the provider's own bearer on every model route.
func (p *Provider) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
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
	data := make([]map[string]any, 0, len(cat.Entries)+1)
	// cwl-auto is listed beside the real slugs: Codex warns when a pinned model
	// is missing from the provider's own list (:026).
	if len(cat.Entries) > 0 {
		data = append(data, map[string]any{
			"id": AutoSlug, "object": "model", "owned_by": "codex-web-lite",
			"created": cat.FetchedAt.Unix(), "backend_model": cat.Entries[0].Model,
		})
	}
	for _, e := range cat.Entries {
		m := map[string]any{
			"id": e.Slug, "object": "model", "owned_by": "codex-web-lite",
			"created": cat.FetchedAt.Unix(), "backend_model": e.Model,
		}
		if e.Context > 0 {
			m["context_window"] = e.Context
		}
		data = append(data, m)
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data, "backend": cat.Backend, "account": cat.Account, "error": cat.Err})
}

// responses forwards one turn. The body Codex sends is the documented plan
// usage request; this provider resolves the model, adds nothing and rewrites
// nothing else, so the account sees exactly what Codex asked for.
func (p *Provider) responses(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "POST required")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "unreadable request body")
		return
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "malformed request body: "+err.Error())
		return
	}
	if store, ok := body["store"]; ok {
		var v bool
		if json.Unmarshal(store, &v) == nil && v {
			writeErr(w, http.StatusBadRequest, "store=true is not supported: plan usage requires store=false")
			return
		}
	}
	var want string
	_ = json.Unmarshal(body["model"], &want)

	ctx, cancel := context.WithTimeout(r.Context(), p.timeout())
	defer cancel()

	cat := p.Catalog(ctx)
	entry, err := cat.Resolve(want)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	acct, err := fresh(ctx, p.Secrets)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	}
	body["model"] = json.RawMessage(strconvQuote(entry.Model))
	out, err := json.Marshal(body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "unreadable request body")
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, APIBase+"/responses", bytes.NewReader(out))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	req.Header.Set("Authorization", "Bearer "+acct.Access)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream, application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		if ctx.Err() == nil {
			writeErr(w, http.StatusBadGateway, "ChatGPT could not be reached: "+err.Error())
		}
		return
	}
	defer resp.Body.Close()

	stream := false
	_ = json.Unmarshal(body["stream"], &stream)
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
		code := http.StatusBadGateway
		switch resp.StatusCode {
		case http.StatusBadRequest, http.StatusUnprocessableEntity:
			code = http.StatusBadRequest
		case http.StatusUnauthorized, http.StatusForbidden:
			code = http.StatusUnauthorized
		case http.StatusTooManyRequests:
			code = http.StatusTooManyRequests
		}
		writeErr(w, code, fmt.Sprintf("ChatGPT answered HTTP %d: %s", resp.StatusCode, truncate(string(msg), 600)))
		p.logf("request %s refused upstream: HTTP %d", entry.Model, resp.StatusCode)
		return
	}

	if !stream {
		var buf bytes.Buffer
		n, err := io.Copy(&buf, io.LimitReader(resp.Body, maxReplyBytes+1))
		if err != nil {
			writeErr(w, http.StatusBadGateway, "the reply was cut off: "+err.Error())
			return
		}
		if n > maxReplyBytes {
			writeErr(w, http.StatusBadGateway, fmt.Sprintf("the reply exceeded %d bytes", maxReplyBytes))
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(buf.Bytes())
		p.logf("turn served by ChatGPT model %s", entry.Model)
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
	fl.Flush()

	// The upstream stream is relayed verbatim: its ids, ordering, failures and
	// usage are the account's own, and inventing any of them would be a lie.
	buf := make([]byte, 32<<10)
	var sent int64
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			sent += int64(n)
			if sent > maxReplyBytes {
				p.logf("turn aborted: the reply exceeded %d bytes", maxReplyBytes)
				return
			}
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			fl.Flush()
		}
		if rerr != nil {
			if !errors.Is(rerr, io.EOF) && ctx.Err() == nil {
				p.logf("turn stream ended early: %v", rerr)
			}
			break
		}
	}
	p.logf("turn served by ChatGPT model %s", entry.Model)
}

func (p *Provider) timeout() time.Duration {
	if cfg := p.Settings(); cfg.TimeoutS > 0 {
		return time.Duration(cfg.TimeoutS) * time.Second
	}
	return 300 * time.Second
}

func (p *Provider) logf(format string, args ...any) {
	if p.Log != nil {
		p.Log(fmt.Sprintf(format, args...))
	}
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": map[string]any{"message": msg, "type": "invalid_request_error", "code": http.StatusText(code)}})
}

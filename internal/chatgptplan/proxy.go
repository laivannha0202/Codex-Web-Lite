package chatgptplan

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/loopnet"
)

// DefaultProxyAddr is deliberately not the Web provider's port (8766) nor the
// harness MCP port it derives (8767), so both routes can run at the same time.
const DefaultProxyAddr = "127.0.0.1:8768"

// maxProxyBody bounds one Responses request. Codex compacts its own history.
const maxProxyBody = 64 << 20

// Proxy serves an OpenAI-compatible subset on loopback: /v1/models and
// /v1/responses. It performs no inference. It forwards a Responses turn to the
// documented OpenAI endpoint with the account's OAuth grant, forcing
// store=false and a streaming response. The OAuth token never leaves this
// process; Codex holds only the loopback bearer.
type Proxy struct {
	// Token is the loopback bearer Codex reads from its environment.
	Token string
	// Store and Account locate the protected grant.
	Store   *Store
	Account string
	// Upstream is https://api.openai.com/v1; tests replace it.
	Upstream string
	// HTTP is the upstream client; nil uses a bounded default.
	HTTP *http.Client
	Log  func(string)

	mu       sync.Mutex
	cache    []Model
	at       time.Time
	lastID   string
	instance string
}

// NewProxy validates the loopback bearer and account.
func NewProxy(token string, store *Store, account string) (*Proxy, error) {
	if len(token) < 32 || strings.ContainsAny(token, " \t\r\n") {
		return nil, errors.New("plan proxy: a 32+ character loopback bearer is required")
	}
	if store == nil || account == "" {
		return nil, errors.New("plan proxy: account store and label are required")
	}
	return &Proxy{Token: token, Store: store, Account: account, Upstream: API, instance: TokenID(token), HTTP: &http.Client{
		Transport: &http.Transport{
			ResponseHeaderTimeout: 90 * time.Second,
			TLSHandshakeTimeout:   15 * time.Second,
			IdleConnTimeout:       90 * time.Second,
			MaxIdleConns:          16,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// Handler is the loopback HTTP surface.
func (p *Proxy) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", p.health)
	mux.HandleFunc("/v1/models", p.auth(p.models))
	mux.HandleFunc("/v1/responses", p.auth(p.responses))
	return mux
}

func (p *Proxy) health(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	a, ok, err := p.Store.Account(p.Account)
	if err != nil || !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "backend": "chatgpt-plan", "detail": "account metadata unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "backend": "chatgpt-plan", "version": 1,
		"account": a.Label, "plan_enabled": a.PlanEnabled,
		"expires_at": a.ExpiresAt, "upstream": p.Upstream,
		"instance": p.instance,
	})
}

func (p *Proxy) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if len(got) != len(p.Token) || subtle.ConstantTimeCompare([]byte(got), []byte(p.Token)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="cwl-plan"`)
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]any{"code": "unauthorized", "message": "loopback bearer required"}})
			return
		}
		next(w, r)
	}
}

// models returns the account's real list in the OpenAI list shape. It is
// cached briefly; a failed refresh keeps the last observed list.
func (p *Proxy) models(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	models, err := p.catalog(ctx, false)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": map[string]any{"code": "catalog_unavailable", "message": oneLine(err)}})
		return
	}
	data := make([]map[string]any, 0, len(models))
	for i, m := range models {
		data = append(data, map[string]any{"id": m.Slug, "object": "model", "created": 0, "owned_by": "openai", "priority": i, "display_name": firstNonEmpty(m.DisplayName, m.Slug)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

func (p *Proxy) catalog(ctx context.Context, force bool) ([]Model, error) {
	p.mu.Lock()
	if !force && len(p.cache) > 0 && time.Since(p.at) < 5*time.Minute {
		out := append([]Model(nil), p.cache...)
		p.mu.Unlock()
		return out, nil
	}
	p.mu.Unlock()
	profile, err := p.Store.EnsureGrant(ctx, p.Account)
	if err != nil {
		return nil, err
	}
	c, err := newClient(p.Upstream, profile.Grant)
	if err != nil {
		return nil, err
	}
	models, err := c.Models(ctx)
	if err != nil {
		p.mu.Lock()
		if len(p.cache) > 0 {
			out := append([]Model(nil), p.cache...)
			p.mu.Unlock()
			return out, nil
		}
		p.mu.Unlock()
		return nil, err
	}
	p.mu.Lock()
	p.cache = append([]Model(nil), models...)
	p.at = time.Now()
	p.mu.Unlock()
	return models, nil
}

func (p *Proxy) knownModel(ctx context.Context, slug string) (bool, error) {
	models, err := p.catalog(ctx, false)
	if err != nil {
		return false, err
	}
	for _, m := range models {
		if m.Slug == slug {
			return true, nil
		}
	}
	return false, nil
}

func (p *Proxy) responses(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxProxyBody+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody("request_unreadable", "could not read the Responses request"))
		return
	}
	if len(body) > maxProxyBody {
		writeJSON(w, http.StatusRequestEntityTooLarge, errorBody("request_too_large", "Responses request exceeds 64 MiB"))
		return
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(body, &doc); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid_request", "Responses request must be JSON"))
		return
	}
	var model, previous string
	_ = json.Unmarshal(doc["model"], &model)
	_ = json.Unmarshal(doc["previous_response_id"], &previous)
	if model == "" {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid_request", "model is required"))
		return
	}
	if previous != "" {
		writeJSON(w, http.StatusBadRequest, errorBody("unsupported_parameter", "previous_response_id is not supported on the ChatGPT plan route; send the full input"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Minute)
	defer cancel()
	known, kerr := p.knownModel(ctx, model)
	if kerr != nil {
		writeJSON(w, http.StatusBadGateway, errorBody("catalog_unavailable", oneLine(kerr)))
		return
	}
	if !known {
		writeJSON(w, http.StatusBadRequest, errorBody("model_not_available", "model is not listed for this ChatGPT plan account"))
		return
	}
	// The documented route always stores nothing and streams. Force both here
	// so a client cannot silently change the privacy or transport contract.
	doc["store"] = json.RawMessage("false")
	doc["stream"] = json.RawMessage("true")
	clean, err := json.Marshal(doc)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody("internal", "could not encode the Responses request"))
		return
	}
	profile, err := p.Store.EnsureGrant(ctx, p.Account)
	if err != nil {
		writeJSON(w, http.StatusForbidden, errorBody("plan_unavailable", oneLine(err)))
		return
	}
	tw := &trackWriter{ResponseWriter: w}
	if err := p.send(ctx, profile, clean, tw); err != nil {
		if ctx.Err() != nil || tw.wrote {
			return
		}
		writeJSON(w, http.StatusBadGateway, errorBody("upstream_unavailable", oneLine(err)))
	}
}

// trackWriter records whether a status line was already sent, so a stream
// failure is not followed by a JSON error into the same response.
type trackWriter struct {
	http.ResponseWriter
	wrote bool
}

func (t *trackWriter) WriteHeader(code int) {
	t.wrote = true
	t.ResponseWriter.WriteHeader(code)
}

func (t *trackWriter) Write(b []byte) (int, error) {
	t.wrote = true
	return t.ResponseWriter.Write(b)
}

func (t *trackWriter) Flush() {
	if f, ok := t.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// send performs the upstream request, refreshing once after a 401. The retry
// uses the exact same body, so a token rotation cannot change the turn.
func (p *Proxy) send(ctx context.Context, profile Profile, body []byte, w http.ResponseWriter) error {
	for attempt := 0; attempt < 2; attempt++ {
		status, err := p.forward(ctx, profile, body, w)
		if err == nil {
			return nil
		}
		if status == http.StatusUnauthorized && attempt == 0 {
			next, rerr := p.Store.RefreshGrant(ctx, p.Account)
			if rerr != nil {
				return errors.New("ChatGPT plan access was refused and refresh failed: " + oneLine(rerr))
			}
			profile = next
			continue
		}
		return err
	}
	return errors.New("ChatGPT plan access was refused after refresh")
}

// forward performs one upstream request. On success it streams the SSE body
// and writes the response itself. A 401 is returned without writing so the
// caller can refresh and retry.
func (p *Proxy) forward(ctx context.Context, profile Profile, body []byte, w http.ResponseWriter) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(p.Upstream, "/")+"/responses", bytes.NewReader(body))
	if err != nil {
		return http.StatusInternalServerError, errors.New("could not construct upstream request")
	}
	req.Header.Set("Authorization", "Bearer "+profile.Grant.AccessToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	res, err := p.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return http.StatusBadGateway, errors.New("ChatGPT plan transport failed")
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		return res.StatusCode, errors.New("ChatGPT plan access was refused")
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
		return res.StatusCode, fmt.Errorf("ChatGPT plan upstream refused the turn (HTTP %d)", res.StatusCode)
	}
	media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if media != "text/event-stream" {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
		return http.StatusBadGateway, errors.New("upstream did not return a Responses stream")
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 32<<10)
	for {
		n, rerr := res.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return 0, werr
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if rerr == io.EOF {
			return 0, nil
		}
		if rerr != nil {
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			return 0, errors.New("ChatGPT plan stream interrupted")
		}
	}
}

// Serve runs the proxy on a loopback address until ctx is cancelled. It
// refuses anything but loopback.
func (p *Proxy) Serve(ctx context.Context, addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return errors.New("plan proxy: address must be host:port")
	}
	ip := net.ParseIP(host)
	if !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
		return errors.New("plan proxy: listener must be loopback")
	}
	ln, err := loopnet.Listen(addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           p.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No WriteTimeout: a reasoning stream can legitimately run for
		// minutes, and the originating request context bounds it.
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	if p.Log != nil {
		p.Log("plan proxy on http://" + ln.Addr().String() + "/v1 (account " + p.Account + ")")
	}
	select {
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// Healthy probes a running proxy's unauthenticated /health endpoint.
func Healthy(ctx context.Context, addr string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/health", nil)
	if err != nil {
		return false
	}
	hc := &http.Client{Timeout: 2 * time.Second}
	res, err := hc.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	return res.StatusCode == http.StatusOK
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func errorBody(code, message string) map[string]any {
	return map[string]any{"error": map[string]any{"code": code, "message": message}}
}

// TokenID identifies one loopback bearer without revealing it. A caller that
// finds an existing proxy can tell whether that proxy will accept the token it
// is about to hand Codex.
func TokenID(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:6])
}

func oneLine(err error) string {
	if err == nil {
		return ""
	}
	s := strings.Join(strings.Fields(err.Error()), " ")
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

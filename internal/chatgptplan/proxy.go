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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/loopnet"
)

// DefaultProxyAddr is deliberately not the Web provider's port (8766) nor the
// harness MCP port it derives (8767), so both routes can run at the same time.
const DefaultProxyAddr = "127.0.0.1:8768"

// DefaultConcurrency limits simultaneous Responses requests per proxy.
const DefaultConcurrency = 4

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
	HTTP          *http.Client
	Log           func(string)
	MaxConcurrent int

	mu         sync.Mutex
	cache      []Model
	cacheGrant [sha256.Size]byte
	at         time.Time
	instance   string
	binding    string
}

// NewProxy validates the loopback bearer and account.
func NewProxy(token string, store *Store, account string) (*Proxy, error) {
	if len(token) < 32 || strings.ContainsAny(token, " \t\r\n") {
		return nil, errors.New("plan proxy: a 32+ character loopback bearer is required")
	}
	if store == nil || account == "" {
		return nil, errors.New("plan proxy: account store and label are required")
	}
	return &Proxy{Token: token, Store: store, Account: account, Upstream: API, MaxConcurrent: DefaultConcurrency, instance: TokenID(token), HTTP: &http.Client{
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
	slots := make(chan struct{}, max(1, p.MaxConcurrent))
	mux.HandleFunc("POST /v1/responses", p.auth(func(w http.ResponseWriter, r *http.Request) {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
			p.responses(w, r)
		default:
			w.Header().Set("Retry-After", "1")
			writeJSON(w, http.StatusServiceUnavailable, errorBody("proxy_busy", "all ChatGPT plan turn slots are in use"))
		}
	}))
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
		got, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !bearer || len(got) != len(p.Token) || subtle.ConstantTimeCompare([]byte(got), []byte(p.Token)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="cwl-plan"`)
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]any{"code": "unauthorized", "message": "loopback bearer required"}})
			return
		}
		next(w, r)
	}
}

// models returns the account's real list in the OpenAI list shape.
func (p *Proxy) models(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	profile, err := p.ensureGrant(ctx)
	if err != nil {
		writeProxyError(w, http.StatusForbidden, "plan_unavailable", err)
		return
	}
	models, err := p.catalog(ctx, profile)
	if err != nil {
		writeProxyError(w, http.StatusBadGateway, "catalog_unavailable", err)
		return
	}
	data := make([]map[string]any, 0, len(models))
	for i, m := range models {
		data = append(data, map[string]any{"id": m.Slug, "object": "model", "created": 0, "owned_by": "openai", "priority": i, "display_name": firstNonEmpty(m.DisplayName, m.Slug)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": data})
}

func (p *Proxy) ensureGrant(ctx context.Context) (Profile, error) {
	profile, err := p.Store.EnsureGrant(ctx, p.Account)
	if err == nil && p.binding != "" && p.binding != registrationBinding(profile.Registration.Subject, profile.Registration.ClientID) {
		return Profile{}, errors.New("plan account registration changed; start a new session")
	}
	return profile, err
}

func (p *Proxy) catalog(ctx context.Context, profile Profile) ([]Model, error) {
	binding := sha256.Sum256([]byte(profile.Grant.AccessToken))
	p.mu.Lock()
	if p.cacheGrant == binding && time.Since(p.at) < 5*time.Minute {
		out := p.cache
		p.mu.Unlock()
		return out, nil
	}
	p.mu.Unlock()
	c := Client{base: strings.TrimRight(p.Upstream, "/"), grant: profile.Grant, hc: p.HTTP}
	models, err := c.Models(ctx)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.cache = models
	p.cacheGrant = binding
	p.at = time.Now()
	p.mu.Unlock()
	return models, nil
}

func (p *Proxy) knownModel(ctx context.Context, profile Profile, slug string) (bool, error) {
	models, err := p.catalog(ctx, profile)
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
	var model string
	_ = json.Unmarshal(doc["model"], &model)
	if model == "" {
		writeJSON(w, http.StatusBadRequest, errorBody("invalid_request", "model is required"))
		return
	}
	if previous, present := doc["previous_response_id"]; present && string(previous) != "null" {
		writeJSON(w, http.StatusBadRequest, errorBody("unsupported_parameter", "previous_response_id is not supported on the ChatGPT plan route; send the full input"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Minute)
	defer cancel()
	profile, err := p.ensureGrant(ctx)
	if err != nil {
		writeProxyError(w, http.StatusForbidden, "plan_unavailable", err)
		return
	}
	known, kerr := p.knownModel(ctx, profile, model)
	if kerr != nil {
		writeProxyError(w, http.StatusBadGateway, "catalog_unavailable", kerr)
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
	delete(doc, "previous_response_id")
	clean, err := json.Marshal(doc)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorBody("internal", "could not encode the Responses request"))
		return
	}
	tw := &trackWriter{ResponseWriter: w}
	if err := p.send(ctx, profile, model, clean, tw); err != nil {
		if r.Context().Err() != nil {
			return
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if tw.wrote {
			code, message := "stream_interrupted", "ChatGPT plan stream ended before a valid terminal event"
			if errors.Is(err, context.DeadlineExceeded) {
				code, message = "upstream_timeout", "ChatGPT plan turn timed out"
			}
			payload, _ := json.Marshal(map[string]string{"type": "error", "code": code, "message": message})
			_ = writeFrame(tw, []byte("event: error\ndata: "+string(payload)+"\n\n"))
			return
		}
		writeProxyError(w, http.StatusBadGateway, "upstream_unavailable", err)
	}
}

// trackWriter records whether a status line was already sent, so a stream
// failure is not followed by a JSON error into the same response.
type trackWriter struct {
	http.ResponseWriter
	wrote bool
}

func (t *trackWriter) Write(b []byte) (int, error) {
	t.wrote = true
	return t.ResponseWriter.Write(b)
}

func (t *trackWriter) Unwrap() http.ResponseWriter { return t.ResponseWriter }

// send performs the upstream request, refreshing once after a 401. The retry
// uses the exact same body, so a token rotation cannot change the turn.
func (p *Proxy) send(ctx context.Context, profile Profile, model string, body []byte, w http.ResponseWriter) error {
	err := p.forward(ctx, profile, body, w)
	var refusal *APIError
	if !errors.As(err, &refusal) || refusal.Status != http.StatusUnauthorized {
		return err
	}
	next, refreshErr := p.Store.refreshRejectedGrant(ctx, p.Account, profile.Grant.AccessToken)
	if refreshErr != nil {
		return err
	}
	if p.binding != "" && p.binding != registrationBinding(next.Registration.Subject, next.Registration.ClientID) {
		return &APIError{Status: http.StatusForbidden, Code: "account_registration_changed"}
	}
	known, err := p.knownModel(ctx, next, model)
	if err != nil {
		return err
	}
	if !known {
		return &APIError{Status: http.StatusForbidden, Code: "model_not_available", Param: "model"}
	}
	return p.forward(ctx, next, body, w)
}

// forward passes complete SSE frames through and returns HTTP refusals before
// committing downstream headers, so the caller can handle a 401 once.
func (p *Proxy) forward(ctx context.Context, profile Profile, body []byte, w http.ResponseWriter) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(p.Upstream, "/")+"/responses", bytes.NewReader(body))
	if err != nil {
		return errors.New("could not construct upstream request")
	}
	req.Header.Set("Authorization", "Bearer "+profile.Grant.AccessToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	res, err := p.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("ChatGPT plan transport failed")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return readAPIError(res, profile.Grant.AccessToken, profile.RefreshToken, profile.IDToken, p.Token)
	}
	media, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if media != "text/event-stream" {
		return errors.New("upstream did not return a Responses stream")
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	return scanResponseStream(res.Body, func(frame []byte, _ responseEvent) error {
		return writeFrame(w, frame)
	})
}

func writeFrame(w http.ResponseWriter, frame []byte) error {
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(15 * time.Second))
	defer rc.SetWriteDeadline(time.Time{})
	if _, err := w.Write(frame); err != nil {
		return err
	}
	return rc.Flush()
}

func writeProxyError(w http.ResponseWriter, status int, code string, err error) {
	var api *APIError
	w.Header().Del("X-Accel-Buffering")
	if errors.As(err, &api) && api.Status >= 400 && api.Status <= 599 {
		if api.RequestID != "" {
			w.Header().Set("X-Request-Id", api.RequestID)
		}
		if api.RetryAfter != "" {
			w.Header().Set("Retry-After", api.RetryAfter)
		}
		writeJSON(w, api.Status, map[string]any{"error": map[string]string{
			"code": firstNonEmpty(api.Code, code), "param": api.Param,
			"message": fmt.Sprintf("ChatGPT plan request failed (HTTP %d)", api.Status),
		}})
		return
	}
	if errors.Is(err, context.DeadlineExceeded) {
		writeJSON(w, http.StatusGatewayTimeout, errorBody("upstream_timeout", "ChatGPT plan request timed out"))
		return
	}
	writeJSON(w, status, errorBody(code, oneLine(err)))
}

// ValidateProxyAddr checks addresses before a client or listener uses them.
func ValidateProxyAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return errors.New("plan proxy: address must be host:port")
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return errors.New("plan proxy: address must use a loopback IP")
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return errors.New("plan proxy: address must use a port from 1 to 65535")
	}
	return nil
}

// Serve runs the proxy on loopback until ctx is cancelled.
func (p *Proxy) Serve(ctx context.Context, addr string) error {
	return p.serve(ctx, addr, p.Handler())
}

func (p *Proxy) serve(ctx context.Context, addr string, handler http.Handler) error {
	if err := ValidateProxyAddr(addr); err != nil {
		return err
	}
	ln, err := loopnet.Listen(addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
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
		if err := srv.Shutdown(shutdown); err != nil {
			return srv.Close()
		}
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
	if ValidateProxyAddr(addr) != nil {
		return false
	}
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

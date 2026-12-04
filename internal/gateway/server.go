// Package gateway serves a local manual ChatGPT Web handoff.
package gateway

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	Route    = "chatgpt-web-manual"
	maxBody  = 1 << 20
	maxTasks = 8
	maxKeys  = 32
)

type task struct {
	ID      string
	Prompt  string
	request messageRequest
	result  chan handoffResult
}

type handoffResult struct {
	blocks []block
	err    string
}

type Server struct {
	host          string
	adminHash     [32]byte
	session       string
	sessionExpiry time.Time
	timeout       time.Duration
	mu            sync.Mutex
	keys          map[[32]byte]string
	tasks         map[string]*task
}

func New(host, adminPassword string, timeout time.Duration) (*Server, error) {
	name, port, err := net.SplitHostPort(host)
	number, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || portErr != nil || number == 0 || port != strconv.FormatUint(number, 10) || !net.ParseIP(name).IsLoopback() {
		return nil, errors.New("gateway requires a numeric loopback host and port")
	}
	if len(adminPassword) < 24 || len(adminPassword) > 1024 {
		return nil, errors.New("GATEWAY_ADMIN_PASSWORD must contain between 24 and 1024 bytes")
	}
	if timeout <= 0 {
		return nil, errors.New("gateway requires a positive handoff timeout")
	}
	return &Server{
		host: host, adminHash: sha256.Sum256([]byte(adminPassword)),
		timeout: timeout, keys: make(map[[32]byte]string), tasks: make(map[string]*task),
	}, nil
}

func token() string {
	var value [32]byte
	_, _ = rand.Read(value[:])
	return hex.EncodeToString(value[:])
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]string{"status": "ok", "provider": "manual_handoff", "web_automation": "AUTOMATIC_WEB_BACKEND_BLOCKED"})
	})
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if len(s.keys) == 0 || len(s.tasks) >= maxTasks {
			writeJSON(w, 503, map[string]string{"status": "unavailable"})
			return
		}
		writeJSON(w, 200, map[string]string{"status": "ready_for_manual_handoff"})
	})
	mux.HandleFunc("GET /{$}", s.admin)
	mux.HandleFunc("POST /admin/login", s.login)
	mux.HandleFunc("POST /admin/keys", s.adminKeys)
	mux.HandleFunc("POST /admin/tasks", s.adminTasks)
	mux.HandleFunc("GET /v1/models", s.authorize(s.models))
	mux.HandleFunc("POST /v1/messages", s.authorize(s.messages))
	mux.HandleFunc("POST /v1/chat/completions", s.authorize(s.openAI))
	mux.HandleFunc("POST /v1/responses", s.authorize(s.openAI))
	mux.HandleFunc("POST /v1/messages/count_tokens", s.authorize(func(w http.ResponseWriter, r *http.Request) {
		writeAPIError(w, 501, "api_error", "TOKEN_COUNT_UNAVAILABLE", "The manual Web handoff does not expose a tokenizer.")
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.Host != s.host || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+s.host) {
			http.Error(w, "host or origin denied", http.StatusForbidden)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/admin/") && r.Method == http.MethodPost && r.Header.Get("Origin") != "http://"+s.host {
			http.Error(w, "admin forms require the gateway origin", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) authorize(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Request-Id", "req_"+token())
		key := r.Header.Get("X-API-Key")
		if h := r.Header.Get("Authorization"); h != "" {
			bearer, found := strings.CutPrefix(h, "Bearer ")
			if !found || (key != "" && key != bearer) {
				writeRequestError(w, r, 401, "authentication_error", "INVALID_API_KEY", "Invalid gateway credential.")
				return
			}
			key = bearer
		}
		s.mu.Lock()
		_, allowed := s.keys[sha256.Sum256([]byte(key))]
		s.mu.Unlock()
		if !allowed {
			writeRequestError(w, r, 401, "authentication_error", "INVALID_API_KEY", "Invalid gateway credential.")
			return
		}
		next(w, r)
	}
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Anthropic-Version") == "" && r.Header.Get("X-API-Key") == "" {
		writeJSON(w, 200, map[string]any{"object": "list", "data": []any{
			map[string]any{"id": Route, "object": "model", "created": 1796342400, "owned_by": "local-manual-handoff"},
		}})
		return
	}
	writeJSON(w, 200, map[string]any{
		"data":     []any{map[string]any{"id": Route, "type": "model", "display_name": "Manual ChatGPT Web handoff", "created_at": "2026-12-04T00:00:00Z"}},
		"has_more": false, "first_id": Route, "last_id": Route,
	})
}

func (s *Server) enqueue(prompt string, request messageRequest) (*task, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.tasks) >= maxTasks {
		return nil, nil
	}
	t := &task{ID: "msg_" + token(), Prompt: prompt, request: request, result: make(chan handoffResult, 1)}
	s.tasks[t.ID] = t
	return t, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.tasks, t.ID)
	}
}

func (s *Server) complete(t *task, result handoffResult) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tasks[t.ID] != t {
		return false
	}
	delete(s.tasks, t.ID)
	t.result <- result
	return true
}

func (s *Server) wait(ctx context.Context, t *task, ping func() error) handoffResult {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case result := <-t.result:
			return result
		case <-ctx.Done():
			return handoffResult{err: "RESPONSE_TIMEOUT"}
		case <-ticker.C:
			if ping != nil && ping() != nil {
				return handoffResult{err: "STREAM_INTERRUPTED"}
			}
		}
	}
}

func decode(r io.Reader, value any) error {
	decoder := json.NewDecoder(r)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("expected one JSON value")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func apiError(kind, code, message, id string) map[string]any {
	return map[string]any{"type": "error", "error": map[string]string{"type": kind, "code": code, "message": message}, "request_id": id}
}

func writeAPIError(w http.ResponseWriter, status int, kind, code, message string) {
	writeJSON(w, status, apiError(kind, code, message, w.Header().Get("Request-Id")))
}

func writeRequestError(w http.ResponseWriter, r *http.Request, status int, kind, code, message string) {
	if r.URL.Path == "/v1/chat/completions" || r.URL.Path == "/v1/responses" {
		writeJSON(w, status, map[string]any{"error": map[string]any{"message": message, "type": kind, "code": code, "param": nil}})
		return
	}
	writeAPIError(w, status, kind, code, message)
}

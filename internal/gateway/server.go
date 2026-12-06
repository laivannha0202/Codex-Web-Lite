// Package gateway translates loopback inference protocols for standalone providers.
package gateway

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/approval"
	"github.com/laivannha0202/codex-web-lite/internal/proc"
)

const (
	maxBody = 1 << 20
	maxKeys = 32
)

type Server struct {
	host             string
	origin           string
	bootstrapKey     string
	usedTickets      map[string]int64
	session          string
	sessionExpiry    time.Time
	timeout          time.Duration
	mu               sync.Mutex
	keys             map[[32]byte]apiKey
	audit            []activity
	history          []taskRecord
	stateFault       bool
	statePath        string
	settings         gatewaySettings
	provider         Provider
	manual           *manualProvider
	mcp              map[string]*MCPManager
	stop             func()
	restart          func()
	harness          http.Handler
	harnessRoots     map[string]harnessWorkspace
	harnessApprovals *approval.Engine
	workspaceRunner  *proc.AppContainer
	executionFault   string
	toolActivity     []toolActivity
	openWebProfile   func() error
	diagnostics      *slog.Logger
	secure           *secureTunnel
	claudeSeen       atomic.Bool
	projects         *projectRuntime
}

// SetDiagnostics enables redacted browser diagnostics before serving.
func (s *Server) SetDiagnostics(logger *slog.Logger) { s.diagnostics = logger }

// SetShutdown enables authenticated shutdown from Web Admin.
func (s *Server) SetShutdown(stop func()) { s.stop = stop }

func (s *Server) SetRestart(restart func()) { s.restart = restart }

type planAccountKey struct{}

func (s *Server) authorizedAccount() string {
	if p, ok := s.provider.(*PlanProvider); ok {
		return p.account()
	}
	return ""
}

func (s *Server) hasClientKeyLocked() bool {
	if s.projects != nil && len(s.projects.keys) != 0 {
		return true
	}
	account := s.authorizedAccount()
	for _, key := range s.keys {
		if _, ok := s.clientWorkspace(key); key.Account == account && ok {
			return true
		}
	}
	return false
}

func New(host, bootstrapKey string, timeout time.Duration) (*Server, error) {
	return NewWithProvider(host, bootstrapKey, timeout, &manualProvider{tasks: make(map[string]*task)})
}

func NewWithProvider(host, bootstrapKey string, timeout time.Duration, provider Provider) (*Server, error) {
	name, port, err := net.SplitHostPort(host)
	number, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || portErr != nil || number == 0 || port != strconv.FormatUint(number, 10) || !net.ParseIP(name).IsLoopback() {
		return nil, errors.New("gateway requires a numeric loopback host and port")
	}
	if len(bootstrapKey) < 32 {
		return nil, errors.New("Gateway requires an instance bootstrap key")
	}
	if timeout <= 0 || provider == nil {
		return nil, errors.New("gateway requires a provider and positive timeout")
	}
	manual, _ := provider.(*manualProvider)
	// Browsers omit the default HTTP port when serializing an origin.
	origin := "http://" + strings.TrimSuffix(host, ":80")
	return &Server{
		host: host, origin: origin, bootstrapKey: bootstrapKey, usedTickets: make(map[string]int64),
		timeout: timeout, keys: make(map[[32]byte]apiKey), provider: provider, manual: manual, mcp: make(map[string]*MCPManager),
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
		caps := s.provider.Capabilities()
		writeJSON(w, 200, map[string]any{"status": "ok", "provider": caps.Mode, "capabilities": caps, "web_automation": automaticWebBlocked})
	})
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, r *http.Request) {
		caps := s.provider.Capabilities()
		state := map[string]string{"status": "unavailable", "provider": caps.Mode, "web_automation": automaticWebBlocked}
		if caps.Authorization == automaticWebBlocked {
			state["code"] = automaticWebBlocked
			writeJSON(w, 503, state)
			return
		}
		s.mu.Lock()
		hasKeys := s.hasClientKeyLocked() && !s.stateFault
		s.mu.Unlock()
		if !hasKeys || !caps.Ready {
			writeJSON(w, 503, state)
			return
		}
		state["status"] = "ready"
		writeJSON(w, 200, state)
	})
	mux.HandleFunc("GET /{$}", s.admin)
	mux.HandleFunc("GET /admin/bootstrap", s.bootstrapAdmin)
	mux.HandleFunc("POST /admin/logout", s.logoutAdmin)
	mux.HandleFunc("POST /admin/keys", s.adminKeys)
	mux.HandleFunc("POST /admin/tasks", s.adminTasks)
	mux.HandleFunc("POST /admin/mcp", s.adminMCP)
	mux.HandleFunc("POST /admin/secure-tunnel", s.adminSecureTunnel)
	mux.HandleFunc("POST /admin/models", s.adminModels)
	mux.HandleFunc("POST /admin/plan", s.adminPlan)
	mux.HandleFunc("POST /admin/web", s.adminWebProfile)
	mux.HandleFunc("POST /admin/stop", s.adminStop)
	mux.HandleFunc("POST /admin/harness/approval", s.adminHarnessApproval)
	mux.HandleFunc("POST /admin/execution", s.adminExecution)
	mux.HandleFunc("POST /admin/project", s.adminProject)
	mux.HandleFunc("GET /admin/projects/live", s.adminProjectLive)
	mux.HandleFunc("POST /native/project", s.nativeProjectRequest)
	mux.HandleFunc("POST /native/project-session", s.nativeProjectSession)
	mux.HandleFunc("GET /admin/live", s.adminLive)
	mux.HandleFunc("GET /admin/handoffs", s.adminHandoffs)
	mux.HandleFunc("GET /v1/models", s.authorize(s.models))
	mux.HandleFunc("POST /v1/messages", s.inferenceEndpoint(s.messages))
	mux.HandleFunc("POST /v1/chat/completions", s.inferenceEndpoint(s.openAI))
	mux.HandleFunc("POST /v1/responses", s.inferenceEndpoint(s.openAI))
	if s.harness != nil {
		mux.Handle("/mcp", s.harness)
	}
	mux.HandleFunc("POST /v1/messages/count_tokens", s.inferenceEndpoint(s.countTokens))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if !s.matchesHost(r.Host) {
			s.adminDiagnostic(r, "host_denied")
			http.Error(w, "host denied", http.StatusForbidden)
			return
		}
		if !s.allowsOrigin(r) {
			s.adminDiagnostic(r, "origin_denied")
			http.Error(w, "origin denied", http.StatusForbidden)
			return
		}
		s.adminDiagnostic(r, "routed")
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) matchesHost(host string) bool {
	return host == s.host || "http://"+host == s.origin
}

func (s *Server) allowsOrigin(r *http.Request) bool {
	origin := r.Header.Values("Origin")
	canonical := len(origin) == 1 && origin[0] == s.origin
	if r.Method != http.MethodPost || !strings.HasPrefix(r.URL.Path, "/admin/") {
		return len(origin) == 0 || canonical
	}
	site := r.Header.Values("Sec-Fetch-Site")
	sameOrigin := len(site) == 1 && site[0] == "same-origin"
	if len(site) != 0 && !sameOrigin {
		return false
	}
	// Privacy policy can suppress Origin on a navigation. Only explicit
	// same-origin browser metadata can stand in for it. The form handler still
	// requires a live session and its CSRF token in every case.
	return canonical || sameOrigin && (len(origin) == 0 || len(origin) == 1 && origin[0] == "null")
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
		digest := sha256.Sum256([]byte(key))
		client, allowed := s.keys[digest]
		selected, scopeOK := s.clientWorkspace(client)
		var project *projectSession
		if s.projects != nil {
			project = s.projects.keys[digest]
		}
		s.mu.Unlock()
		ctx := r.Context()
		if project != nil && project.ctx.Err() == nil {
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(ctx)
			defer cancel()
			defer context.AfterFunc(project.ctx, cancel)()
			allowed, scopeOK, selected = true, true, project.workspace
		}
		if !allowed {
			writeRequestError(w, r, 401, "authentication_error", "INVALID_API_KEY", "Invalid gateway credential.")
			return
		}
		if client.Account != s.authorizedAccount() {
			writeRequestError(w, r, 403, "permission_error", "KEY_ACCOUNT_MISMATCH", "The client credential does not authorize the current route.")
			return
		}
		if !scopeOK {
			writeRequestError(w, r, 403, "permission_error", "KEY_WORKSPACE_MISMATCH", "This client credential is bound to a workspace that is unavailable.")
			return
		}
		ctx = context.WithValue(ctx, planAccountKey{}, client.Account)
		if selected.root != nil {
			ctx = context.WithValue(ctx, harnessWorkspaceKey{}, selected)
		}
		next(w, r.WithContext(ctx))
	}
}

func (s *Server) clientWorkspace(client apiKey) (harnessWorkspace, bool) {
	if client.Workspace == "" {
		if _, managed := s.provider.(blockedWebProvider); managed {
			return harnessWorkspace{}, s.harnessRoots[defaultHarnessWorkspace].root == nil
		}
		return s.harnessRoots[defaultHarnessWorkspace], true
	}
	root, ok := s.harnessRoots[client.Workspace]
	return root, ok && root.scope == client.WorkspaceScope
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	models := s.catalog()
	data := make([]map[string]any, 0, len(models))
	if r.Header.Get("Anthropic-Version") == "" && r.Header.Get("X-API-Key") == "" {
		for _, m := range models {
			data = append(data, map[string]any{"id": m.ID, "object": "model", "created": m.Created.Unix(), "owned_by": m.Owner})
		}
		writeJSON(w, 200, map[string]any{"object": "list", "data": data})
		return
	}
	var first, last any
	for _, m := range models {
		data = append(data, map[string]any{"id": m.ID, "type": "model", "display_name": m.Name, "created_at": m.Created.UTC().Format(time.RFC3339)})
	}
	if len(models) > 0 {
		first, last = models[0].ID, models[len(models)-1].ID
	}
	writeJSON(w, 200, map[string]any{"data": data, "has_more": false, "first_id": first, "last_id": last})
}

func (s *Server) hasModel(id string) bool {
	return s.resolveModel(id) != ""
}

func findModel(models []Model, id string) Model {
	for _, m := range models {
		if m.ID == id {
			return m
		}
	}
	return Model{}
}

func (s *Server) resolveModel(id string) string {
	models := s.provider.Models()
	if findModel(models, id).ID != "" {
		return id
	}
	s.mu.Lock()
	target := s.settings.Aliases[id]
	s.mu.Unlock()
	return findModel(models, target).ID
}

func (s *Server) catalog() []Model {
	models := append([]Model(nil), s.provider.Models()...)
	aliases := make([]Model, 0)
	s.mu.Lock()
	for id, target := range s.settings.Aliases {
		m := findModel(models, target)
		if m.ID != "" && findModel(models, id).ID == "" {
			m.Name, m.ID = m.Name+" ("+target+")", id
			aliases = append(aliases, m)
		}
	}
	s.mu.Unlock()
	sort.Slice(aliases, func(i, j int) bool { return aliases[i].ID < aliases[j].ID })
	return append(models, aliases...)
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

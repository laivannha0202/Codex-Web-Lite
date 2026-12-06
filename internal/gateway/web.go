package gateway

import (
	"context"
	"net/http"
	"strings"
	"time"
)

const automaticWebBlocked = "AUTOMATIC_WEB_BACKEND_BLOCKED"

// ChatGPTWebURL is the only destination opened by the interactive Web launcher.
const ChatGPTWebURL = "https://chatgpt.com/"

// SetWebProfile adds an interactive browser launch to the authenticated Dashboard.
func (s *Server) SetWebProfile(open func() error) { s.openWebProfile = open }

func (s *Server) adminWebProfile(w http.ResponseWriter, r *http.Request) {
	if !s.adminForm(w, r, 4096) {
		return
	}
	if s.openWebProfile == nil {
		http.NotFound(w, r)
		return
	}
	if err := s.openWebProfile(); err != nil {
		s.renderAdminView(w, r, http.StatusServiceUnavailable, adminPage{
			WebError: "Không mở được hồ sơ riêng. Kiểm tra Microsoft Edge, quyền thư mục và chính sách Edge UserDataDir.",
		})
		return
	}
	http.Redirect(w, r, "/#chatgpt-web", http.StatusSeeOther)
}

type blockedWebProvider struct{ handoff *manualProvider }

// NewWeb serves the Web Dashboard and reports the missing automatic Web route.
// The browser owns the user's web session. This provider holds no model grant.
func NewWeb(host, bootstrapKey string, timeout time.Duration) (*Server, error) {
	p := &manualProvider{tasks: make(map[string]*task), workspaceRequired: true}
	s, err := NewWithProvider(host, bootstrapKey, timeout, blockedWebProvider{handoff: p})
	if err != nil {
		return nil, err
	}
	s.manual = p
	return s, nil
}

func (p blockedWebProvider) Capabilities() ProviderCapabilities {
	if caps := p.handoff.Capabilities(); caps.GatewayHarness {
		return caps
	}
	return ProviderCapabilities{Mode: "chatgpt_web", Authorization: automaticWebBlocked, TokenCounting: "unavailable"}
}

func (p blockedWebProvider) Models() []Model {
	if p.Capabilities().GatewayHarness {
		return p.handoff.Models()
	}
	return nil
}

func (p blockedWebProvider) Open(ctx context.Context, req InferenceRequest) (Turn, error) {
	return p.handoff.Open(ctx, req)
}

func (p blockedWebProvider) CountTokens(ctx context.Context, req InferenceRequest) (int, error) {
	if !p.Capabilities().GatewayHarness {
		return 0, webUnavailable()
	}
	return p.handoff.CountTokens(ctx, req)
}

func webUnavailable() *inferenceError {
	return &inferenceError{http.StatusServiceUnavailable, automaticWebBlocked,
		"Automatic ChatGPT Web inference requires an authorized integration."}
}

func (s *Server) blockedWeb() bool {
	p, web := s.provider.(blockedWebProvider)
	return web && !p.Capabilities().GatewayHarness
}

func (s *Server) inferenceEndpoint(next http.HandlerFunc) http.HandlerFunc {
	return s.authorize(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/messages" && strings.HasPrefix(strings.ToLower(r.UserAgent()), "claude-cli/") {
			s.claudeSeen.Store(true)
		}
		if s.blockedWeb() {
			failure := webUnavailable()
			writeRequestError(w, r, failure.Status, "api_error", failure.Code, failure.Detail)
			return
		}
		next(w, r)
	})
}

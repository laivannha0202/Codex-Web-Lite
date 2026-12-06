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

type blockedWebProvider struct{}

// NewWeb serves the Web Dashboard and reports the missing automatic Web route.
// The browser owns the user's web session. This provider holds no model grant.
func NewWeb(host, bootstrapKey string, timeout time.Duration) (*Server, error) {
	return NewWithProvider(host, bootstrapKey, timeout, blockedWebProvider{})
}

func (blockedWebProvider) Capabilities() ProviderCapabilities {
	return ProviderCapabilities{Mode: "chatgpt_web", Authorization: automaticWebBlocked, TokenCounting: "unavailable"}
}

func (blockedWebProvider) Models() []Model { return nil }

func (blockedWebProvider) Open(context.Context, InferenceRequest) (Turn, error) {
	return nil, webUnavailable()
}

func (blockedWebProvider) CountTokens(context.Context, InferenceRequest) (int, error) {
	return 0, webUnavailable()
}

func webUnavailable() *inferenceError {
	return &inferenceError{http.StatusServiceUnavailable, automaticWebBlocked,
		"Automatic ChatGPT Web inference requires an authorized integration."}
}

func (s *Server) blockedWeb() bool {
	_, blocked := s.provider.(blockedWebProvider)
	return blocked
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

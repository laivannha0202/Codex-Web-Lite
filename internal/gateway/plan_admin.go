package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/chatgptplan"
	"github.com/laivannha0202/codex-web-lite/internal/secret"
)

type planAdminView struct {
	Account  string
	Accounts []chatgptplan.Account
	Models   []Model
}

func (p *PlanProvider) adminView() *planAdminView {
	p.mu.RLock()
	view := &planAdminView{Account: p.state.account, Models: p.state.models}
	p.mu.RUnlock()
	view.Accounts, _ = p.store.Accounts()
	return view
}

func (p *PlanProvider) signIn(ctx context.Context, label string, diagnostic func(string)) error {
	host, err := p.store.HostID()
	if err != nil {
		return err
	}
	reg := chatgptplan.Registration{HostID: host}
	if label != "" {
		a, ok, err := p.store.Account(label)
		if err != nil || !ok {
			return &inferenceError{400, "AUTH_REQUIRED", "Select a saved account to reauthorize."}
		}
		reg.ClientID, reg.Subject = a.ClientID, a.Subject
	}
	oidc, err := chatgptplan.NewOIDC(ctx, chatgptplan.Issuer)
	if err != nil {
		diagnostic("oauth_discovery_failed")
		return &inferenceError{502, "OAUTH_DISCOVERY_FAILED", "Could not load the OpenAI sign-in configuration."}
	}
	browserOpened := false
	browser := func(target string) error {
		if p.browser == nil {
			return errors.New("system browser opener required")
		}
		if err := p.browser(target); err != nil {
			return err
		}
		if browserOpened {
			diagnostic("oauth_invalid_grant_retry_browser_opened")
		} else {
			diagnostic("oauth_browser_opened")
		}
		browserOpened = true
		return nil
	}
	profile, err := chatgptplan.SignIn(ctx, reg, browser, oidc.Verify)
	if err != nil {
		if errors.Is(err, chatgptplan.ErrConsentDeclined) {
			diagnostic("oauth_consent_declined")
			return &inferenceError{403, "CONSENT_REQUIRED", "ChatGPT authorization was declined."}
		}
		var stage *chatgptplan.SignInError
		if !errors.As(err, &stage) {
			return err
		}
		diagnostic("oauth_" + stage.Stage + "_failed")
		var tokenFailure *chatgptplan.TokenExchangeError
		if errors.As(err, &tokenFailure) {
			detail := tokenFailure.Kind
			if tokenFailure.Status != 0 {
				detail = fmt.Sprintf("HTTP %d · %s", tokenFailure.Status, detail)
			}
			if tokenFailure.Reason != "" {
				detail += " · " + tokenFailure.Reason
			}
			diagnostic("oauth_token_" + detail)
			return &inferenceError{502, "OAUTH_TOKEN_EXCHANGE_FAILED", detail}
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return &inferenceError{502, "OAUTH_SIGN_IN_FAILED", "OpenAI sign-in stopped at " + stage.Stage + ". Start a fresh sign-in from the Dashboard."}
	}
	diagnostic("oauth_identity_verified")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := p.clearReceipt(); err != nil {
		return &inferenceError{500, "STATE_WRITE_FAILED", "Could not clear the previous verified account selection."}
	}
	p.replace(planState{status: "AUTH_REQUIRED"})
	account, err := p.store.Save(profile, label)
	if err != nil {
		diagnostic("oauth_profile_save_failed")
		return err
	}
	diagnostic("oauth_profile_saved")
	return p.loadCatalog(ctx, account.Label)
}

func (p *PlanProvider) signOut(ctx context.Context, label string) error {
	p.mu.RLock()
	active := p.state.account == label
	p.mu.RUnlock()
	if active {
		if err := p.clearReceipt(); err != nil {
			return err
		}
		p.replace(planState{status: "AUTH_REQUIRED"})
	}
	profile, err := p.store.Profile(label)
	if err != nil && !errors.Is(err, secret.ErrNotFound) {
		return err
	}
	var revokeErr error
	if err == nil {
		revokeErr = chatgptplan.Revoke(ctx, profile)
	}
	if err := p.store.Remove(label); err != nil {
		return err
	}
	if revokeErr != nil {
		return &inferenceError{502, "REVOCATION_UNCONFIRMED", "Local credentials cleared. Check ChatGPT account settings to confirm remote revocation."}
	}
	return nil
}

func (s *Server) adminPlan(w http.ResponseWriter, r *http.Request) {
	if !s.adminForm(w, r, 4096) {
		return
	}
	p, ok := s.provider.(*PlanProvider)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if !p.admin.TryLock() {
		s.renderAdmin(w, r, 409, "", "Một thao tác tài khoản khác đang chạy.")
		return
	}
	defer p.admin.Unlock()
	action, label := r.PostForm.Get("action"), r.PostForm.Get("account")
	timeout := 60 * time.Second
	if action == "login" || action == "add" {
		timeout = 11 * time.Minute
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	var err error
	diagnostic := func(decision string) { s.adminDiagnostic(r, decision) }
	switch action {
	case "add":
		err = p.signIn(ctx, "", diagnostic)
	case "login":
		if label == "" {
			err = &inferenceError{400, "AUTH_REQUIRED", "Select a saved account."}
		} else {
			err = p.signIn(ctx, label, diagnostic)
		}
	case "catalog":
		err = p.clearReceipt()
		if err == nil {
			err = p.loadCatalog(ctx, label)
		}
	case "verify":
		err = p.clearReceipt()
		if err == nil {
			err = p.verify(ctx, r.PostForm.Get("model"))
		}
	case "logout":
		err = p.signOut(ctx, label)
	default:
		http.Error(w, "invalid plan action", 400)
		return
	}
	if err != nil {
		s.adminDiagnostic(r, "plan_action_failed")
		failure := providerError(err)
		s.renderAdmin(w, r, failure.Status, "", failure.Code+" · "+failure.Detail)
		return
	}
	s.adminDiagnostic(r, "plan_action_ok")
	http.Redirect(w, r, "/#accounts", http.StatusSeeOther)
}

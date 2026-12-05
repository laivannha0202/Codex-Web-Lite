package gateway

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/chatgptplan"
	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/secret"
)

type planStream interface {
	Run(func(chatgptplan.ResponseEvent) error) error
	Close()
}

type PlanProvider struct {
	store   *chatgptplan.Store
	browser func(string) error
	// Admin actions serialize authorization, account switches and model checks.
	admin sync.Mutex
	mu    sync.RWMutex
	state planState
	slots chan struct{}
	open  func(context.Context, string, chatgptplan.ResponsesRequest) (planStream, error)
}

type planState struct {
	account, model, status string
	models                 []Model
	// Replacing the account or model cancels all requests bound to this route.
	ctx    context.Context
	cancel context.CancelFunc
}

func OpenPlanProvider(dir string, browser func(string) error) (*PlanProvider, error) {
	dir = filepath.Join(dir, "plan")
	if err := config.EnsurePrivateDir(dir); err != nil {
		return nil, err
	}
	vault, err := secret.OpenAt(filepath.Join(dir, "secrets"))
	if err != nil {
		return nil, err
	}
	if vault.Backend() != "dpapi" {
		return nil, errors.New("Gateway Plan requires Windows DPAPI")
	}
	store, err := chatgptplan.OpenStoreAt(dir, vault)
	if err != nil {
		return nil, err
	}
	return &PlanProvider{store: store, browser: browser, slots: make(chan struct{}, 8),
		state: planState{status: "AUTH_REQUIRED"},
		open: func(ctx context.Context, label string, req chatgptplan.ResponsesRequest) (planStream, error) {
			stream, err := store.OpenResponse(ctx, label, req)
			if err != nil {
				return nil, err
			}
			return stream, nil
		},
	}, nil
}

func (p *PlanProvider) Capabilities() ProviderCapabilities {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return ProviderCapabilities{
		Mode: "chatgpt_plan", Authorization: p.state.status, Ready: p.state.status == "VERIFIED",
		ToolCalls: true, Incremental: true, TokenCounting: "estimated",
	}
}

func (p *PlanProvider) Models() []Model {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.state.model == "" {
		return nil
	}
	return []Model{findModel(p.state.models, p.state.model)}
}

func (p *PlanProvider) account() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.state.account
}

func (p *PlanProvider) verifiedAccount() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.state.status != "VERIFIED" {
		return ""
	}
	return p.state.account
}

func (p *PlanProvider) Close() { p.replace(planState{status: "AUTH_REQUIRED"}) }

func (p *PlanProvider) replace(next planState) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state.cancel != nil {
		p.state.cancel()
	}
	p.state = next
}

func (p *PlanProvider) loadCatalog(ctx context.Context, label string) error {
	p.replace(planState{account: label, status: "CONSENT_REQUIRED"})
	account, ok, err := p.store.Account(label)
	if err != nil || !ok {
		return &inferenceError{401, "AUTH_REQUIRED", "Sign in to the selected ChatGPT account."}
	}
	if !account.PlanEnabled {
		return &inferenceError{403, "CONSENT_REQUIRED", "Authorize ChatGPT plan usage before loading models."}
	}
	catalog, err := p.store.Catalog(ctx, label)
	if err != nil {
		failure := planError(ctx, err)
		p.replace(planState{account: label, status: failure.Code})
		return failure
	}
	models := make([]Model, 0, len(catalog))
	for _, m := range catalog {
		models = append(models, Model{m.Slug, m.DisplayName, "chatgpt_plan", time.Unix(0, 0)})
	}
	p.replace(planState{account: label, models: models, status: "MODEL_CHECK_REQUIRED"})
	return nil
}

func (p *PlanProvider) verify(ctx context.Context, model string) error {
	p.mu.RLock()
	account, models := p.state.account, p.state.models
	p.mu.RUnlock()
	if findModel(models, model).ID == "" {
		return &inferenceError{404, "MODEL_NOT_AVAILABLE", "Select a model from the loaded account catalog."}
	}
	p.replace(planState{account: account, models: models, status: "MODEL_CHECK_REQUIRED"})
	req := InferenceRequest{Model: model, Messages: []Message{{Role: "user", Content: []ContentBlock{{Type: "text", Text: "Reply with a brief greeting for the Gateway connection check."}}}}}
	upstream, err := p.open(ctx, account, planPayload(req))
	if err != nil {
		return planError(ctx, err)
	}
	defer upstream.Close()
	turn := planTurn{id: "msg_" + token(), stream: upstream, request: req}
	result, err := collect(ctx, &turn, nil)
	if err != nil {
		return err
	}
	if len(result.blocks) == 0 || result.blocks[0].Text == "" {
		return &inferenceError{502, "PROVIDER_ERROR", "The verification turn returned no text."}
	}
	a, ok, err := p.store.Account(account)
	if err != nil || !ok || ctx.Err() != nil {
		return &inferenceError{409, "AUTH_REQUIRED", "The verified account is no longer available."}
	}
	receipt := planReceipt{a.Label, a.ClientID, a.Subject, model}
	if err := config.WriteAtomic(p.receiptPath(), receipt); err != nil {
		return &inferenceError{500, "STATE_WRITE_FAILED", "Could not store the verified model selection."}
	}
	p.activate(account, model, models)
	return nil
}

func (p *PlanProvider) activate(account, model string, models []Model) {
	route, cancel := context.WithCancel(context.Background())
	p.replace(planState{account: account, model: model, models: models, status: "VERIFIED", ctx: route, cancel: cancel})
}

type planReceipt struct {
	Account, ClientID, Subject, Model string
}

func (p *PlanProvider) receiptPath() string {
	return filepath.Join(p.store.Dir(), "verified-model.json")
}

func (p *PlanProvider) clearReceipt() error {
	err := os.Remove(p.receiptPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Restore checks the saved registration and refreshes its catalog. Startup
// performs no inference and never chooses an account or replacement model.
func (p *PlanProvider) Restore(ctx context.Context) {
	if !p.admin.TryLock() {
		return
	}
	defer p.admin.Unlock()
	file, err := os.Open(p.receiptPath())
	if err != nil {
		return
	}
	var receipt planReceipt
	err = decode(io.LimitReader(file, 4096), &receipt)
	file.Close()
	if err != nil || receipt.Account == "" || receipt.Model == "" {
		return
	}
	a, ok, err := p.store.Account(receipt.Account)
	if err != nil || !ok || a.ClientID != receipt.ClientID || a.Subject != receipt.Subject {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if p.loadCatalog(ctx, a.Label) != nil {
		return
	}
	p.mu.RLock()
	models := p.state.models
	p.mu.RUnlock()
	if ctx.Err() == nil && findModel(models, receipt.Model).ID != "" {
		p.activate(a.Label, receipt.Model, models)
	}
}

func (p *PlanProvider) CountTokens(_ context.Context, req InferenceRequest) (int, error) {
	return estimateInput(req), nil
}

func (p *PlanProvider) Open(ctx context.Context, req InferenceRequest) (Turn, error) {
	p.mu.RLock()
	state := p.state
	p.mu.RUnlock()
	if state.status != "VERIFIED" {
		return nil, &inferenceError{503, state.status, "Load an authorized account and verify a selected model in Web Admin."}
	}
	if keyAccount, _ := ctx.Value(planAccountKey{}).(string); keyAccount != state.account {
		return nil, &inferenceError{403, "KEY_ACCOUNT_MISMATCH", "The client credential does not authorize the current route."}
	}
	if req.Model != state.model {
		return nil, &inferenceError{404, "MODEL_NOT_AVAILABLE", "This model is not selected for the authorized account."}
	}
	if len(req.StopSequences) != 0 {
		return nil, &inferenceError{400, "CAPABILITY_NOT_SUPPORTED", "The Plan route does not support custom stop sequences."}
	}
	for _, tool := range req.Tools {
		if !planToolName.MatchString(tool.Name) {
			return nil, &inferenceError{400, "CAPABILITY_NOT_SUPPORTED", "A tool name cannot be represented as a Responses function name."}
		}
	}
	select {
	case p.slots <- struct{}{}:
	default:
		return nil, &inferenceError{429, "GATEWAY_BUSY", "All Automatic inference slots are busy."}
	}
	child, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(state.ctx, cancel)
	release := func() {
		stop()
		cancel()
		<-p.slots
	}
	if state.ctx.Err() != nil {
		release()
		return nil, planError(child, context.Canceled)
	}
	upstream, err := p.open(child, state.account, planPayload(req))
	if err != nil {
		failure := planError(child, err)
		release()
		p.markUnavailable(state, failure)
		return nil, failure
	}
	return &planTurn{id: "msg_" + token(), request: req, stream: upstream, ctx: child, release: release,
		onFailure: func(failure *inferenceError) { p.markUnavailable(state, failure) }}, nil
}

func (p *PlanProvider) markUnavailable(state planState, failure *inferenceError) {
	switch failure.Code {
	case "AUTH_REQUIRED", "AUTH_REVOKED", "PLAN_NOT_ELIGIBLE", "MODEL_NOT_AVAILABLE", "USAGE_LIMIT_REACHED":
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.state.ctx == state.ctx {
			p.state.cancel()
			p.state.status, p.state.model = failure.Code, ""
			_ = p.clearReceipt()
		}
	}
}

func planError(ctx context.Context, err error) *inferenceError {
	if ctx.Err() != nil {
		return providerError(ctx.Err())
	}
	var api *chatgptplan.APIError
	var stream *chatgptplan.StreamFailure
	var code string
	switch {
	case errors.As(err, &api):
		code = api.Code
	case errors.As(err, &stream):
		code = stream.Code
	}
	switch code {
	case "subscription_sharing_usage_limit_exceeded", "rate_limit_exceeded":
		return &inferenceError{429, "USAGE_LIMIT_REACHED", "The selected ChatGPT plan or workspace has reached its usage limit."}
	case "subscription_sharing_usage_unavailable":
		return &inferenceError{503, "PROVIDER_UNAVAILABLE", "ChatGPT plan usage is currently unavailable."}
	case "subscription_sharing_user_not_eligible", "subscription_sharing_route_not_supported":
		return &inferenceError{403, "PLAN_NOT_ELIGIBLE", "The account, workspace or route is ineligible for ChatGPT plan usage."}
	case "subscription_sharing_unsupported_capability":
		return &inferenceError{400, "CAPABILITY_NOT_SUPPORTED", "ChatGPT Plan rejected a request field or capability for this model."}
	case "invalid_grant", "invalid_token", "subscription_sharing_invalid_user":
		return &inferenceError{401, "AUTH_REVOKED", "Reauthorize the selected ChatGPT account."}
	case "model_not_found", "model_not_available":
		return &inferenceError{404, "MODEL_NOT_AVAILABLE", "The selected model is no longer available for this account."}
	}
	switch {
	case errors.Is(err, os.ErrNotExist), errors.Is(err, secret.ErrNotFound):
		return &inferenceError{401, "AUTH_REQUIRED", "Sign in to the selected ChatGPT account."}
	case api != nil:
		switch api.Status {
		case http.StatusUnauthorized:
			return &inferenceError{401, "AUTH_REVOKED", "Reauthorize the selected ChatGPT account."}
		case http.StatusForbidden, http.StatusPaymentRequired:
			return &inferenceError{403, "PLAN_NOT_ELIGIBLE", "The selected plan or workspace does not authorize this request."}
		case http.StatusTooManyRequests:
			return &inferenceError{429, "USAGE_LIMIT_REACHED", "The selected ChatGPT account reached a request or usage limit."}
		case http.StatusBadRequest, http.StatusUnprocessableEntity:
			return &inferenceError{400, "CAPABILITY_NOT_SUPPORTED", "ChatGPT Plan rejected a request field or capability for this model."}
		}
	case stream != nil:
		return &inferenceError{502, "STREAM_INTERRUPTED", "ChatGPT closed the response before completion."}
	}
	return &inferenceError{502, "PROVIDER_UNAVAILABLE", "The authorized ChatGPT Plan request could not be completed."}
}

package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/chatgptplan"
)

func TestPlanKeyCannotFollowAnAccountSwitch(t *testing.T) {
	p := &PlanProvider{slots: make(chan struct{}, 1), state: planState{status: "AUTH_REQUIRED"}}
	p.open = func(context.Context, string, chatgptplan.ResponsesRequest) (planStream, error) {
		t.Fatal("an unverified or mismatched route reached the provider")
		return nil, nil
	}
	t.Cleanup(p.Close)
	const host = "127.0.0.1:8787"
	s, err := NewWithProvider(host, fixtureBootstrapKey, time.Second, p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.mutateKey("create", "", "unverified", ""); err == nil {
		t.Fatal("issued a Plan key before verification")
	}
	models := []Model{{ID: "fixture-model"}}
	p.activate("first", "fixture-model", models)
	key, err := s.mutateKey("create", "", "first-account", "")
	if err != nil {
		t.Fatal(err)
	}
	modelsFor := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, request(t.Context(), http.MethodGet, "http://"+host+"/v1/models", key, ""))
		return rec
	}
	if response := modelsFor(); response.Code != 200 || !strings.Contains(response.Body.String(), "fixture-model") {
		t.Fatalf("first account did not see its selected model: %d", response.Code)
	}
	p.activate("second", "fixture-model", models)
	if response := modelsFor(); response.Code != 403 || !strings.Contains(response.Body.String(), "KEY_ACCOUNT_MISMATCH") {
		t.Fatalf("first account key reached the second catalog: %d", response.Code)
	}
	// Recheck inside Open for a request authorized right before a switch.
	old := context.WithValue(t.Context(), planAccountKey{}, "first")
	if _, err := p.Open(old, InferenceRequest{Model: "fixture-model"}); providerError(err).Code != "KEY_ACCOUNT_MISMATCH" {
		t.Fatal("an old authenticated request reached the new account")
	}
}

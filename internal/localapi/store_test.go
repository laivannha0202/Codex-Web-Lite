package localapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestDeltaTurnCarriesPriorConversation: Codex sends only the new message when
// it names `previous_response_id`; the paste must still hold the whole thread.
func TestDeltaTurnCarriesPriorConversation(t *testing.T) {
	p := newProvider(t)
	h := p.Handler()
	first := runTurn(t, h, p, map[string]any{
		"model": SlugWeb, "stream": false, "input": "FIRST-TURN-CONTEXT",
	})
	// The stored id is the one this provider answered with.
	id := first
	second := runTurnAsync(t, h, p, map[string]any{
		"model": SlugWeb, "stream": false, "input": "SECOND-TURN-DELTA",
		"previous_response_id": id,
	})
	claim := do(t, h, http.MethodGet, "/control/claim?id="+second, p.ControlToken, nil)
	if claim.Code != http.StatusOK {
		t.Fatalf("claim: %d %s", claim.Code, claim.Body)
	}
	body := claim.Body.String()
	for _, want := range []string{"FIRST-TURN-CONTEXT", "SECOND-TURN-DELTA"} {
		if !strings.Contains(body, want) {
			t.Fatalf("the delta turn's prompt lacks %s: %s", want, body)
		}
	}
}

// TestStoreDropsAConversationItNeverAnswered: an unknown predecessor is not an
// error, it is simply no context, so a Codex restart still renders its input.
func TestStoreDropsAConversationItNeverAnswered(t *testing.T) {
	s := NewStore()
	if items, ok := s.Previous("resp_unknown"); ok || items != nil {
		t.Fatalf("unknown id returned %v, %v", items, ok)
	}
	s.Record("resp_a", []map[string]any{{"role": "user", "content": "x"}}, "s1")
	items, ok := s.Previous("resp_a")
	if !ok || len(items) != 1 {
		t.Fatalf("stored conversation = %v, %v", items, ok)
	}
}

// runTurn posts one turn, claims it and finishes it, returning the id this
// provider answered with.
func runTurn(t *testing.T, h http.Handler, p *Provider, body map[string]any) string {
	t.Helper()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- do(t, h, http.MethodPost, "/v1/responses", p.Token, body) }()
	id := waitForTask(t, p)
	if rec := do(t, h, http.MethodPost, "/control/push", p.ControlToken, map[string]any{"id": id, "text": "ok"}); rec.Code != http.StatusOK {
		t.Fatalf("push: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, h, http.MethodPost, "/control/finish", p.ControlToken, map[string]any{"id": id}); rec.Code != http.StatusOK {
		t.Fatalf("finish: %d %s", rec.Code, rec.Body)
	}
	rec := <-done
	if rec.Code != http.StatusOK {
		t.Fatalf("responses = %d %s", rec.Code, rec.Body)
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.ID == "" {
		t.Fatalf("response carries no id: %s", rec.Body)
	}
	return out.ID
}

// runTurnAsync starts a turn and returns its task id without answering it.
func runTurnAsync(t *testing.T, h http.Handler, p *Provider, body map[string]any) string {
	t.Helper()
	go func() { _ = do(t, h, http.MethodPost, "/v1/responses", p.Token, body) }()
	return waitForTask(t, p)
}

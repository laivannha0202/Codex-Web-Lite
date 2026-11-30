package localapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// bridgeArmed reports the task the provider was asked to arm, so the test can
// prove the turn is armed before any tool call can arrive.
type bridgeArmed struct{ armed chan string }

func (b bridgeArmed) Arm(task string) {
	select {
	case b.armed <- task:
	default:
	}
}

func (b bridgeArmed) Disarm() {}

// TestTaskDeliverCompletesTheCodexTurn: the conversation's own task_deliver is
// the end of the turn. No push, claim or finish from a human is involved, and
// the text Codex receives is exactly what was delivered.
func TestTaskDeliverCompletesTheCodexTurn(t *testing.T) {
	p := newProvider(t)
	armed := bridgeArmed{armed: make(chan string, 1)}
	p.Turns = armed
	h := p.Handler()

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- do(t, h, http.MethodPost, "/v1/responses", p.Token, map[string]any{
			"model": SlugWeb, "input": "add one line to notes.txt", "stream": false,
		})
	}()
	id := waitForTask(t, p)

	select {
	case got := <-armed.armed:
		if got != id {
			t.Fatalf("armed %q, want the registered task %q", got, id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the turn was never armed, so the task tools would not exist")
	}

	if err := p.Deliver(id, "wrote the line; `go test ./...` is green"); err != nil {
		t.Fatalf("deliver: %v", err)
	}
	rec := <-done
	if rec.Code != http.StatusOK {
		t.Fatalf("responses: %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Status string `json:"status"`
		Output []struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Status != "completed" || len(out.Output) != 1 || len(out.Output[0].Content) != 1 {
		t.Fatalf("response = %+v", out)
	}
	if out.Output[0].Content[0].Text != "wrote the line; `go test ./...` is green" {
		t.Errorf("Codex received %q", out.Output[0].Content[0].Text)
	}
	if t2, _ := p.Board().Task(id); t2.State != "delivered" {
		t.Errorf("task state = %q, want delivered", t2.State)
	}
}

// TestTaskPromptCarriesTheToolResults: a conversation that lost the task in its
// chat can read it back, including what the tools already returned.
func TestTaskPromptCarriesTheToolResults(t *testing.T) {
	p := newProvider(t)
	h := p.Handler()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- do(t, h, http.MethodPost, "/v1/responses", p.Token, map[string]any{
			"model": SlugWeb, "input": "what changed?", "stream": false,
		})
	}()
	id := waitForTask(t, p)
	if err := p.Deliver(id, "two files"); err != nil {
		t.Fatalf("deliver: %v", err)
	}
	<-done
	text, err := p.TaskPrompt(id)
	if err != nil {
		t.Fatalf("prompt: %v", err)
	}
	if !strings.Contains(text, "what changed?") || !strings.Contains(text, "two files") {
		t.Errorf("prompt lost the turn or its tool results: %q", text)
	}
}

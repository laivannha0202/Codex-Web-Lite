package localapi

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
)

// TestCompactInstallsASummaryAsHistory: Codex asks for a checkpoint, the Web
// conversation answers with the summary, and the installed history is that
// summary plus the recent user messages — never the old tool transcript.
func TestCompactInstallsASummaryAsHistory(t *testing.T) {
	p := newProvider(t)
	h := p.Handler()
	done := make(chan string, 1)
	go func() {
		rec := do(t, h, http.MethodPost, "/v1/responses/compact", p.Token, map[string]any{
			"model": SlugWeb,
			"input": []map[string]any{
				{"type": "message", "role": "user", "content": []map[string]any{{"type": "input_text", "text": "KEEP-THE-GOAL"}}},
				{"type": "function_call", "call_id": "c1", "name": "read_file", "arguments": "{}"},
				{"type": "function_call_output", "call_id": "c1", "output": "OLD-TOOL-OUTPUT"},
				{"type": "compaction_trigger"},
			},
		})
		done <- rec.Body.String()
	}()
	id := waitForTask(t, p)
	if rec := do(t, h, http.MethodPost, "/control/push", p.ControlToken, map[string]any{"id": id, "text": "CHECKPOINT-SUMMARY"}); rec.Code != http.StatusOK {
		t.Fatalf("push: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, h, http.MethodPost, "/control/finish", p.ControlToken, map[string]any{"id": id}); rec.Code != http.StatusOK {
		t.Fatalf("finish: %d %s", rec.Code, rec.Body)
	}
	body := <-done
	for _, want := range []string{"CHECKPOINT-SUMMARY", "KEEP-THE-GOAL"} {
		if !strings.Contains(body, want) {
			t.Fatalf("compacted history lacks %s: %s", want, body)
		}
	}
	if strings.Contains(body, "OLD-TOOL-OUTPUT") {
		t.Errorf("the old transcript survived compaction: %s", body)
	}
}

// TestCompactWithoutASummaryFailsLoudly: an empty answer is not a checkpoint,
// and a thread that was not compacted must not look compacted.
func TestCompactWithoutASummaryFailsLoudly(t *testing.T) {
	p := newProvider(t)
	h := p.Handler()
	done := make(chan int, 1)
	go func() {
		rec := do(t, h, http.MethodPost, "/v1/responses/compact", p.Token, map[string]any{
			"model": SlugWeb, "input": []map[string]any{{"type": "compaction_trigger"}},
		})
		done <- rec.Code
	}()
	id := waitForTask(t, p)
	if rec := do(t, h, http.MethodPost, "/control/push", p.ControlToken, map[string]any{"id": id, "text": "   "}); rec.Code < 400 && rec.Code >= 300 {
		t.Fatalf("blank push = %d", rec.Code)
	}
	if rec := do(t, h, http.MethodPost, "/control/finish", p.ControlToken, map[string]any{"id": id}); rec.Code != http.StatusOK {
		t.Fatalf("finish: %d %s", rec.Code, rec.Body)
	}
	if code := <-done; code != http.StatusServiceUnavailable {
		t.Fatalf("compact status = %d, want 503 for an empty checkpoint", code)
	}
}

// TestCompactionItemIsTextForTheConversation: a replayed summary this bridge
// wrote is readable; one only OpenAI can decrypt is named as opaque, because
// handing the model a blob it cannot read is worse than saying so.
func TestCompactionItemIsTextForTheConversation(t *testing.T) {
	readable := compactionPrefix + base64.StdEncoding.EncodeToString([]byte("the goal was X"))
	if got := compactionText(readable); !strings.Contains(got, "the goal was X") {
		t.Errorf("readable summary = %q", got)
	}
	if got := compactionText("gAAAAB-opaque"); got != opaqueCompactionNote {
		t.Errorf("opaque summary = %q", got)
	}
}

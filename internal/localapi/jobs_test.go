package localapi

import (
	"encoding/json"
	"sync"
	"testing"
)

// register is the repeated call in these tests: one Codex turn, keyed by the id
// Codex reports, exactly as /v1/responses registers it.
func register(b *Board, key, text string) (string, bool) {
	id, created, err := b.Register(Profile{}, TurnView{Owner: "codex", Session: "s1", Key: key, Prompt: text})
	if err != nil {
		panic(err)
	}
	return id, created
}

// TestRegisterIsIdempotentPerTurn: Codex retries a turn when a response is lost.
// One retried turn must join the task already waiting, not queue a second paste
// of the same text that the operator would have to answer twice.
func TestRegisterIsIdempotentPerTurn(t *testing.T) {
	b := NewBoard()
	first, created := register(b, "turn-1", "first prompt")
	if !created {
		t.Fatal("the first registration must create a task")
	}
	again, created := register(b, "turn-1", "first prompt")
	if created || again != first {
		t.Fatalf("a retried turn created task %q (created=%v) instead of reusing %q", again, created, first)
	}
	other, created := register(b, "turn-2", "second prompt")
	if !created || other == first {
		t.Fatalf("a different turn reused %q", other)
	}
	if n := len(b.Tasks()); n != 2 {
		t.Fatalf("board holds %d tasks, want 2", n)
	}
}

// TestRegisterReplacesAClosedTurn: a key may be reused once its task ended, so a
// long thread that reuses ids is never silently answered from a stale task.
func TestRegisterReplacesAClosedTurn(t *testing.T) {
	b := NewBoard()
	first, _ := register(b, "turn-1", "first prompt")
	if _, err := b.Push(first, Piece{Kind: "text", Text: "an answer"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Finish(first, ""); err != nil {
		t.Fatal(err)
	}
	next, created := register(b, "turn-1", "a later prompt")
	if !created || next == first {
		t.Fatalf("a finished turn was reused as %q", next)
	}
}

// TestDeliveredAnswerSurvivesAReplay: the undelivered-text cursor is per task, so
// the second request for a delivered turn drains nothing. It must still carry the
// recorded answer, or Codex receives an empty reply and asks again forever.
func TestDeliveredAnswerSurvivesAReplay(t *testing.T) {
	b := NewBoard()
	id, _ := register(b, "turn-1", "prompt")
	if _, err := b.Push(id, Piece{Kind: "text", Text: "the answer"}); err != nil {
		t.Fatal(err)
	}
	if got := b.Texts(id); len(got) != 1 || got[0] != "the answer" {
		t.Fatalf("first drain = %q", got)
	}
	if _, err := b.Finish(id, ""); err != nil {
		t.Fatal(err)
	}
	b.Delivered(id)
	if got := b.Texts(id); len(got) != 0 {
		t.Fatalf("a delivered turn drained again: %q", got)
	}
	view, ok := b.Task(id)
	if !ok || view.State != "delivered" || view.Answer != "the answer" {
		t.Fatalf("recorded answer lost: %+v", view)
	}
}

// TestSecondFinishIsIgnored: a late answer for a turn already ended must not
// reopen it or change its recorded answer.
func TestSecondFinishIsIgnored(t *testing.T) {
	b := NewBoard()
	id, _ := register(b, "turn-1", "prompt")
	if _, err := b.Push(id, Piece{Kind: "text", Text: "first"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Finish(id, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Push(id, Piece{Kind: "text", Text: "second"}); err == nil {
		t.Fatal("a finished task accepted another piece")
	}
	if _, err := b.Finish(id, "operator gave up"); err != nil {
		t.Fatal(err)
	}
	if view, _ := b.Task(id); view.State != "done" || view.Answer != "first" {
		t.Fatalf("a second finish changed the turn: %+v", view)
	}
}

// TestCancelledTurnRefusesItsLateAnswer: the emergency stop wins over an answer
// that arrives afterwards, and the failed answer is what Codex is told.
func TestCancelledTurnRefusesItsLateAnswer(t *testing.T) {
	b := NewBoard()
	id, _ := register(b, "turn-1", "prompt")
	b.Cancel(id, "operator stopped it")
	if _, err := b.Push(id, Piece{Kind: "text", Text: "too late"}); err == nil {
		t.Fatal("a cancelled task accepted a late answer")
	}
	view, _ := b.Task(id)
	if view.State != "failed" {
		t.Fatalf("cancelled turn state = %q", view.State)
	}
}

// TestDuplicateCallIDIsRefused: one tool call runs once. A conversation that
// repeats a call_id after a reconnect must not queue the same effect twice.
func TestDuplicateCallIDIsRefused(t *testing.T) {
	b := NewBoard()
	id, _ := register(b, "turn-1", "prompt")
	piece := Piece{Kind: "tool_call", Tool: WSTool{CallID: "call_1", Name: "read_file", Args: json.RawMessage(`{"path":"go.mod"}`)}}
	if _, err := b.Push(id, piece); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Push(id, piece); err == nil {
		t.Fatal("a repeated call_id was queued again")
	}
}

// TestConcurrentReplayRegistersOnce: two retries racing each other still produce
// one task, so the operator never sees the same turn twice.
func TestConcurrentReplayRegistersOnce(t *testing.T) {
	b := NewBoard()
	var wg sync.WaitGroup
	ids := make([]string, 16)
	created := make([]bool, 16)
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ids[i], created[i] = register(b, "turn-1", "prompt")
		}(i)
	}
	wg.Wait()
	first := ids[0]
	creations := 0
	for i := range ids {
		if ids[i] != first {
			t.Fatalf("replay %d landed on a different task %q", i, ids[i])
		}
		if created[i] {
			creations++
		}
	}
	if creations != 1 {
		t.Fatalf("%d registrations created a task, want 1", creations)
	}
}

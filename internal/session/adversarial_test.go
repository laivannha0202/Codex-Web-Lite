package session_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/session"
)

// TestForeignCompletionBeforeStartIsNotAdopted is the regression for adopting an
// unknown turn id: a foreign turn's delta and completion arrive before this
// client's own turn/start response, and neither may become this turn's identity,
// text or terminal status.
func TestForeignCompletionBeforeStartIsNotAdopted(t *testing.T) {
	c := openFake(t, "foreign-pre", nil, nil)
	ctx := context.Background()
	if _, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake"}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	turn, err := c.StartTurn(ctx, "hi", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	col := drain(t, turn)
	if got := col.text(); got != "own" {
		t.Fatalf("streamed text = %q (a foreign turn's delta was adopted)", got)
	}
	if st := col.terminal().Status; st != "completed" {
		t.Fatalf("terminal status = %q (a foreign completion ended this turn)", st)
	}
	if id := turn.TurnID(); id != "turn_fake" {
		t.Fatalf("turn id = %q, want the id from this turn/start response", id)
	}
}

// TestPreResponseBurstIsStagedInOrder covers thousands of events arriving before
// the start response: they are staged per exact identity and replayed in order,
// with the authoritative status last and nothing silently lost.
func TestPreResponseBurstIsStagedInOrder(t *testing.T) {
	c := openFake(t, "pre-burst", nil, nil)
	ctx := context.Background()
	if _, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake"}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	turn, err := c.StartTurn(ctx, "hi", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	col := drain(t, turn)
	if got := len(col.text()); got != 5000 {
		t.Fatalf("staged deltas replayed = %d, want 5000", got)
	}
	if st := col.terminal().Status; st != "completed" {
		t.Fatalf("terminal status = %q", st)
	}
}

// TestStaleApprovalIsRefused is the regression for a stale approval prompt: a
// request for a turn this client does not own must never reach the operator.
func TestStaleApprovalIsRefused(t *testing.T) {
	ap := &fakeApprover{}
	c := openFake(t, "approval-foreign", ap, nil)
	ctx := context.Background()
	if _, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake"}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	turn, err := c.StartTurn(ctx, "hi", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	col := drain(t, turn)
	if col.terminal().Status != "completed" {
		t.Fatalf("terminal status = %q", col.terminal().Status)
	}
	if n := ap.calls(); n != 0 {
		t.Fatalf("operator was asked %d time(s) about a turn this client does not own", n)
	}
	if got := col.text(); got != "done" {
		t.Fatalf("text = %q", got)
	}
}

// TestForceEndPoisonsConnection covers the lifecycle gap where a forced end left
// native work running: the process tree is retired, the connection refuses
// further turns, and Close still returns.
func TestForceEndPoisonsConnection(t *testing.T) {
	old := session.PushTimeout
	session.PushTimeout = time.Second
	t.Cleanup(func() { session.PushTimeout = old })

	c := openFake(t, "interrupt-ignored", nil, nil)
	ctx := context.Background()
	if _, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake"}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	turn, err := c.StartTurn(ctx, "hi", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	if !c.ForceEnd(turn, "interrupted", "test: server never confirmed") {
		t.Fatal("ForceEnd reported no turn was ended")
	}
	if !c.Poisoned() {
		t.Fatal("a forced end left the connection usable while native work may continue")
	}
	if _, err := c.StartTurn(ctx, "again", session.Options{}); !errors.Is(err, session.ErrPoisoned) {
		t.Fatalf("second turn on a poisoned connection = %v, want ErrPoisoned", err)
	}
	done := make(chan struct{})
	go func() { _ = c.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("Close hung after a forced end")
	}
	if st := turn.Status(); st != "interrupted" {
		t.Fatalf("terminal status = %q", st)
	}
}

// TestStalledConsumerFailsExplicitly is the regression for a consumer that stops
// reading: the turn ends with an explicit failed status and a notice, instead of
// blocking the protocol reader forever or losing text without a word.
func TestStalledConsumerFailsExplicitly(t *testing.T) {
	old := session.PushTimeout
	session.PushTimeout = 250 * time.Millisecond
	t.Cleanup(func() { session.PushTimeout = old })

	c := openFake(t, "burst", nil, nil)
	ctx := context.Background()
	if _, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake"}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	turn, err := c.StartTurn(ctx, "hi", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	// Deliberately read nothing while the server pushes a burst.
	time.Sleep(1500 * time.Millisecond)

	var (
		status   string
		warned   bool
		text     int
		deadline = time.After(20 * time.Second)
	)
	for {
		select {
		case ev, ok := <-turn.Events:
			if !ok {
				status = turn.Status()
			} else {
				switch ev.Kind {
				case session.EventTurnDone:
					status = ev.Status
				case session.EventWarning:
					warned = true
				case session.EventText:
					text += len(ev.Text)
				}
				continue
			}
		case <-deadline:
			t.Fatal("stalled turn never terminated")
		}
		break
	}
	if status != "failed" {
		t.Fatalf("terminal status = %q, want an explicit failure for a stalled consumer", status)
	}
	if !warned {
		t.Fatal("no notice told the operator that the stream stalled")
	}
	if text >= 4000 {
		t.Fatalf("text = %d bytes: nothing was actually dropped, so the stall path was not exercised", text)
	}
	if errText := turn.Err(); !strings.Contains(errText, "stalled") {
		t.Fatalf("turn error = %q, want the stall reason", errText)
	}
}

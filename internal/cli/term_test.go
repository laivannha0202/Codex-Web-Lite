package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

// TestTermKeepsLineForNextCaller is the regression for an abandoned prompt
// stealing (or losing) input: a line typed into a cancelled prompt must not be
// dropped, and the next prompt must still receive the following line.
func TestTermKeepsLineForNextCaller(t *testing.T) {
	env := Env{Stdin: strings.NewReader("first\nsecond\n"), Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	term := newTerm(env)

	// A prompt that is cancelled after its line was already read.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if line, ok := term.ask(ctx, "> "); ok {
		t.Fatalf("cancelled prompt returned %q", line)
	}

	done := make(chan string, 2)
	go func() {
		for i := 0; i < 2; i++ {
			line, ok := term.ask(context.Background(), "> ")
			if !ok {
				done <- ""
				return
			}
			done <- line
		}
	}()
	want := []string{"first", "second"}
	for _, w := range want {
		select {
		case got := <-done:
			if got != w {
				t.Fatalf("line = %q, want %q (a typed line was lost or reordered)", got, w)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("prompt never returned")
		}
	}
}

// TestUpdateSessionIsScopedToLocalID covers a turn status applied to the wrong
// row when two sessions exist.
func TestUpdateSessionIsScopedToLocalID(t *testing.T) {
	t.Setenv("CWL_HOME", t.TempDir())
	paths, err := config.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if err := config.SaveState(paths, config.State{Sessions: []config.Session{
		{LocalID: "a", ThreadID: "thr_a", Status: "running"},
		{LocalID: "b", ThreadID: "thr_b", Status: "running"},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := updateSession(paths, "b", "turn_b", "completed"); err != nil {
		t.Fatal(err)
	}
	st, err := config.LoadState(paths)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range st.Sessions {
		switch s.LocalID {
		case "a":
			if s.Status != "running" || s.TurnID != "" {
				t.Fatalf("session a was rewritten: %+v", s)
			}
		case "b":
			if s.Status != "completed" || s.TurnID != "turn_b" {
				t.Fatalf("session b not updated: %+v", s)
			}
		}
	}
	if err := updateSession(paths, "missing", "", "completed"); err == nil {
		t.Fatal("updateSession accepted an unknown local id")
	}
	if err := updateSession(paths, "", "", "completed"); err == nil {
		t.Fatal("updateSession accepted an empty local id")
	}
}

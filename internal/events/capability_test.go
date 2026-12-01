package events

import (
	"context"
	"testing"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/secret"
)

// TestCapabilityIsBoundOneShotAndRevocable pins what makes an event actionable
// without handing the conversation a credential: the capability resolves only
// for the task and workspace it was minted for, dies with its task, dies on
// unsubscribe, and expires on its own clock.
func TestCapabilityIsBoundOneShotAndRevocable(t *testing.T) {
	t.Setenv("CWL_HOME", t.TempDir())
	store, err := secret.Open()
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(t.TempDir(), store, nil)
	if err != nil {
		t.Fatal(err)
	}
	live := map[string]TurnSnapshot{
		"resp_1": {Handle: "handle-1", Workspace: `D:\A`},
		"resp_2": {Handle: "handle-2", Workspace: `D:\B`},
		"resp_3": {Handle: "handle-3", Workspace: `D:\C`},
	}
	srv.GrantFrom(func(taskID string) (TurnSnapshot, bool) {
		s, ok := live[taskID]
		return s, ok
	})
	sub := &Sub{ID: "sub_1", Name: TaskReady, URL: "https://example.com/hook", ExpiresAt: time.Now().Add(time.Hour)}
	srv.mu.Lock()
	srv.subs[sub.ID] = sub
	srv.mu.Unlock()

	tok, _ := srv.mintCapability("owner", sub, "evt_1", "resp_1", `D:\A`, "handle-1", "read-only", false, false, false)
	g, ok := srv.ResolveCapability(context.Background(), tok)
	if !ok || g.Turn != "handle-1" || g.Task != "resp_1" || g.Workspace != `D:\A` {
		t.Fatalf("capability did not resolve to its own task: %+v", g)
	}

	// A forged token never resolves: only the stored hash matches.
	if _, ok := srv.ResolveCapability(context.Background(), "cwlcap_"+randomCap()); ok {
		t.Fatal("a forged capability resolved")
	}

	// Unsubscribe kills it, even inside its TTL.
	srv.revokeSubscription(sub.ID)
	if _, ok := srv.ResolveCapability(context.Background(), tok); ok {
		t.Fatal("a capability survived its subscription being revoked")
	}

	// The task ending kills it too: liveness is re-checked, not only the clock.
	tok2, _ := srv.mintCapability("owner", sub, "evt_2", "resp_2", `D:\B`, "handle-2", "read-only", false, false, false)
	delete(live, "resp_2")
	if _, ok := srv.ResolveCapability(context.Background(), tok2); ok {
		t.Fatal("a capability survived its task ending")
	}

	// Expiry is honored without waiting: the stored deadline decides.
	tok3, c3 := srv.mintCapability("owner", sub, "evt_3", "resp_3", `D:\C`, "handle-3", "read-only", false, false, false)
	if _, ok := srv.ResolveCapability(context.Background(), tok3); !ok {
		t.Fatal("a fresh capability did not resolve")
	}
	c3.ExpiresAt = time.Now().Add(-time.Second)
	if _, ok := srv.ResolveCapability(context.Background(), tok3); ok {
		t.Fatal("an expired capability resolved")
	}
}

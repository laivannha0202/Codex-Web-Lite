package events

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
	"github.com/laivannha0202/codex-web-lite/internal/secret"
)

func testStore(t *testing.T) *secret.Store {
	t.Helper()
	t.Setenv("CWL_HOME", t.TempDir())
	st, err := secret.Open()
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func testSecret() string {
	return "whsec_" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))
}

// callback stands up a verifying callback that echoes challenges.
func callback(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var probe struct {
			Type      string `json:"type"`
			Challenge string `json:"challenge"`
		}
		buf := make([]byte, 4096)
		n, _ := r.Body.Read(buf)
		if json.Unmarshal(buf[:n], &probe) == nil && probe.Type == "verification" {
			_ = json.NewEncoder(w).Encode(map[string]string{"challenge": probe.Challenge})
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
}

func subscribeAs(t *testing.T, srv *Server, ctx context.Context, url string) Result {
	t.Helper()
	params, _ := json.Marshal(SubscribeParams{Name: TaskReady, Delivery: Delivery{Mode: "webhook", URL: url, Secret: testSecret()}})
	out, err := srv.ServeMCP(ctx, "events/subscribe", params)
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	return out.(Result)
}

func principalCtx(p string) context.Context { return mcpserver.WithPrincipal(context.Background(), p) }

// TestUnauthenticatedDiscoverySubscriptionCancellationRejected pins FIX 3: the
// events surface sits inside the bearer, so a caller without it never reaches
// events/list, events/subscribe or events/unsubscribe.
func TestUnauthenticatedDiscoverySubscriptionCancellationRejected(t *testing.T) {
	srv, err := New(t.TempDir(), testStore(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	tools := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	h := bearerForTest("secret-token-with-enough-length-1234", Wrap(tools, srv))
	post := func(auth, method, params string) int {
		body := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":` + params + `}`
		r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		if auth != "" {
			r.Header.Set("Authorization", "Bearer "+auth)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	// Unauthenticated: discovery, subscription, cancellation all refused.
	if post("", "events/list", `{}`) != http.StatusUnauthorized {
		t.Fatal("unauthenticated discovery reached events/list")
	}
	if post("", "events/subscribe", `{}`) != http.StatusUnauthorized {
		t.Fatal("unauthenticated events/subscribe reached the server")
	}
	if post("", "events/unsubscribe", `{"id":"sub_x"}`) != http.StatusUnauthorized {
		t.Fatal("unauthenticated cancellation reached the server")
	}
	if post("wrong", "events/list", `{}`) != http.StatusUnauthorized {
		t.Fatal("wrong bearer reached events/list")
	}
	if n := len(srv.Subscriptions()); n != 0 {
		t.Fatalf("an unauthenticated caller created %d subscription(s)", n)
	}
}

// TestCrossOwnerCancellationRejected pins FIX 3: only the owning principal can
// cancel a subscription; another authenticated principal cannot.
func TestCrossOwnerCancellationRejected(t *testing.T) {
	dst := callback(t)
	defer dst.Close()
	srv, err := New(t.TempDir(), testStore(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	srv.client = dst.Client()
	srv.localCallback = true
	srv.dial = nil

	owner := principalCtx("mcp_owner")
	other := principalCtx("mcp_attacker")
	res := subscribeAs(t, srv, owner, dst.URL)

	// Another authenticated principal cannot cancel the owner's subscription,
	// by id or by identity.
	for _, params := range []string{
		`{"id":"` + res.ID + `"}`,
		`{"name":"task.ready","arguments":{},"delivery":{"mode":"webhook","url":"` + dst.URL + `"}}`,
	} {
		out, err := srv.ServeMCP(other, "events/unsubscribe", json.RawMessage(params))
		if err != nil {
			t.Fatalf("unsubscribe: %v", err)
		}
		if len(out.(map[string]any)) != 0 {
			t.Fatalf("cross-owner cancel returned non-empty result")
		}
	}
	if n := len(srv.Subscriptions()); n != 1 {
		t.Fatalf("cross-owner cancellation removed the subscription; %d remain", n)
	}
	// The owner can.
	if _, err := srv.ServeMCP(owner, "events/unsubscribe", json.RawMessage(`{"id":"`+res.ID+`"}`)); err != nil {
		t.Fatalf("owner unsubscribe: %v", err)
	}
	if n := len(srv.Subscriptions()); n != 0 {
		t.Fatalf("owner cancellation left %d", n)
	}
}

// TestCapabilityReplayExpiryCancellationCrossWorkspace pins FIX 2.
func TestCapabilityReplayExpiryCancellationCrossWorkspace(t *testing.T) {
	srv, err := New(t.TempDir(), testStore(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	// A live task named by a turn handle, in workspace W.
	srv.GrantFrom(func(taskID string) (TurnSnapshot, bool) {
		if taskID != "resp_1" {
			return TurnSnapshot{}, false
		}
		return TurnSnapshot{Handle: "secret-turn", Workspace: `D:\Code`, Policy: "read-only"}, true
	})
	sub := &Sub{ID: "sub_x", Owner: "mcp_o", URL: "https://chat.example/cb"}

	// Minted capability resolves.
	tok, _ := srv.mintCapability("mcp_o", sub, "evt", "resp_1", `D:\Code`, "secret-turn", "read-only", false, false, false)
	if _, ok := srv.ResolveCapability(context.Background(), tok); !ok {
		t.Fatal("a fresh capability was rejected")
	}
	// Revoked (replayed delivery / unsubscribe / task end) rejected.
	srv.RevokeCapability(tok)
	if _, ok := srv.ResolveCapability(context.Background(), tok); ok {
		t.Fatal("a revoked capability was accepted (replay)")
	}
	// Unknown token rejected; not a capability shape rejected.
	if _, ok := srv.ResolveCapability(context.Background(), "cwlcap_"+strings.Repeat("0", 64)); ok {
		t.Fatal("an unknown capability was accepted")
	}
	if _, ok := srv.ResolveCapability(context.Background(), "task-id-only"); ok {
		t.Fatal("a bare task id was accepted as authorization")
	}
	// Cross-task rejected: mint for resp_1, task ends (not live) -> rejected.
	live := true
	srv.GrantFrom(func(taskID string) (TurnSnapshot, bool) {
		if !live {
			return TurnSnapshot{}, false
		}
		return TurnSnapshot{Handle: "secret-turn", Workspace: `D:\Code`, Policy: "read-only"}, true
	})
	tok2, _ := srv.mintCapability("mcp_o", sub, "evt", "resp_1", `D:\Code`, "secret-turn", "read-only", false, false, false)
	live = false // cancelled
	if _, ok := srv.ResolveCapability(context.Background(), tok2); ok {
		t.Fatal("a cancelled task's capability was accepted")
	}
}

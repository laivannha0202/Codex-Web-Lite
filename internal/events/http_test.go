package events

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/laivannha0202/codex-web-lite/internal/secret"
)

// bearerForTest stands in for the endpoint's own gate: Wrap must run inside it,
// so every events/* call arrives already authenticated.
func bearerForTest(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.Header().Set("WWW-Authenticate", `Bearer realm="cwl"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// TestEventsRideBehindTheBearer pins the order the endpoint must use: the
// wrapper sits inside the bearer, so an unauthenticated caller cannot discover
// the events surface, cannot subscribe and cannot unsubscribe. The tool server
// itself is a stub here; what is under test is where the gate is.
func TestEventsRideBehindTheBearer(t *testing.T) {
	t.Setenv("CWL_HOME", t.TempDir())
	store, err := secret.Open()
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(t.TempDir(), store, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The tool surface stands in for the SDK: it echoes any unhandled method so
	// a leaked request would be visible instead of silently 404ing.
	tools := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"capabilities":{"tools":{}}}}`))
	})
	h := bearerForTest("s3cr3t-token-with-enough-length", Wrap(tools, srv))

	post := func(auth, method string) *httptest.ResponseRecorder {
		body := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":{}}`
		r := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		if auth != "" {
			r.Header.Set("Authorization", "Bearer "+auth)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	if w := post("", "events/list"); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated events/list answered %d", w.Code)
	}
	if w := post("", "initialize"); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated initialize answered %d", w.Code)
	}
	if w := post("", "events/subscribe"); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated events/subscribe answered %d", w.Code)
	}
	if n := len(srv.Subscriptions()); n != 0 {
		t.Fatalf("an unauthenticated caller created %d subscription(s)", n)
	}

	w := post("s3cr3t-token-with-enough-length", "events/list")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"`+TaskReady+`"`) {
		t.Fatalf("authenticated events/list = %d %s", w.Code, w.Body.String())
	}
	w = post("s3cr3t-token-with-enough-length", "initialize")
	if !strings.Contains(w.Body.String(), `"events":{}`) {
		t.Fatalf("authenticated discovery lost the capability: %s", w.Body.String())
	}

	// Diagnostics say what the host asked and when; they carry no argument.
	seen := map[string]bool{}
	for _, d := range srv.Diagnostics() {
		seen[d.Method] = true
	}
	for _, want := range []string{"events/list", "initialize"} {
		if !seen[want] {
			t.Errorf("diagnostics did not record %s: %+v", want, srv.Diagnostics())
		}
	}
}

// TestTaskReadyCarriesTheTasksOwnGrant pins Fix 2: the task id names a task, the
// grant authorizes it. Each recipient gets its own copy, and a task that ended
// is announced without any grant.
func TestTaskReadyCarriesTheTasksOwnGrant(t *testing.T) {
	key := "whsec_" + strings.Repeat("A", 32)
	dst := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var probe struct {
			Type string `json:"type"`
		}
		buf := make([]byte, 4096)
		n, _ := r.Body.Read(buf)
		if json.Unmarshal(buf[:n], &probe) == nil && probe.Type == "verification" {
			var c struct {
				Challenge string `json:"challenge"`
			}
			_ = json.Unmarshal(buf[:n], &c)
			_ = json.NewEncoder(w).Encode(map[string]string{"challenge": c.Challenge})
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer dst.Close()

	t.Setenv("CWL_HOME", t.TempDir())
	store, err := secret.Open()
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(t.TempDir(), store, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv.client = dst.Client()
	srv.localCallback = true
	srv.dial = nil
	live := map[string]string{"resp_1": "handle-of-task-one"}
	srv.GrantFrom(func(taskID string) (TurnSnapshot, bool) {
		h, ok := live[taskID]
		return TurnSnapshot{Handle: h, Workspace: `D:\Code`}, ok
	})

	params, _ := json.Marshal(SubscribeParams{Name: TaskReady,
		Delivery: Delivery{Mode: "webhook", URL: dst.URL, Secret: key}})
	if _, err := srv.ServeMCP(context.Background(), "events/subscribe", params); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	if n := srv.Publish("evt_1", TaskReady, map[string]any{"task_id": "resp_1", "workspace": `D:\Code`}); n != 1 {
		t.Fatalf("published to %d", n)
	}
	srv.mu.Lock()
	got := srv.queue[0].Event.Data
	srv.mu.Unlock()
	var data map[string]any
	if err := json.Unmarshal(got, &data); err != nil {
		t.Fatal(err)
	}
	// The recipient gets a capability, never the raw handle: it is bound to the
	// subscriber, the task and the workspace, and it expires.
	tok, _ := data["authorization"].(string)
	if tok == "" || strings.Contains(string(got), "handle-of-task-one") {
		t.Fatalf("task.ready carried no capability, or leaked the handle: %s", got)
	}
	g, ok := srv.ResolveCapability(context.Background(), tok)
	if !ok || g.Task != "resp_1" || g.Workspace != `D:\Code` {
		t.Fatalf("capability did not resolve to its task and workspace: %+v", g)
	}

	// The task ended: the next event names it but grants nothing.
	delete(live, "resp_1")
	if n := srv.Publish("evt_2", TaskReady, map[string]any{"task_id": "resp_1", "workspace": `D:\Code`}); n != 1 {
		t.Fatalf("published to %d", n)
	}
	srv.mu.Lock()
	got = srv.queue[1].Event.Data
	srv.mu.Unlock()
	if strings.Contains(string(got), `"authorization"`) {
		t.Fatalf("an ended task was announced with a grant: %s", got)
	}
}

// TestUnsubscribeIsIdempotentAndSpecShaped pins the documented request: the
// event is named by identity, and a repeat is a no-op rather than an error.
func TestUnsubscribeIsIdempotentAndSpecShaped(t *testing.T) {
	t.Setenv("CWL_HOME", t.TempDir())
	store, err := secret.Open()
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(t.TempDir(), store, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := subID("local", "https://example.com/hook", TaskReady, []byte(`{}`))
	srv.mu.Lock()
	srv.subs[id] = &Sub{ID: id, Owner: "local", Name: TaskReady, URL: "https://example.com/hook"}
	srv.mu.Unlock()

	body := `{"name":"task.ready","arguments":{},"delivery":{"mode":"webhook","url":"https://example.com/hook"}}`
	for i := range 2 {
		out, err := srv.ServeMCP(context.Background(), "events/unsubscribe", json.RawMessage(body))
		if err != nil {
			t.Fatalf("unsubscribe #%d: %v", i+1, err)
		}
		if m, ok := out.(map[string]any); !ok || len(m) != 0 {
			t.Fatalf("unsubscribe result = %#v", out)
		}
	}
	if n := len(srv.Subscriptions()); n != 0 {
		t.Fatalf("%d subscription(s) survived unsubscribe", n)
	}
}

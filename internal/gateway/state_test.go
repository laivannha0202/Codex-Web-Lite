package gateway

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestPersistentKeysAndInterruptedTurn(t *testing.T) {
	const addr = "127.0.0.1:8787"
	base := "http://" + addr
	dir := filepath.Join(t.TempDir(), "gateway")
	start := func() *Server {
		t.Helper()
		s, err := New(addr, fixturePassword, time.Second)
		if err == nil {
			err = s.OpenState(dir)
		}
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	signin := func(s *Server) *http.Cookie {
		t.Helper()
		w := form(t, s, "/admin/login", nil, url.Values{"password": {fixturePassword}}, base)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("login: %d", w.Code)
		}
		return w.Result().Cookies()[0]
	}
	selectKey := regexp.MustCompile(`gw_[a-f0-9]{64}`).FindString
	valid := func(s *Server, key string) bool {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, request(context.Background(), "GET", base+"/v1/models", key, ""))
		return w.Code == 200
	}
	first := start()
	cookie := signin(first)
	key := selectKey(form(t, first, "/admin/keys", cookie, url.Values{"action": {"create"}}, base).Body.String())
	id := first.keys[sha256.Sum256([]byte(key))].ID
	if id == "" || !valid(first, key) {
		t.Fatal("creation did not produce a usable key")
	}
	alias := form(t, first, "/admin/models", cookie, url.Values{"action": {"save"}, "id": {"fixture-alias"}, "target": {Route}}, base)
	mcpConfig := form(t, first, "/admin/mcp", cookie, url.Values{"action": {"save"}, "endpoint": {"http://127.0.0.1:8765/mcp"}}, base)
	if alias.Code != 303 || mcpConfig.Code != 303 {
		t.Fatalf("settings did not save: alias %d, MCP %d", alias.Code, mcpConfig.Code)
	}
	turn, err := first.openTurn(context.Background(), InferenceRequest{Model: Route, Messages: []Message{{Role: "user", Content: []block{{Type: "text", Text: "private fixture prompt"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	defer turn.(*trackedTurn).Turn.Close()

	// Load a fresh server while the original record is still Running to
	// exercise the same metadata recovery as an unclean process exit.
	restarted := start()
	if !valid(restarted, key) || len(restarted.history) != 1 || restarted.history[0].Status != "Interrupted" || len(restarted.manual.tasks) != 0 {
		t.Fatal("restart failed to preserve the key and recover the interrupted turn")
	}
	if restarted.resolveModel("fixture-alias") != Route || len(restarted.catalog()) != 2 || restarted.mcp == nil {
		t.Fatal("restart did not restore the alias and MCP endpoint")
	}
	// The old in-memory turn belongs to the simulated crashed server.
	cookie = signin(restarted)
	renamed := form(t, restarted, "/admin/keys", cookie, url.Values{"action": {"rename"}, "id": {id}, "name": {"Build fixture"}}, base)
	if renamed.Code != 303 {
		t.Fatalf("rename returned %d", renamed.Code)
	}
	replacement := selectKey(form(t, restarted, "/admin/keys", cookie, url.Values{"action": {"rotate"}, "id": {id}}, base).Body.String())
	rotated := start()
	if replacement == "" || valid(rotated, key) || !valid(rotated, replacement) || rotated.keys[sha256.Sum256([]byte(replacement))].Name != "Build fixture" {
		t.Fatal("rotation did not preserve metadata and invalidate the original key")
	}
	w := httptest.NewRecorder()
	rotated.Handler().ServeHTTP(w, request(t.Context(), "POST", base+"/v1/messages/count_tokens", replacement,
		`{"model":"fixture-alias","messages":[{"role":"user","content":"test alias routing"}]}`))
	if w.Code != 200 {
		t.Fatalf("persisted alias did not route: %d", w.Code)
	}
	out := form(t, rotated, "/admin/keys", signin(rotated), url.Values{"action": {"revoke"}, "id": {id}}, base)
	if out.Code != 303 || valid(start(), replacement) {
		t.Fatal("revocation did not survive restart")
	}
	state, err := os.ReadFile(filepath.Join(dir, "gateway-state.json"))
	if err != nil || strings.Contains(string(state), key) || strings.Contains(string(state), replacement) || strings.Contains(string(state), "private fixture prompt") {
		t.Fatal("metadata storage leaked a credential or prompt")
	}
}

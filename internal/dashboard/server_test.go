package dashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/laivannha0202/codex-web-lite/internal/app"
	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/secret"
)

// newTestServer builds a dashboard over an isolated state directory.
func newTestServer(t *testing.T) (*Server, *app.Manager, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvDir, home)
	ws := filepath.Join(home, "ws")
	if err := os.MkdirAll(ws, 0o700); err != nil {
		t.Fatal(err)
	}
	m, err := app.New(app.Options{Version: "test", TunnelBin: os.Args[0]})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	st := config.DefaultSettings()
	st.UpsertWorkspace(config.Workspace{Name: "ws", Path: ws})
	if err := config.SaveSettings(m.Paths(), st); err != nil {
		t.Fatal(err)
	}
	s, err := New(m, Options{Addr: "127.0.0.1:8788", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return s, m, ws
}

// login performs the one-time bootstrap and returns the session cookie.
func login(t *testing.T, s *Server) *http.Cookie {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/?t="+s.boot, nil)
	req.Host = s.addr
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("bootstrap = %d, want 303", rec.Code)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == cookieName {
			return c
		}
	}
	t.Fatal("bootstrap set no session cookie")
	return nil
}

// do sends one request through the real handler.
func do(s *Server, method, path, body string, c *http.Cookie, hdr map[string]string) *httptest.ResponseRecorder {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	}
	r.Host = s.addr
	if c != nil {
		r.AddCookie(c)
	}
	for k, v := range hdr {
		if k == "Host" {
			r.Host = v
			continue
		}
		r.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, r)
	return rec
}

// mutate sends a POST carrying the two headers a real browser would send.
func mutate(s *Server, c *http.Cookie, path, body string) *httptest.ResponseRecorder {
	return do(s, http.MethodPost, path, body, c, map[string]string{
		"Origin": "http://" + s.addr, "X-CWL-CSRF": s.csrf,
	})
}

// TestRequiresSession proves nothing is served to an anonymous caller and that
// the bootstrap token works exactly once.
func TestRequiresSession(t *testing.T) {
	s, _, _ := newTestServer(t)

	if rec := do(s, http.MethodGet, "/", "", nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous page = %d, want 401", rec.Code)
	}
	if rec := do(s, http.MethodGet, "/api/status", "", nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous api = %d, want 401", rec.Code)
	}
	if rec := do(s, http.MethodGet, "/app.js", "", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("anonymous asset = %d, want 404", rec.Code)
	}

	c := login(t, s)
	if rec := do(s, http.MethodGet, "/", "", c, nil); rec.Code != http.StatusOK {
		t.Fatalf("authenticated page = %d", rec.Code)
	}
	for _, path := range []string{"/app.js", "/style.css"} {
		if rec := do(s, http.MethodGet, path, "", c, nil); rec.Code != http.StatusOK {
			t.Fatalf("%s = %d", path, rec.Code)
		}
	}
	if rec := do(s, http.MethodGet, "/?t="+s.boot, "", nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("reused bootstrap = %d, want 401", rec.Code)
	}
	if rec := do(s, http.MethodGet, "/?t=deadbeef", "", nil, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong bootstrap = %d, want 401", rec.Code)
	}
}

// TestHostAndOriginChecks covers the DNS-rebinding and CSRF guards.
func TestHostAndOriginChecks(t *testing.T) {
	s, _, _ := newTestServer(t)
	c := login(t, s)

	if rec := do(s, http.MethodGet, "/api/status", "", c, map[string]string{"Host": "evil.example:8788"}); rec.Code != http.StatusMisdirectedRequest {
		t.Fatalf("rebound Host = %d, want 421", rec.Code)
	}
	if rec := do(s, http.MethodPost, "/api/stop", "{}", c, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("no Origin = %d, want 403", rec.Code)
	}
	rec := do(s, http.MethodPost, "/api/stop", "{}", c, map[string]string{
		"Origin": "http://evil.example", "X-CWL-CSRF": s.csrf,
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("foreign Origin = %d, want 403", rec.Code)
	}
	if rec := do(s, http.MethodPost, "/api/stop", "{}", c, map[string]string{"Origin": "http://" + s.addr}); rec.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF = %d, want 403", rec.Code)
	}
	if rec := mutate(s, c, "/api/stop", "{}"); rec.Code != http.StatusOK {
		t.Fatalf("valid stop = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := mutate(s, c, "/api/stop", "{}"); rec.Code != http.StatusOK {
		t.Fatalf("stop with nothing running = %d", rec.Code)
	}
}

// TestKeyNeverReturned proves the page can report that a key exists but never
// shows it again once saved.
func TestKeyNeverReturned(t *testing.T) {
	s, _, ws := newTestServer(t)
	c := login(t, s)

	wsBody, _ := json.Marshal(map[string]string{"name": "ws", "path": ws})
	if rec := mutate(s, c, "/api/workspaces", string(wsBody)); rec.Code != http.StatusOK {
		t.Fatalf("workspace = %d: %s", rec.Code, rec.Body.String())
	}
	connBody, _ := json.Marshal(map[string]any{
		"name": "home", "tunnel_id": "tunnel_0123456789abcdef0123456789abcdef", "workspace": "ws",
		"addr": "127.0.0.1:18765", "health_addr": "127.0.0.1:18790",
	})
	if rec := mutate(s, c, "/api/connections", string(connBody)); rec.Code != http.StatusOK {
		t.Fatalf("connection = %d: %s", rec.Code, rec.Body.String())
	}

	const key = "sk-livekeythatmustnotcomeback-0123456789"
	if rec := mutate(s, c, "/api/connections/key", `{"name":"home","key":"`+key+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("save key = %d: %s", rec.Code, rec.Body.String())
	}
	for _, path := range []string{"/api/settings", "/api/diagnostics", "/api/status", "/"} {
		if rec := do(s, http.MethodGet, path, "", c, nil); strings.Contains(rec.Body.String(), key) {
			t.Fatalf("%s echoed the stored key", path)
		}
	}
	store, err := secret.Open()
	if err != nil {
		t.Fatal(err)
	}
	if !store.Has("home") {
		t.Fatal("key was not stored, so the leak check proved nothing")
	}
	if rec := mutate(s, c, "/api/connections/key", `{"name":"home","key":""}`); rec.Code != http.StatusOK {
		t.Fatalf("delete key = %d", rec.Code)
	}
	if store.Has("home") {
		t.Fatal("key still present after delete")
	}
}

// TestConnectionNeedsWorkspace refuses a connection that points nowhere.
func TestConnectionNeedsWorkspace(t *testing.T) {
	s, _, _ := newTestServer(t)
	c := login(t, s)
	rec := mutate(s, c, "/api/connections", `{"name":"home","tunnel_id":"tunnel_0123456789abcdef0123456789abcdef","workspace":"missing"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("connection without workspace = %d, want 400", rec.Code)
	}
}

// TestApprovalRoundTrip proves the page answers through the live engine and
// that a stale answer is refused.
func TestApprovalRoundTrip(t *testing.T) {
	s, m, ws := newTestServer(t)
	c := login(t, s)

	wsBody, _ := json.Marshal(map[string]string{"name": "ws", "path": ws})
	mutate(s, c, "/api/workspaces", string(wsBody))
	connBody, _ := json.Marshal(map[string]any{
		"name": "home", "tunnel_id": "tunnel_0123456789abcdef0123456789abcdef", "workspace": "ws",
		"addr": "127.0.0.1:18765", "health_addr": "127.0.0.1:18790", "allow_write": true,
	})
	if rec := mutate(s, c, "/api/connections", string(connBody)); rec.Code != http.StatusOK {
		t.Fatalf("connection = %d: %s", rec.Code, rec.Body.String())
	}
	store, err := secret.Open()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Set("home", "test-key"); err != nil {
		t.Fatal(err)
	}
	if err := m.Start(context.Background(), "home"); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer m.Stop()

	if rec := do(s, http.MethodGet, "/api/approvals", "", c, nil); rec.Code != http.StatusOK {
		t.Fatalf("approvals = %d", rec.Code)
	}
	if rec := mutate(s, c, "/api/approvals/decide", `{"id":"aaaaaaaaaaaa","approve":true}`); rec.Code != http.StatusConflict {
		t.Fatalf("unknown approval = %d, want 409", rec.Code)
	}
}

// TestNewRefusesPublicAddr proves the dashboard cannot be bound off-host.
func TestNewRefusesPublicAddr(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvDir, home)
	m, err := app.New(app.Options{Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, addr := range []string{"0.0.0.0:8788", "192.168.1.10:8788", "127.0.0.1:0", "nonsense"} {
		if _, err := New(m, Options{Addr: addr}); err == nil {
			t.Fatalf("%q was accepted", addr)
		}
	}
	if _, err := New(m, Options{Addr: "127.0.0.1:8788"}); err != nil {
		t.Fatalf("loopback refused: %v", err)
	}
}

// TestProviderEndpointsNeverLeakTheBearer: the page needs the endpoint, the
// catalog and the profile text, but the bearer itself belongs only to the
// keystore and Codex's environment.
func TestProviderEndpointsNeverLeakTheBearer(t *testing.T) {
	s, m, _ := newTestServer(t)
	c := login(t, s)

	rec := do(s, http.MethodGet, "/api/provider", "", c, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/provider = %d: %s", rec.Code, rec.Body)
	}
	var st struct {
		Provider struct {
			BaseURL  string `json:"base_url"`
			TokenSet bool   `json:"token_set"`
			Catalog  struct {
				Err string `json:"err"`
			} `json:"catalog"`
		} `json:"provider"`
		Profile string `json:"profile"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Provider.BaseURL != "http://127.0.0.1:8766/v1" {
		t.Errorf("base_url = %q", st.Provider.BaseURL)
	}
	if !strings.Contains(st.Profile, `env_key = "CWL_LOCAL_TOKEN"`) || !strings.Contains(st.Profile, `requires_openai_auth = false`) {
		t.Errorf("profile = %s", st.Profile)
	}
	tok, err := m.ProviderToken()
	if err != nil {
		t.Fatal(err)
	}
	if tok == "" || strings.Contains(rec.Body.String(), tok) {
		t.Fatalf("the bearer leaked into the provider page response")
	}

	// A non-loopback address is refused outright.
	rec = mutate(s, c, "/api/provider/save", `{"addr":"0.0.0.0:8766"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("public addr accepted: %d %s", rec.Code, rec.Body)
	}
	rec = mutate(s, c, "/api/provider/save", `{"addr":"127.0.0.1:8766","backend":"ollama","default":"m","timeout_s":60}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("save = %d %s", rec.Code, rec.Body)
	}
	if got := m.SettingsQuiet().Provider; got.Backend != "ollama" || got.Default != "m" || got.TimeoutS != 60 {
		t.Errorf("saved provider = %+v", got)
	}
}

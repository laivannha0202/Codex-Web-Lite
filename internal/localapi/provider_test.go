package localapi

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/secret"
)

// The fake below is a deterministic stand-in for the documented OpenAI plan
// endpoints. It is a fixture: the provider under test is the real code. Any
// reply it produces is labelled, never presented as real inference.
type fakeOpenAI struct {
	*httptest.Server
	key       *rsa.PrivateKey
	model     string
	scope     string
	nonce     string
	issued    string
	lastAuth  string
	lastModel string
	lastBody  map[string]any
	refreshOK bool
}

func newFakeOpenAI(t *testing.T) *fakeOpenAI {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	// Each fixture replaces the published key set, as a real rotation would.
	jwksCache.mu.Lock()
	jwksCache.keys, jwksCache.at = nil, time.Time{}
	jwksCache.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeOpenAI{key: key, model: "gpt-6.2-sol"}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/jwks.json", func(w http.ResponseWriter, r *http.Request) {
		pub := key.PublicKey
		json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kid": "k1", "kty": "RSA",
			"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("/api/accounts/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		scope := f.scopes()
		if v := r.Form.Get("client_id"); v != "" {
			f.issued = v
		}
		json.NewEncoder(w).Encode(map[string]any{
			"access_token": "at-" + r.Form.Get("grant_type"), "refresh_token": "rt-1",
			"id_token":   f.idToken(t, "k1", "operator@example.test", scope),
			"token_type": "Bearer", "expires_in": 3600, "scope": scope,
		})
	})
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, r *http.Request) {
		f.lastAuth = r.Header.Get("Authorization")
		json.NewEncoder(w).Encode(map[string]any{"models": []map[string]any{
			{"slug": f.model, "display_name": "GPT-6.2 Sol", "visibility": "list"},
			{"slug": "hidden-model", "display_name": "Hidden", "visibility": "hide"},
			{"slug": "gpt-fast", "display_name": "Fast", "visibility": "list"},
		}})
	})
	mux.HandleFunc("/v1/responses", func(w http.ResponseWriter, r *http.Request) {
		f.lastAuth = r.Header.Get("Authorization")
		json.NewDecoder(r.Body).Decode(&f.lastBody)
		f.lastModel, _ = f.lastBody["model"].(string)
		stream, _ := f.lastBody["stream"].(bool)
		if !stream {
			json.NewEncoder(w).Encode(map[string]any{
				"id": "resp_1", "object": "response", "status": "completed",
				"output": []map[string]any{{"type": "message", "content": []map[string]any{{"type": "output_text", "text": "buffered answer"}}}},
			})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		send := func(name, data string) {
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, data)
			fl.Flush()
		}
		send("response.created", `{"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}`)
		send("response.output_text.delta", `{"type":"response.output_text.delta","delta":"hello "}`)
		send("response.output_text.delta", `{"type":"response.output_text.delta","delta":"world"}`)
		send("response.completed", `{"type":"response.completed","response":{"id":"resp_1","status":"completed","usage":{"input_tokens":11,"output_tokens":7,"total_tokens":18}}}`)
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func (f *fakeOpenAI) audience() string {
	if f.issued != "" {
		return f.issued
	}
	return clientIDNew
}

func (f *fakeOpenAI) scopes() string {
	if f.scope != "" {
		return f.scope
	}
	return "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"
}

func (f *fakeOpenAI) idToken(t *testing.T, kid, email, scope string) string {
	t.Helper()
	head, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": kid})
	claims, _ := json.Marshal(map[string]any{
		"iss": AuthBase, "aud": f.audience(), "email": email, "nonce": f.nonce,
		"sub": "user-1", "exp": time.Now().Add(time.Hour).Unix(),
		"https://api.openai.com/auth": map[string]any{"chatgpt_plan_type": "plus"},
	})
	signing := base64.RawURLEncoding.EncodeToString(head) + "." + base64.RawURLEncoding.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.key, 5, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return signing + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// withFakeOpenAI points both documented hosts at the fixture for one test.
func withFakeOpenAI(t *testing.T, f *fakeOpenAI) func() {
	t.Helper()
	oldAuth, oldAPI := AuthBase, APIBase
	AuthBase, APIBase = f.URL, f.URL+"/v1"
	return func() { AuthBase, APIBase = oldAuth, oldAPI }
}

// store opens the real keystore inside a temporary CWL_HOME.
func store(t *testing.T) *secret.Store {
	t.Helper()
	t.Setenv("CWL_HOME", t.TempDir())
	s, err := secret.Open()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// signedIn writes a credential the way a completed sign-in would, minus the
// interactive browser step (which the login test drives separately).
func signedIn(t *testing.T, st *secret.Store, f *fakeOpenAI) {
	t.Helper()
	raw := fmt.Sprintf(`{"email":"operator@example.test","client_id":%q,"access_token":"at-1","refresh_token":"rt-1","expiry":%q,"scopes":["chatgpt.tokens.use.direct"],"authorized":true}`,
		clientIDNew, time.Now().Add(time.Hour).Format(time.RFC3339Nano))
	if err := st.Set(credName, raw); err != nil {
		t.Fatal(err)
	}
}

func provider(st *secret.Store) *Provider {
	return &Provider{
		Token: "test-token-0123456789abcdef", Secrets: st,
		Settings: func() config.Provider { return config.Provider{} },
	}
}

// TestLoginCompletesTheDocumentedFlow drives the whole sign-in against the
// fixture: loopback callback, state check, PKCE exchange, JWKS verification.
func TestLoginCompletesTheDocumentedFlow(t *testing.T) {
	f := newFakeOpenAI(t)
	defer withFakeOpenAI(t, f)()
	st := store(t)
	var authURL string
	a, err := Login(context.Background(), st, func(u string) error {
		authURL = u
		q, _ := url.Parse(u)
		f.nonce = q.Query().Get("nonce")
		redirect := q.Query().Get("redirect_uri")
		cb := redirect + "?code=abc&state=" + url.QueryEscape(q.Query().Get("state")) + "&client_id=oaiapp_test"
		go func() {
			if resp, err := http.Get(cb); err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	})
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if authURL == "" || !strings.Contains(authURL, "code_challenge_method=S256") || !strings.Contains(authURL, "ext_agent_host_id=") || !strings.Contains(authURL, "client_id=dynamic_agent_client") {
		t.Errorf("authorization URL lacks the documented parameters: %s", authURL)
	}
	if !strings.Contains(authURL, "redirect_uri=http%3A%2F%2F127.0.0.1%3A") {
		t.Errorf("callback is not loopback: %s", authURL)
	}
	if a.Email != "operator@example.test" || a.Plan != "plus" {
		t.Errorf("account = %+v", a)
	}
	got, err := loadCreds(st)
	if err != nil || got.Access == "" || got.ClientID != "oaiapp_test" || !got.Authorized {
		t.Fatalf("stored credential = %+v (%v)", got, err)
	}
	if strings.Contains(fmt.Sprint(a), "at-authorization_code") {
		t.Errorf("a token leaked into the account view")
	}
}

// TestLoginRejectsAForeignState: a callback that does not match the attempt is
// refused and nothing is stored.
func TestLoginRejectsAForeignState(t *testing.T) {
	f := newFakeOpenAI(t)
	defer withFakeOpenAI(t, f)()
	st := store(t)
	_, err := Login(context.Background(), st, func(u string) error {
		q, _ := url.Parse(u)
		f.nonce = q.Query().Get("nonce")
		cb := q.Query().Get("redirect_uri") + "?code=abc&state=wrong&client_id=oaiapp_test"
		go func() {
			if resp, e := http.Get(cb); e == nil {
				resp.Body.Close()
			}
		}()
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "state") {
		t.Fatalf("foreign state accepted: %v", err)
	}
	if _, e := loadCreds(st); e == nil {
		t.Fatal("a credential was stored despite the refused sign-in")
	}
}

// TestLoginRequiresTheActivationScope: identity-only grants are refused.
func TestLoginRequiresTheActivationScope(t *testing.T) {
	f := newFakeOpenAI(t)
	f.scope = "openid profile email"
	defer withFakeOpenAI(t, f)()
	_, err := Login(context.Background(), store(t), func(u string) error {
		q, _ := url.Parse(u)
		f.nonce = q.Query().Get("nonce")
		go func() {
			if resp, e := http.Get(q.Query().Get("redirect_uri") + "?code=abc&state=" + url.QueryEscape(q.Query().Get("state")) + "&client_id=oaiapp_test"); e == nil {
				resp.Body.Close()
			}
		}()
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), ActivationScope) {
		t.Fatalf("login without %s succeeded: %v", ActivationScope, err)
	}
}

// TestModelsListIsTheAccountsOwn keeps only displayable entries, in order.
func TestModelsListIsTheAccountsOwn(t *testing.T) {
	f := newFakeOpenAI(t)
	defer withFakeOpenAI(t, f)()
	entries, err := Models(context.Background(), "at-1")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Slug)
	}
	if strings.Join(got, ",") != "gpt-6.2-sol,gpt-fast" {
		t.Fatalf("models = %v", got)
	}
	if f.lastAuth != "Bearer at-1" {
		t.Errorf("authorization header = %q", f.lastAuth)
	}
}

// TestResponsesAreForwardedVerbatim is the protocol contract: the account's own
// event stream reaches Codex with its ids, order and usage intact, and the
// requested model is the one sent upstream.
func TestResponsesAreForwardedVerbatim(t *testing.T) {
	f := newFakeOpenAI(t)
	defer withFakeOpenAI(t, f)()
	st := store(t)
	signedIn(t, st, f)
	p := provider(st)

	body := `{"model":"cwl-auto","stream":true,"store":false,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}],"extra":"kept"}`
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+p.Token)
	rec := httptest.NewRecorder()
	p.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if f.lastModel != f.model {
		t.Errorf("upstream model = %q, want %q", f.lastModel, f.model)
	}
	if _, ok := f.lastBody["extra"]; !ok {
		t.Errorf("unknown fields must be forwarded, not dropped: %v", f.lastBody)
	}
	if f.lastAuth != "Bearer at-1" {
		t.Errorf("upstream authorization = %q", f.lastAuth)
	}
	names, text, usage := parseEvents(t, rec.Body.String())
	if names[0] != "response.created" || names[len(names)-1] != "response.completed" {
		t.Fatalf("event order: %v", names)
	}
	if text != "hello world" {
		t.Errorf("text = %q", text)
	}
	if usage["total_tokens"] != float64(18) {
		t.Errorf("usage = %v (must be the account's own numbers)", usage)
	}
}

// TestBufferedPathPassesTheAnswerThrough covers stream:false.
func TestBufferedPathPassesTheAnswerThrough(t *testing.T) {
	f := newFakeOpenAI(t)
	defer withFakeOpenAI(t, f)()
	st := store(t)
	signedIn(t, st, f)
	p := provider(st)
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"gpt-fast","stream":false,"store":false,"input":"hi"}`))
	req.Header.Set("Authorization", "Bearer "+p.Token)
	rec := httptest.NewRecorder()
	p.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "buffered answer") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if f.lastModel != "gpt-fast" {
		t.Errorf("explicit model overridden: %q", f.lastModel)
	}
}

// TestNoAccountIsAnHonestRefusal: nothing is answered by nothing.
func TestNoAccountIsAnHonestRefusal(t *testing.T) {
	f := newFakeOpenAI(t)
	defer withFakeOpenAI(t, f)()
	p := provider(store(t))

	rec := httptest.NewRecorder()
	p.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/v1/models", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no bearer got %d, want 401", rec.Code)
	}
	req := httptest.NewRequest("GET", "/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+p.Token)
	rec = httptest.NewRecorder()
	p.Handler().ServeHTTP(rec, req)
	var body struct {
		Data  []any  `json:"data"`
		Error string `json:"error"`
	}
	json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != http.StatusOK || len(body.Data) != 0 || !strings.Contains(body.Error, "signed in") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}

	req = httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"cwl-auto","stream":true,"input":"hi"}`))
	req.Header.Set("Authorization", "Bearer "+p.Token)
	rec = httptest.NewRecorder()
	p.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "signed in") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if f.lastModel != "" {
		t.Errorf("a request reached the account with no signed-in user")
	}
}

// TestUnknownModelIsRefusedNotSubstituted: a name the account does not list is
// an error, never a quiet redirect to another model.
func TestUnknownModelIsRefusedNotSubstituted(t *testing.T) {
	f := newFakeOpenAI(t)
	defer withFakeOpenAI(t, f)()
	st := store(t)
	signedIn(t, st, f)
	p := provider(st)
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"gpt-not-there","stream":true,"input":"hi"}`))
	req.Header.Set("Authorization", "Bearer "+p.Token)
	rec := httptest.NewRecorder()
	p.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "not available") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if f.lastModel != "" {
		t.Errorf("an unknown model was forwarded as %q", f.lastModel)
	}
}

// TestStoreTrueRefused keeps the provider honest: plan usage requires
// store=false, so the request is refused rather than silently rewritten.
func TestStoreTrueRefused(t *testing.T) {
	p := provider(store(t))
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"cwl-auto","store":true}`))
	req.Header.Set("Authorization", "Bearer "+p.Token)
	rec := httptest.NewRecorder()
	p.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "store=true") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

// TestUpstreamRefusalKeepsItsStatus: a 429 stays a 429 so Codex reports it as a
// quota refusal rather than a local fault.
func TestUpstreamRefusalKeepsItsStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"message":"rate limited"}}`, http.StatusTooManyRequests)
	}))
	defer srv.Close()
	defer withFakeOpenAI(t, &fakeOpenAI{Server: srv, model: "m"})()

	var st *secret.Store = store(t)
	raw := fmt.Sprintf(`{"client_id":%q,"access_token":"at-1","expiry":%q,"authorized":true}`, clientIDNew, time.Now().Add(time.Hour).Format(time.RFC3339Nano))
	if err := st.Set(credName, raw); err != nil {
		t.Fatal(err)
	}
	// One catalogue answer is needed to resolve the model.
	p := &Provider{Token: "tok", Secrets: st, Settings: func() config.Provider { return config.Provider{} }}
	p.cached = Catalog{Backend: BackendName, Entries: []Entry{{Slug: "m", Model: "m", Backend: BackendName}}}
	p.cacheAt = time.Now()
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"m","stream":true,"store":false,"input":"hi"}`))
	req.Header.Set("Authorization", "Bearer tok")
	rec := httptest.NewRecorder()
	p.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status %d, want 429: %s", rec.Code, rec.Body)
	}
}

// TestCatalogJSONHasEveryFieldCodexRequires pins the file format: Codex rejects
// a catalog entry that misses any of these.
func TestCatalogJSONHasEveryFieldCodexRequires(t *testing.T) {
	entries := []Entry{{Slug: "gpt-6.2-sol", Display: "d", Model: "gpt-6.2-sol", Backend: BackendName, Context: 200000}}
	b, err := CatalogJSON("template", entries, 0)
	if err != nil {
		t.Fatal(err)
	}
	var cat struct {
		Models []map[string]any `json:"models"`
	}
	if err := json.Unmarshal(b, &cat); err != nil {
		t.Fatal(err)
	}
	if len(cat.Models) != 2 || cat.Models[0]["slug"] != AutoSlug {
		t.Fatalf("catalog = %v", cat.Models)
	}
	m := cat.Models[1]
	for _, k := range []string{"slug", "display_name", "default_reasoning_level", "supported_reasoning_levels", "shell_type", "visibility", "supported_in_api", "priority", "context_window", "max_context_window", "input_modalities", "experimental_supported_tools", "model_messages"} {
		if _, ok := m[k]; !ok {
			t.Errorf("catalog entry lacks %q", k)
		}
	}
	if m["context_window"] != float64(200000) {
		t.Errorf("context_window = %v", m["context_window"])
	}
}

// TestNoInventedContextWindow: with no real number, no budget is written.
func TestNoInventedContextWindow(t *testing.T) {
	b, err := CatalogJSON("t", []Entry{{Slug: "m", Model: "m", Backend: BackendName}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "context_window") {
		t.Fatalf("invented a context window: %s", b)
	}
}

// TestRefreshReplacesTheRecord: a refresh must persist the new rotating token.
func TestRefreshReplacesTheRecord(t *testing.T) {
	f := newFakeOpenAI(t)
	defer withFakeOpenAI(t, f)()
	st := store(t)
	raw := fmt.Sprintf(`{"client_id":%q,"access_token":"old","refresh_token":"rt-1","expiry":%q,"authorized":true}`, clientIDNew, time.Now().Add(-time.Minute).Format(time.RFC3339Nano))
	if err := st.Set(credName, raw); err != nil {
		t.Fatal(err)
	}
	c, err := fresh(context.Background(), st)
	if err != nil {
		t.Fatal(err)
	}
	if c.Access != "at-refresh_token" {
		t.Errorf("access token = %q", c.Access)
	}
	reloaded, err := loadCreds(st)
	if err != nil || reloaded.Access != c.Access || reloaded.ClientID != clientIDNew {
		t.Errorf("persisted credential = %+v (%v)", reloaded, err)
	}
}

func parseEvents(t *testing.T, s string) (names []string, text string, usage map[string]any) {
	t.Helper()
	var final map[string]any
	sc := bufio.NewScanner(strings.NewReader(s))
	sc.Buffer(make([]byte, 0, 1<<20), 1<<20)
	cur := ""
	for sc.Scan() {
		line := sc.Text()
		if n, ok := strings.CutPrefix(line, "event: "); ok {
			cur = n
			names = append(names, n)
			continue
		}
		d, ok := strings.CutPrefix(line, "data: ")
		if !ok || cur == "" {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(d), &ev); err != nil {
			t.Fatalf("bad event JSON: %v", err)
		}
		switch cur {
		case "response.output_text.delta":
			if delta, ok := ev["delta"].(string); ok {
				text += delta
			}
		case "response.completed":
			if r, ok := ev["response"].(map[string]any); ok {
				final = r
			}
		}
	}
	if final != nil {
		if u, ok := final["usage"].(map[string]any); ok {
			usage = u
		}
	}
	return names, text, usage
}

// TestReturningSignInReusesTheRegistration: once a client is registered for
// this host, the next sign-in presents that client ID with the stored hints
// instead of registering a second agent, and keeps the ID when the callback
// omits it.
func TestReturningSignInReusesTheRegistration(t *testing.T) {
	f := newFakeOpenAI(t)
	defer withFakeOpenAI(t, f)()
	st := store(t)
	first := func(u string) error {
		q, _ := url.Parse(u)
		f.nonce = q.Query().Get("nonce")
		go func() {
			if resp, e := http.Get(q.Query().Get("redirect_uri") + "?code=abc&state=" + url.QueryEscape(q.Query().Get("state")) + "&client_id=oaiapp_1"); e == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}
	if _, err := Login(context.Background(), st, first); err != nil {
		t.Fatalf("first login: %v", err)
	}
	f.issued = "oaiapp_1"
	f.nonce = ""
	var second string
	a, err := Login(context.Background(), st, func(u string) error {
		second = u
		q, _ := url.Parse(u)
		f.nonce = q.Query().Get("nonce")
		go func() {
			if resp, e := http.Get(q.Query().Get("redirect_uri") + "?code=abc&state=" + url.QueryEscape(q.Query().Get("state"))); e == nil {
				resp.Body.Close()
			}
		}()
		return nil
	})
	if err != nil {
		t.Fatalf("returning login: %v", err)
	}
	q, _ := url.Parse(second)
	switch {
	case q.Query().Get("client_id") != "oaiapp_1":
		t.Errorf("returning sign-in re-registered: %s", second)
	case q.Query().Get("agent_name_hint") != "":
		t.Errorf("agent_name_hint was sent on reauthorization: %s", second)
	case q.Query().Get("id_token_hint") == "":
		t.Errorf("no id_token_hint on reauthorization: %s", second)
	}
	got, err := loadCreds(st)
	if err != nil || got.ClientID != "oaiapp_1" || a.Email != "operator@example.test" {
		t.Fatalf("returning credential = %+v (%v)", got, err)
	}
}

// TestCallbackNamingAnotherClientIsRefused: a different issued client must not
// replace this host's registration.
func TestCallbackNamingAnotherClientIsRefused(t *testing.T) {
	f := newFakeOpenAI(t)
	defer withFakeOpenAI(t, f)()
	st := store(t)
	if err := st.Set(credName, fmt.Sprintf(`{"client_id":"oaiapp_1","access_token":"at-1","email":"operator@example.test","expiry":%q,"authorized":true}`, time.Now().Add(time.Hour).Format(time.RFC3339Nano))); err != nil {
		t.Fatal(err)
	}
	_, err := Login(context.Background(), st, func(u string) error {
		q, _ := url.Parse(u)
		f.nonce = q.Query().Get("nonce")
		go func() {
			if resp, e := http.Get(q.Query().Get("redirect_uri") + "?code=abc&state=" + url.QueryEscape(q.Query().Get("state")) + "&client_id=oaiapp_other"); e == nil {
				resp.Body.Close()
			}
		}()
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "different client") {
		t.Fatalf("foreign client accepted: %v", err)
	}
	if got, _ := loadCreds(st); got == nil || got.ClientID != "oaiapp_1" {
		t.Fatalf("stored registration was replaced: %+v", got)
	}
}

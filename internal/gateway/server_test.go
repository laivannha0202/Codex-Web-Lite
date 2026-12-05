package gateway

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

const fixtureBootstrapKey = "fixture-only-bootstrap-key-0123456789"

func fixture(t *testing.T, timeout time.Duration) (*Server, string, *http.Cookie, string) {
	t.Helper()
	const base = "http://127.0.0.1:8787"
	s, err := New("127.0.0.1:8787", fixtureBootstrapKey, timeout)
	if err != nil {
		t.Fatal(err)
	}
	cookie := fixtureAdminCookie(t, s)
	out := form(t, s, "/admin/keys", cookie, url.Values{"action": {"create"}}, base)
	key := regexp.MustCompile(`gw_[a-f0-9]{64}`).FindString(out.Body.String())
	if out.Code != 201 || key == "" {
		t.Fatalf("create key returned %d", out.Code)
	}
	return s, base, cookie, key
}

func fixtureAdminCookie(t *testing.T, s *Server) *http.Cookie {
	t.Helper()
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("GET", DesktopBootstrapURL(s.host, fixtureBootstrapKey), nil))
	cookies := w.Result().Cookies()
	if w.Code != http.StatusSeeOther || len(cookies) != 1 {
		t.Fatalf("desktop bootstrap returned %d", w.Code)
	}
	return cookies[0]
}

func form(t *testing.T, s *Server, path string, cookie *http.Cookie, values url.Values, origin string) *httptest.ResponseRecorder {
	t.Helper()
	payload, _ := url.ParseQuery(values.Encode())
	if cookie != nil {
		payload.Set("csrf", s.adminCSRF(cookie.Value))
	}
	r := httptest.NewRequest("POST", "http://"+s.host+path, strings.NewReader(payload.Encode()))
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func pending(t *testing.T, s *Server, needle string) *task {
	t.Helper()
	for i := 0; i < 500; i++ {
		s.manual.mu.Lock()
		for _, t := range s.manual.tasks {
			if strings.Contains(t.Prompt, needle) {
				s.manual.mu.Unlock()
				return t
			}
		}
		s.manual.mu.Unlock()
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("no pending handoff for %q", needle)
	return nil
}

func request(ctx context.Context, method, endpoint, key, body string) *http.Request {
	r, err := http.NewRequestWithContext(ctx, method, endpoint, strings.NewReader(body))
	if err != nil {
		panic(err)
	}
	r.Header.Set("X-API-Key", key)
	r.Header.Set("Content-Type", "application/json")
	return r
}

func TestMessagesManualToolRoundTrip(t *testing.T) {
	s, base, cookie, key := fixture(t, 10*time.Second)
	body := `{"model":"chatgpt-web-manual","max_tokens":100,"stream":true,"messages":[{"role":"user","content":"read the fixture"}],"tools":[{"name":"Read","input_schema":{"type":"object"}},{"name":"List","input_schema":{"type":"object"}}]}`
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stream := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, request(ctx, "POST", base+"/v1/messages", key, body))
		stream <- w
	}()
	task := pending(t, s, "read the fixture")
	if out := form(t, s, "/admin/tasks", cookie, url.Values{"action": {"deliver"}, "id": {task.ID}, "reply": {`[{"type":"tool_use","name":"Undeclared","input":{}}]`}}, base); out.Code != 400 {
		t.Fatalf("undeclared tool returned %d", out.Code)
	}
	if out := form(t, s, "/admin/tasks", cookie, url.Values{"action": {"deliver"}, "id": {task.ID}, "reply": {`[{"type":"tool_use","name":"Read","input":{"path":"fixture.go"}},{"type":"tool_use","name":"List","input":{}}]`}}, base); out.Code != 303 {
		t.Fatalf("deliver returned %d", out.Code)
	}
	var events, ids []string
	resp := <-stream
	if resp.Code != 200 || resp.Header().Get("Content-Type") != "text/event-stream" || !resp.Flushed {
		t.Fatalf("stream returned %d", resp.Code)
	}
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		if kind, ok := strings.CutPrefix(scanner.Text(), "event: "); ok {
			events = append(events, kind)
		}
		if id := regexp.MustCompile(`toolu_[a-f0-9]{64}`).FindString(scanner.Text()); id != "" {
			ids = append(ids, id)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	want := "message_start content_block_start content_block_delta content_block_stop content_block_start content_block_delta content_block_stop message_delta message_stop"
	if strings.Join(events, " ") != want || len(ids) != 2 || ids[0] == ids[1] {
		t.Fatalf("events=%v ids=%v", events, ids)
	}
	history := fmt.Sprintf(`{"model":"chatgpt-web-manual","max_tokens":100,"stop_sequences":["END"],"messages":[{"role":"user","content":"continue"},{"role":"assistant","content":[{"type":"tool_use","id":%q,"name":"Read","input":{}},{"type":"tool_use","id":%q,"name":"List","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":%q,"content":"fixture contents"},{"type":"tool_result","tool_use_id":%q,"content":"fixture listing"}]}]}`, ids[0], ids[1], ids[0], ids[1])
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, request(ctx, "POST", base+"/v1/messages", key, history))
		done <- w
	}()
	next := pending(t, s, "fixture contents")
	if next.ID == task.ID || !strings.Contains(next.Prompt, ids[1]) {
		t.Fatal("history is missing tool identity")
	}
	if out := form(t, s, "/admin/tasks", cookie, url.Values{"action": {"deliver"}, "id": {task.ID}, "reply": {`[{"type":"text","text":"stale"}]`}}, base); out.Code != 409 {
		t.Fatalf("stale answer returned %d", out.Code)
	}
	if out := form(t, s, "/admin/tasks", cookie, url.Values{"action": {"deliver"}, "id": {next.ID}, "reply": {`[{"type":"text","text":"fixture complete END hidden"},{"type":"text","text":"hidden block"}]`}}, base); out.Code != 303 {
		t.Fatalf("second delivery returned %d", out.Code)
	}
	w := <-done
	var result struct {
		Content    []block
		StopReason string `json:"stop_reason"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != 200 || result.StopReason != "stop_sequence" || len(result.Content) != 1 || result.Content[0].Text != "fixture complete " {
		t.Fatalf("unexpected response %d %s", w.Code, w.Body)
	}
}

func TestSecurityAndProviderFailure(t *testing.T) {
	s, base, cookie, key := fixture(t, 35*time.Millisecond)
	do := func(method, path, key, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, request(context.Background(), method, base+path, key, body))
		return w
	}
	cases := []struct {
		method, path, key, body string
		status                  int
	}{
		{"GET", "/health", "", "", 200},
		{"GET", "/ready", "", "", 200},
		{"GET", "/v1/models", "wrong", "", 401},
		{"GET", "/v1/models", key, "", 200},
		{"POST", "/v1/messages/count_tokens", key, `{"model":"chatgpt-web-manual","messages":[{"role":"user","content":"fixture"}]}`, 200},
		{"POST", "/v1/messages", key, `{"model":"unknown","max_tokens":10,"messages":[{"role":"user","content":"fixture"}]}`, 404},
		{"POST", "/v1/messages", key, `{"model":"chatgpt-web-manual","max_tokens":10,"messages":[{"role":"user","content":[]}]}`, 400},
		{"POST", "/v1/messages", key, `{"model":"chatgpt-web-manual","max_tokens":10,"messages":[{"role":"user","content":"will time out"}]}`, 504},
	}
	for _, tc := range cases {
		if w := do(tc.method, tc.path, tc.key, tc.body); w.Code != tc.status {
			t.Errorf("%s %s got %d, want %d", tc.method, tc.path, w.Code, tc.status)
		}
	}
	evil := httptest.NewRequest("GET", "http://example.org/health", nil)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, evil)
	if w.Code != 403 {
		t.Fatalf("foreign host returned %d", w.Code)
	}
	if w := form(t, s, "/admin/keys", cookie, url.Values{"action": {"create"}}, "http://example.org"); w.Code != 403 {
		t.Fatalf("cross-origin form returned %d", w.Code)
	}
	if w := form(t, s, "/admin/keys", nil, url.Values{"action": {"create"}}, base); w.Code != 401 {
		t.Fatalf("unauthenticated admin returned %d", w.Code)
	}
	s.mu.Lock()
	id := s.keys[sha256.Sum256([]byte(key))].ID
	s.mu.Unlock()
	if w := form(t, s, "/admin/keys", cookie, url.Values{"action": {"revoke"}, "id": {id}}, base); w.Code != 303 {
		t.Fatalf("revoke returned %d", w.Code)
	}
	if w := do("GET", "/v1/models", key, ""); w.Code != 401 {
		t.Fatalf("revoked key returned %d", w.Code)
	}
}

func TestOpenAIManualRequestsStayIsolated(t *testing.T) {
	s, base, cookie, key := fixture(t, 5*time.Second)
	start := func(ctx context.Context, path, body string) <-chan *httptest.ResponseRecorder {
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, request(ctx, "POST", base+path, key, body))
			done <- w
		}()
		return done
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	chat := start(ctx, "/v1/chat/completions", `{"model":"chatgpt-web-manual","messages":[{"role":"user","content":"chat fixture"}]}`)
	responses := start(context.Background(), "/v1/responses", `{"model":"chatgpt-web-manual","input":"responses fixture","store":false}`)
	chatTask := pending(t, s, "chat fixture")
	responsesTask := pending(t, s, "responses fixture")
	cancel()
	<-chat
	if out := form(t, s, "/admin/tasks", cookie, url.Values{"action": {"deliver"}, "id": {chatTask.ID}, "reply": {`[{"type":"text","text":"old"}]`}}, base); out.Code != 409 {
		t.Fatalf("cancelled chat delivery got %d", out.Code)
	}
	if out := form(t, s, "/admin/tasks", cookie, url.Values{"action": {"deliver"}, "id": {responsesTask.ID}, "reply": {`[{"type":"text","text":"responses only"}]`}}, base); out.Code != 303 {
		t.Fatalf("responses delivery got %d", out.Code)
	}
	out := <-responses
	var response struct {
		Output []struct{ Content []block }
	}
	if err := json.Unmarshal(out.Body.Bytes(), &response); err != nil || out.Code != 200 ||
		len(response.Output) != 1 || len(response.Output[0].Content) != 1 ||
		response.Output[0].Content[0].Type != "output_text" || response.Output[0].Content[0].Text != "responses only" {
		t.Fatalf("responses got %d %s", out.Code, out.Body)
	}
	chat = start(context.Background(), "/v1/chat/completions", `{"model":"chatgpt-web-manual","messages":[{"role":"user","content":"second chat fixture"}]}`)
	chatTask = pending(t, s, "second chat fixture")
	if out := form(t, s, "/admin/tasks", cookie, url.Values{"action": {"deliver"}, "id": {chatTask.ID}, "reply": {`[{"type":"text","text":"chat only"}]`}}, base); out.Code != 303 {
		t.Fatalf("chat delivery got %d", out.Code)
	}
	out = <-chat
	if out.Code != 200 || !strings.Contains(out.Body.String(), `"object":"chat.completion"`) || !strings.Contains(out.Body.String(), `"content":"chat only"`) {
		t.Fatalf("chat got %d %s", out.Code, out.Body)
	}
	for _, tc := range []struct {
		path, body, marker string
		wants              []string
	}{
		{"/v1/chat/completions", `{"model":"chatgpt-web-manual","messages":[{"role":"user","content":"stream chat"}],"stream":true}`, "stream chat", []string{`"role":"assistant"`, `"content":"stream fixture"`, `"finish_reason":"stop"`, "data: [DONE]"}},
		{"/v1/responses", `{"model":"chatgpt-web-manual","input":"stream responses","stream":true}`, "stream responses", []string{"event: response.created", "event: response.output_item.added", "event: response.content_part.added", "event: response.output_text.delta", `"delta":"stream fixture"`, "event: response.output_text.done", "event: response.content_part.done", "event: response.output_item.done", "event: response.completed"}},
	} {
		done := start(context.Background(), tc.path, tc.body)
		task := pending(t, s, tc.marker)
		reply := url.Values{"action": {"deliver"}, "id": {task.ID}, "reply": {`[{"type":"text","text":"stream fixture"}]`}}
		if out := form(t, s, "/admin/tasks", cookie, reply, base); out.Code != 303 {
			t.Fatalf("stream delivery got %d", out.Code)
		}
		out := <-done
		if out.Code != 200 || out.Header().Get("Content-Type") != "text/event-stream" {
			t.Fatalf("stream returned %d %s", out.Code, out.Body)
		}
		rest := out.Body.String()
		for _, want := range tc.wants {
			_, tail, ok := strings.Cut(rest, want)
			if !ok {
				t.Fatalf("%s stream missing %s", tc.path, want)
			}
			rest = tail
		}
	}
}

func TestStreamTimeoutAndAdminLogout(t *testing.T) {
	s, base, cookie, key := fixture(t, 10*time.Millisecond)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, request(context.Background(), "POST", base+"/v1/messages", key, `{"model":"chatgpt-web-manual","max_tokens":10,"stream":true,"messages":[{"role":"user","content":"timeout fixture"}]}`))
	events := w.Body.String()
	if w.Code != 200 || !strings.Contains(events, "event: error") || !strings.Contains(events, "RESPONSE_TIMEOUT") || strings.Contains(events, "event: message_stop") {
		t.Fatalf("unexpected timeout events %s", events)
	}
	if logout := form(t, s, "/admin/logout", cookie, nil, base); logout.Code != 303 {
		t.Fatalf("logout returned %d", logout.Code)
	}
	if replay := form(t, s, "/admin/keys", cookie, url.Values{"action": {"create"}}, base); replay.Code != 401 {
		t.Fatalf("replaying logged out session returned %d", replay.Code)
	}
}

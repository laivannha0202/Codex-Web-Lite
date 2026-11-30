package localapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// newProvider gives a provider with a short claim window and no harness.
const (
	testModelToken   = "test-provider-bearer-0123456789abcdef"
	testControlToken = "test-control-bearer-0123456789abcdef"
)

func newProvider(t *testing.T) *Provider {
	t.Helper()
	p := &Provider{
		Token:        testModelToken,
		ControlToken: testControlToken,
		Settings: func() Settings {
			return Settings{Timeout: 5 * time.Second}
		},
	}
	t.Cleanup(func() { p.Board() })
	return p
}

func do(t *testing.T, h http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(raw)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rdr)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestCatalogIsTheTwoWebRows: the listing is fixed, and nothing is discovered.
func TestCatalogIsTheTwoWebRows(t *testing.T) {
	p := newProvider(t)
	rec := do(t, p.Handler(), http.MethodGet, "/v1/models", p.Token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("models: %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Data []struct {
			ID      string `json:"id"`
			Backend string `json:"backend"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Data) != 2 || out.Data[0].ID != SlugWeb || out.Data[1].ID != SlugWebThinks {
		t.Fatalf("catalog = %+v", out.Data)
	}
	for _, d := range out.Data {
		if d.Backend != BackendName {
			t.Errorf("%s backend = %q", d.ID, d.Backend)
		}
	}
}

// TestEveryRouteNeedsTheProviderBearer: an unauthenticated caller learns
// nothing and can do nothing.
func TestEveryRouteNeedsTheProviderBearer(t *testing.T) {
	p := newProvider(t)
	h := p.Handler()
	for _, path := range []string{"/v1/models", "/control/tasks", "/control/claim?id=x"} {
		if rec := do(t, h, http.MethodGet, path, "", nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without a bearer = %d", path, rec.Code)
		}
		if rec := do(t, h, http.MethodGet, path, "wrong-token-of-the-same-length-0000", nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s with a wrong bearer = %d", path, rec.Code)
		}
	}
}

// TestUnknownModelIsRefusedWithTheList: a stale Codex config gets an answer it
// can act on, never a silent empty reply.
func TestUnknownModelIsRefusedWithTheList(t *testing.T) {
	p := newProvider(t)
	rec := do(t, p.Handler(), http.MethodPost, "/v1/responses", p.Token, map[string]any{
		"model": "cwl-auto", "input": "hi",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown model = %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), SlugWeb) {
		t.Errorf("the refusal does not name a usable model: %s", rec.Body)
	}
}

// TestTextHandoffRoundTrip: one turn, one push, one delivered answer.
func TestTextHandoffRoundTrip(t *testing.T) {
	p := newProvider(t)
	h := p.Handler()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- do(t, h, http.MethodPost, "/v1/responses", p.Token, map[string]any{
			"model": SlugWeb, "input": "explain the diff", "stream": false,
			"metadata": map[string]string{"cwd": "D:/work/proj"},
		})
	}()
	id := waitForTask(t, p)
	if rec := do(t, h, http.MethodGet, "/control/claim?id="+id, p.ControlToken, nil); rec.Code != http.StatusOK {
		t.Fatalf("claim: %d %s", rec.Code, rec.Body)
	} else if !strings.Contains(rec.Body.String(), "explain the diff") {
		t.Errorf("the claim does not carry the prompt: %s", rec.Body)
	}
	if rec := do(t, h, http.MethodPost, "/control/push", p.ControlToken, map[string]any{
		"id": id, "text": "The diff renames one field.",
	}); rec.Code != http.StatusOK {
		t.Fatalf("push: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, h, http.MethodPost, "/control/finish", p.ControlToken, map[string]any{"id": id}); rec.Code != http.StatusOK {
		t.Fatalf("finish: %d %s", rec.Code, rec.Body)
	}
	rec := <-done
	if rec.Code != http.StatusOK {
		t.Fatalf("responses = %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Status string `json:"status"`
		Output []struct {
			Type    string `json:"type"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
		Usage struct {
			InputTokens int `json:"input_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Status != "completed" || len(out.Output) != 1 || out.Output[0].Type != "message" {
		t.Fatalf("response = %s", rec.Body)
	}
	if out.Output[0].Content[0].Text != "The diff renames one field." {
		t.Errorf("text = %q", out.Output[0].Content[0].Text)
	}
	if out.Usage.InputTokens != 0 {
		t.Error("cwl claimed to know token usage it never measured")
	}
}

// TestToolCallBecomesAFunctionCall: the Web conversation asks for a tool, Codex
// gets a native function_call item and runs it itself.
func TestToolCallBecomesAFunctionCall(t *testing.T) {
	p := newProvider(t)
	h := p.Handler()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- do(t, h, http.MethodPost, "/v1/responses", p.Token, map[string]any{
			"model": SlugWeb, "input": "read go.mod", "stream": false,
		})
	}()
	id := waitForTask(t, p)
	push := `{"kind":"tool_call","tool":{"call_id":"call_1","name":"read_file","arguments":{"path":"go.mod"}}}`
	if rec := do(t, h, http.MethodPost, "/control/push", p.ControlToken, map[string]any{
		"id": id, "turn": json.RawMessage(push),
	}); rec.Code != http.StatusOK {
		t.Fatalf("push tool_call: %d %s", rec.Code, rec.Body)
	}
	rec := <-done
	var out struct {
		Output []struct {
			Type      string `json:"type"`
			CallID    string `json:"call_id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"output"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%v: %s", err, rec.Body)
	}
	if len(out.Output) != 1 || out.Output[0].Type != "function_call" || out.Output[0].Name != "read_file" {
		t.Fatalf("output = %s", rec.Body)
	}
	if out.Output[0].CallID != "call_1" || !strings.Contains(out.Output[0].Arguments, "go.mod") {
		t.Errorf("call = %+v", out.Output[0])
	}

	// The second turn carries the result back and must include it in the prompt.
	done2 := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done2 <- do(t, h, http.MethodPost, "/v1/responses", p.Token, map[string]any{
			"model": SlugWeb, "stream": false,
			"input": []map[string]any{
				{"role": "user", "content": "read go.mod"},
				{"type": "function_call", "name": "read_file", "arguments": `{"path":"go.mod"}`, "call_id": "call_1"},
				{"type": "function_call_output", "call_id": "call_1", "output": "module example.test\n"},
			},
		})
	}()
	id2 := waitForTask(t, p)
	rec2 := do(t, h, http.MethodGet, "/control/claim?id="+id2, p.ControlToken, nil)
	if !strings.Contains(rec2.Body.String(), "module example.test") {
		t.Fatalf("the tool result is missing from the handoff prompt: %s", rec2.Body)
	}
	do(t, h, http.MethodPost, "/control/push", p.ControlToken, map[string]any{"id": id2, "text": "It names module example.test."})
	do(t, h, http.MethodPost, "/control/finish", p.ControlToken, map[string]any{"id": id2})
	res := <-done2
	if res.Code != http.StatusOK {
		t.Fatalf("second turn = %d %s", res.Code, res.Body)
	}
}

// TestEmptyAnswerFailsLoudly: a finished turn with no text is a failure Codex
// reports, never a silent empty assistant message.
func TestEmptyAnswerFailsLoudly(t *testing.T) {
	p := newProvider(t)
	h := p.Handler()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- do(t, h, http.MethodPost, "/v1/responses", p.Token, map[string]any{
			"model": SlugWeb, "input": "anything", "stream": false,
		})
	}()
	id := waitForTask(t, p)
	do(t, h, http.MethodPost, "/control/finish", p.ControlToken, map[string]any{"id": id})
	rec := <-done
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("empty answer = %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "without an answer") {
		t.Errorf("the refusal does not say why: %s", rec.Body)
	}
}

// TestCancelEndsTheTurn: cancellation is honoured on both the Codex route and
// the control plane.
func TestCancelEndsTheTurn(t *testing.T) {
	p := newProvider(t)
	h := p.Handler()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- do(t, h, http.MethodPost, "/v1/responses", p.Token, map[string]any{
			"model": SlugWeb, "input": "long task", "stream": false,
		})
	}()
	id := waitForTask(t, p)
	if rec := do(t, h, http.MethodPost, "/v1/responses/"+id+"/cancel", p.Token, nil); rec.Code != http.StatusOK {
		t.Fatalf("cancel: %d %s", rec.Code, rec.Body)
	}
	rec := <-done
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "cancelled") {
		t.Fatalf("cancelled turn = %d %s", rec.Code, rec.Body)
	}
}

// TestPushAfterFinishIsRefused: a stale answer cannot land in a later turn.
func TestPushAfterFinishIsRefused(t *testing.T) {
	p := newProvider(t)
	h := p.Handler()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- do(t, h, http.MethodPost, "/v1/responses", p.Token, map[string]any{
			"model": SlugWeb, "input": "task", "stream": false,
		})
	}()
	id := waitForTask(t, p)
	do(t, h, http.MethodPost, "/control/push", p.ControlToken, map[string]any{"id": id, "text": "done"})
	do(t, h, http.MethodPost, "/control/finish", p.ControlToken, map[string]any{"id": id})
	<-done
	if rec := do(t, h, http.MethodPost, "/control/push", p.ControlToken, map[string]any{"id": id, "text": "late"}); rec.Code != http.StatusConflict {
		t.Fatalf("late push = %d %s", rec.Code, rec.Body)
	}
}

// TestHarnessOffIsExplicit: without a broker the routes say so instead of
// pretending to offer tools.
func TestHarnessOffIsExplicit(t *testing.T) {
	p := newProvider(t)
	rec := do(t, p.Handler(), http.MethodPost, "/harness/acquire", p.ControlToken, map[string]any{"task": "resp_x"})
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "Full Harness") {
		t.Fatalf("harness off = %d %s", rec.Code, rec.Body)
	}
}

// TestParsePieceRejectsEmptyAndMultiCall keeps the answer contract tight.
func TestParsePieceRejectsEmptyAndMultiCall(t *testing.T) {
	if _, err := ParsePiece([]byte(`{}`)); err == nil {
		t.Error("an empty turn was accepted as an answer")
	}
	two := `{"tool_calls":[{"call_id":"a","name":"t"},{"call_id":"b","name":"t"}]}`
	if _, err := ParsePiece([]byte(two)); err == nil {
		t.Error("two tool calls in one turn were accepted")
	}
	p, err := ParsePiece([]byte(`"plain text"`))
	if err != nil || p.Kind != "text" || p.Text != "plain text" {
		t.Fatalf("plain text turn = %+v %v", p, err)
	}
}

// waitForTask returns the id of the newest task still waiting for an answer.
func waitForTask(t *testing.T, p *Provider) string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tasks := p.Board().Tasks()
		for i := len(tasks) - 1; i >= 0; i-- {
			if tasks[i].State == "new" {
				return tasks[i].ID
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no task was registered")
	return ""
}

func TestHealthzReportsNoInference(t *testing.T) {
	p := newProvider(t)
	rec := do(t, p.Handler(), http.MethodGet, "/healthz", p.ControlToken, nil)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["inference"] != "none" {
		t.Fatalf("healthz claims inference: %v", out["inference"])
	}
	if _, ok := out["tasks"]; !ok {
		t.Error("healthz does not report the task count")
	}
}

// TestTwoBearersAreDisjoint: the half Codex holds must never open the control
// plane, the operator half must never impersonate the model, and a key in the
// query string is not accepted at all — Codex 0.172 misreads a control answer
// as an empty model turn, so this boundary is what keeps a turn honest.
func TestTwoBearersAreDisjoint(t *testing.T) {
	p := newProvider(t)
	h := p.Handler()
	if rec := do(t, h, http.MethodGet, "/v1/models", p.ControlToken, nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("control bearer opened the model plane: %d", rec.Code)
	}
	if rec := do(t, h, http.MethodGet, "/control/tasks", p.Token, nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("model bearer opened the control plane: %d", rec.Code)
	}
	if rec := do(t, h, http.MethodGet, "/control/tasks?token="+p.ControlToken, "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("query-string bearer accepted: %d", rec.Code)
	}
	if rec := do(t, h, http.MethodGet, "/control/tasks", p.ControlToken, nil); rec.Code != http.StatusOK {
		t.Errorf("control bearer refused on its own plane: %d", rec.Code)
	}
}

// TestStatusReportsTheRunningPolicy: the dashboard and CLI read one endpoint, so
// they cannot disagree about whether the harness is on.
func TestStatusReportsTheRunningPolicy(t *testing.T) {
	p := newProvider(t)
	p.CreatedAt = time.Now().Add(-3 * time.Second)
	p.Settings = func() Settings {
		return Settings{Timeout: 5 * time.Second, Policy: "autonomous", Roots: []string{`C:\Code`}, Write: true, Exec: true}
	}
	rec := do(t, p.Handler(), http.MethodGet, "/status", p.ControlToken, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	var st StatusReport
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.OK || st.Policy != "autonomous" || len(st.Roots) != 1 || !st.Write || !st.Exec {
		t.Fatalf("status = %+v", st)
	}
	if st.Harness {
		t.Error("status claimed a harness this provider does not run")
	}
	if st.Inference != "none" {
		t.Errorf("inference = %q", st.Inference)
	}
}

// TestWorkspaceComesFromCodexNotTheModel: the directory a turn belongs to is
// read from Codex's own environment context inside the turn input, so the
// broker authorizes against a real path and the model can never name its own
// workspace. A relative <cwd> is ignored rather than trusted.
func TestWorkspaceComesFromCodexNotTheModel(t *testing.T) {
	turn := func(text string) request {
		raw, err := json.Marshal([]map[string]any{{
			"role": "user",
			"content": []map[string]any{
				{"type": "input_text", "text": text},
			},
		}})
		if err != nil {
			t.Fatal(err)
		}
		return request{Input: raw}
	}
	cases := []struct{ name, text, want string }{
		{"absolute", `<environment_context><cwd>D:\.tools\t1</cwd></environment_context>`, `D:\.tools\t1`},
		{"relative ignored", `<environment_context><cwd>./rel</cwd></environment_context>`, ""},
		{"absent", "plain prompt", ""},
	}
	for _, c := range cases {
		if got := workspaceOf("codex", turn(c.text)); got != c.want {
			t.Errorf("%s: workspace = %q, want %q", c.name, got, c.want)
		}
	}
	if got := workspaceOf(`D:\Code`, turn("no context")); got != `D:\Code` {
		t.Errorf("an absolute owner must win: %q", got)
	}
}

// TestCodexFlatTurnIDRecognised: Codex 0.172 sends the turn id twice, flat and
// nested. The flat field is what a retry actually carries in the captured
// request, so a turn must never be keyed on the nested copy alone.
func TestCodexFlatTurnIDRecognised(t *testing.T) {
	in := request{ClientMetadata: map[string]any{"turn_id": "01a22b7d-eba1-75a0-9a2d-8c54a88d8ede"}}
	if got := turnKey(in); got != "01a22b7d-eba1-75a0-9a2d-8c54a88d8ede" {
		t.Fatalf("turnKey = %q, want the flat turn_id", got)
	}
	nested := request{ClientMetadata: map[string]any{
		"x-codex-turn-metadata": `{"turn_id":"nested-1","root_turn_id":"root-1"}`}}
	if got := turnKey(nested); got != "nested-1" {
		t.Fatalf("turnKey = %q, want the nested turn_id", got)
	}
	if got := turnKey(request{ClientMetadata: map[string]any{}}); got != "" {
		t.Fatalf("turnKey = %q, want empty", got)
	}
}

// TestRetriedTurnReturnsTheRecordedAnswer: Codex retries a turn whose response it
// lost. The retry must deliver the answer already recorded for that turn — an
// empty completion would make Codex ask again forever — and must not queue a
// second task for the same turn id.
func TestRetriedTurnReturnsTheRecordedAnswer(t *testing.T) {
	p := newProvider(t)
	h := p.Handler()
	ask := func() *httptest.ResponseRecorder {
		return do(t, h, http.MethodPost, "/v1/responses", p.Token, map[string]any{
			"model": SlugWeb, "input": "the same turn twice", "stream": false,
			"client_metadata": map[string]any{"x-codex-turn-metadata": `{"turn_id":"retry-1"}`},
		})
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- ask() }()
	id := waitForTask(t, p)
	if rec := do(t, h, http.MethodGet, "/control/claim?id="+id, p.ControlToken, nil); rec.Code != http.StatusOK {
		t.Fatalf("claim: %d %s", rec.Code, rec.Body)
	}
	do(t, h, http.MethodPost, "/control/push", p.ControlToken, map[string]any{"id": id, "text": "the one answer"})
	do(t, h, http.MethodPost, "/control/finish", p.ControlToken, map[string]any{"id": id})
	if first := <-done; first.Code != http.StatusOK {
		t.Fatalf("first turn: %d %s", first.Code, first.Body)
	}
	again := ask()
	if again.Code != http.StatusOK || !strings.Contains(again.Body.String(), "the one answer") {
		t.Fatalf("retried turn = %d %s", again.Code, again.Body)
	}
	if n := len(p.Board().Tasks()); n != 1 {
		t.Fatalf("a retried turn became %d tasks", n)
	}
}

// TestUndispatchedTurnFailsFast: with no MCP Events subscription the turn must
// name that blocker instead of hanging for the whole claim window. The grace
// window is one constant so this test pins the behaviour, not a sleep.
func TestUndispatchedTurnFailsFast(t *testing.T) {
	prev := manualDispatchGrace
	manualDispatchGrace = 50 * time.Millisecond
	t.Cleanup(func() { manualDispatchGrace = prev })
	p := newProvider(t)
	if p.Publisher != nil {
		t.Fatal("publisher must be off for this test")
	}
	rec := do(t, p.Handler(), http.MethodPost, "/v1/responses", p.Token, map[string]any{
		"model": SlugWeb, "input": "an unsubscribed turn", "stream": false,
	})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("code = %d, want 503; body %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "automatic Web dispatch is unavailable") || !strings.Contains(body, "cwl web claim") {
		t.Fatalf("the blocker was not reported: %s", body)
	}
}

// TestPublishedTaskReachesTheSubscription is the dispatch contract: a created
// task is announced once, with its own workspace, and the board records it.
func TestPublishedTaskReachesTheSubscription(t *testing.T) {
	p := newProvider(t)
	var got []string
	p.Publisher = func(id, ws string) int { got = append(got, id+"|"+ws); return 1 }
	go func() {
		_ = do(t, p.Handler(), http.MethodPost, "/v1/responses", p.Token, map[string]any{
			"model": SlugWeb, "input": "a dispatched turn", "stream": false,
		})
	}()
	id := waitForTask(t, p)
	if _, err := p.Board().Claim(id); err != nil {
		t.Fatalf("claim: %v", err)
	}
	if len(got) != 1 || !strings.HasPrefix(got[0], id+"|") {
		t.Fatalf("published %v, want exactly this task", got)
	}
	if t2, _ := p.Board().Task(id); !t2.Dispatched || t2.Phase() != PhaseEventSent {
		t.Fatalf("task = %+v, want dispatched/EVENT_SENT", t2)
	}
}

// TestOneCodexTurnIsOneTaskAcrossRetries: the retry of a turn carries a fresh
// `turn` handle in its prompt, so identity must come from Codex's turn id, not
// from prompt text. Two requests with one turn id are one task.
func TestOneCodexTurnIsOneTaskAcrossRetries(t *testing.T) {
	prev := manualDispatchGrace
	manualDispatchGrace = 30 * time.Millisecond
	t.Cleanup(func() { manualDispatchGrace = prev })
	p := newProvider(t)
	h := p.Handler()
	ask := func(input string) *httptest.ResponseRecorder {
		return do(t, h, http.MethodPost, "/v1/responses", p.Token, map[string]any{
			"model": SlugWeb, "input": input, "stream": false,
			"client_metadata": map[string]any{"turn_id": "01a22b8c-one-turn"},
		})
	}
	first := ask("first attempt")
	second := ask("a retried attempt with a new handle in its prompt")
	if first.Code != http.StatusServiceUnavailable || second.Code != http.StatusServiceUnavailable {
		t.Fatalf("retries answered %d/%d, want the same refusal twice", first.Code, second.Code)
	}
	if n := len(p.Board().Tasks()); n != 1 {
		t.Fatalf("one Codex turn became %d tasks", n)
	}
}

package localapi

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

// fakeLMStudio is a deterministic stand-in for a local inference server. It is
// a test fixture only: the provider under test is the real code.
func fakeLMStudio(t *testing.T, reply string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v0/models", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
			{"id": "qwen2.5-coder-7b", "type": "llm", "max_context_length": 32768},
			{"id": "llava-1.6", "type": "vlm", "max_context_length": 4096},
		}})
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var in chatRequest
		json.NewDecoder(r.Body).Decode(&in)
		if in.Model == "" {
			t.Errorf("backend got no model")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		send := func(v any) {
			b, _ := json.Marshal(v)
			fmt.Fprintf(w, "data: %s\n\n", b)
			fl.Flush()
		}
		for _, chunk := range reply {
			send(map[string]any{"choices": []map[string]any{{"delta": map[string]any{"content": string(chunk)}}}})
		}
		send(map[string]any{"usage": map[string]any{"prompt_tokens": 11, "completion_tokens": 7}})
	})
	return httptest.NewServer(mux)
}

// withBackend points discovery at a test server for the duration of a test.
func withBackend(t *testing.T, srv *httptest.Server, _ any) func() {
	t.Helper()
	oldLM, oldOllama := LMStudioBase, OllamaBase
	LMStudioBase = srv.URL
	OllamaBase = "http://127.0.0.1:1" // nothing listens there
	return func() { LMStudioBase, OllamaBase = oldLM, oldOllama }
}

func provider(t *testing.T, srv *httptest.Server) *Provider {
	t.Helper()
	cfg := config.Provider{Backend: "lmstudio"}
	return &Provider{
		Token:    "test-token-0123456789abcdef",
		Settings: func() config.Provider { return cfg },
	}
}

func TestAuthAndModels(t *testing.T) {
	srv := fakeLMStudio(t, "")
	defer srv.Close()
	defer withBackend(t, srv, nil)()
	p := provider(t, srv)
	h := p.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/v1/models", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no bearer got %d, want 401", rec.Code)
	}
	req := httptest.NewRequest("GET", "/v1/models", nil)
	req.Header.Set("Authorization", "Bearer wrong")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong bearer got %d, want 401", rec.Code)
	}
	req = httptest.NewRequest("GET", "/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+p.Token)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("bearer got %d: %s", rec.Code, rec.Body)
	}
	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Backend string `json:"backend"`
	}
	json.Unmarshal(rec.Body.Bytes(), &body)
	if body.Backend != "lmstudio" || len(body.Data) != 2 || body.Data[0].ID != "cwl-qwen2-5-coder-7b" {
		t.Fatalf("catalog = %+v", body)
	}
}

// TestStreamTranslatesToResponsesEvents is the protocol contract Codex reads:
// response.created, deltas, item done, response.completed with usage.
func TestStreamTranslatesToResponsesEvents(t *testing.T) {
	srv := fakeLMStudio(t, "Hello there")
	defer srv.Close()
	defer withBackend(t, srv, nil)()
	p := provider(t, srv)

	body := `{"model":"cwl-auto","stream":true,"store":false,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}]}`
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+p.Token)
	rec := httptest.NewRecorder()
	p.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	names, text, usage := parseEvents(t, rec.Body.String())
	if names[0] != "response.created" || names[len(names)-1] != "response.completed" {
		t.Fatalf("event order: %v", names)
	}
	if text != "Hello there" {
		t.Errorf("text = %q", text)
	}
	if usage["total_tokens"] != float64(18) {
		t.Errorf("usage = %v (want the backend's own numbers)", usage)
	}
	for _, want := range []string{"response.output_item.added", "response.output_text.delta", "response.output_text.done", "response.output_item.done"} {
		if !strings.Contains(strings.Join(names, ","), want) {
			t.Errorf("missing %s in %v", want, names)
		}
	}
}

func parseEvents(t *testing.T, s string) (names []string, text string, usage map[string]any) {
	t.Helper()
	var final map[string]any
	sc := bufio.NewScanner(strings.NewReader(s))
	sc.Buffer(make([]byte, 0, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if n, ok := strings.CutPrefix(line, "event: "); ok {
			names = append(names, n)
			continue
		}
		d, ok := strings.CutPrefix(line, "data: ")
		if !ok || len(names) == 0 {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(d), &ev); err != nil {
			t.Fatalf("bad event JSON: %v", err)
		}
		switch names[len(names)-1] {
		case "response.output_text.delta":
			text += ev["delta"].(string)
		case "response.completed":
			final = ev["response"].(map[string]any)
		}
	}
	if final != nil {
		if u, ok := final["usage"].(map[string]any); ok {
			usage = u
		}
	}
	return names, text, usage
}

// TestUnknownModelIsRefusedNotSubstituted: a name the backend does not have is
// an error, never a quiet redirect to another model.
func TestUnknownModelIsRefusedNotSubstituted(t *testing.T) {
	srv := fakeLMStudio(t, "x")
	defer srv.Close()
	defer withBackend(t, srv, nil)()
	p := provider(t, srv)
	body := `{"model":"gpt-5","stream":true,"input":"hi"}`
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+p.Token)
	rec := httptest.NewRecorder()
	p.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "not available") {
		t.Errorf("body = %s", rec.Body)
	}
}

// TestNoBackendIsAnHonestError: with nothing listening, the catalog says so and
// a request is refused rather than answered by nothing.
func TestNoBackendIsAnHonestError(t *testing.T) {
	defer withBackend(t, &httptest.Server{URL: "http://127.0.0.1:1"}, nil)()
	cat := Discover(context.Background(), "")
	if cat.Backend != "" || len(cat.Entries) != 0 || cat.Err == "" {
		t.Fatalf("catalog = %+v", cat)
	}
	if !strings.Contains(cat.Err, "no local inference server") {
		t.Errorf("err = %q", cat.Err)
	}
}

// TestStoreTrueRefused keeps the provider stateless: it cannot honour the
// server-side storage Codex never needs.
func TestStoreTrueRefused(t *testing.T) {
	srv := fakeLMStudio(t, "x")
	defer srv.Close()
	defer withBackend(t, srv, nil)()
	p := provider(t, srv)
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"cwl-auto","store":true}`))
	req.Header.Set("Authorization", "Bearer "+p.Token)
	rec := httptest.NewRecorder()
	p.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "store=true") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

// TestCatalogJSONHasEveryFieldCodexRequires pins the file format: Codex rejects
// a catalog entry that misses any of these.
func TestCatalogJSONHasEveryFieldCodexRequires(t *testing.T) {
	entries := []Entry{{Slug: "cwl-auto", Display: "d", Model: "m", Base: "http://x/v1", Backend: "ollama", Context: 4096}}
	b, err := CatalogJSON("template", entries, 8192)
	if err != nil {
		t.Fatal(err)
	}
	var cat struct {
		Models []map[string]any `json:"models"`
	}
	if err := json.Unmarshal(b, &cat); err != nil {
		t.Fatal(err)
	}
	m := cat.Models[0]
	for _, k := range []string{"slug", "display_name", "default_reasoning_level", "supported_reasoning_levels", "shell_type", "visibility", "supported_in_api", "priority", "context_window", "max_context_window", "input_modalities", "experimental_supported_tools", "model_messages"} {
		if _, ok := m[k]; !ok {
			t.Errorf("catalog entry lacks %q", k)
		}
	}
	if m["context_window"] != float64(4096) {
		t.Errorf("context_window = %v", m["context_window"])
	}
}

// TestCustomToolRoundTrip: Codex's freeform tools take raw text, not JSON, so
// they are carried as a one-string function and unwrapped on the way back.
func TestCustomToolRoundTrip(t *testing.T) {
	in := responsesRequest{
		Tools: []json.RawMessage{json.RawMessage(`{"type":"custom","name":"apply_patch","description":"patch"}`)},
		Input: json.RawMessage(`[{"type":"custom_tool_call_output","call_id":"c1","output":"ok"}]`),
	}
	req, custom, err := buildChat(in, "sys")
	if err != nil {
		t.Fatal(err)
	}
	if !custom["apply_patch"] {
		t.Fatalf("custom set = %v", custom)
	}
	if len(req.Tools) != 1 || req.Tools[0]["type"] != "function" {
		t.Fatalf("tools = %v", req.Tools)
	}
	if req.Messages[len(req.Messages)-1].Role != "tool" {
		t.Fatalf("tool output not mapped: %+v", req.Messages)
	}
	tc := normaliseCall(chatToolCall{Function: struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	}{Name: "apply_patch", Arguments: `{"input":"*** Begin Patch"}`}}, custom)
	if tc.Function.Arguments != "*** Begin Patch" {
		t.Errorf("unwrapped args = %q", tc.Function.Arguments)
	}
}

// TestNamespaceToolsAreFlattened covers Codex's code-mode bundles.
func TestNamespaceToolsAreFlattened(t *testing.T) {
	in := responsesRequest{Input: json.RawMessage(`[{"type":"additional_tools","tools":[{"type":"namespace","name":"functions","tools":[{"type":"function","name":"exec_command"},{"type":"function","name":"write_stdin"}]},{"type":"web_search"}]}]`)}
	req, _, err := buildChat(in, "")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, t := range req.Tools {
		got = append(got, t["function"].(map[string]any)["name"].(string))
	}
	if strings.Join(got, ",") != "exec_command,write_stdin" {
		t.Fatalf("flattened tools = %v (web_search must be dropped: this backend cannot run it)", got)
	}
}

// TestSLUGIsStable keeps an alias from changing when a backend id contains
// punctuation, because Codex resolves the alias literally.
func TestSLUGIsStable(t *testing.T) {
	cases := map[string]string{
		"qwen2.5-coder:7b":     "cwl-qwen2-5-coder-7b",
		"llama3.2:3b-instruct": "cwl-llama3-2-3b-instruct",
		"gpt-oss-20b":          "cwl-gpt-oss-20b",
	}
	for in, want := range cases {
		if got := slugFor(in); got != want {
			t.Errorf("slugFor(%q) = %q, want %q", in, got, want)
		}
	}
}

// FuzzBuildChat feeds arbitrary Responses bodies through the converter: the
// parser sees untrusted input from whatever client is on the loopback socket.
func FuzzBuildChat(f *testing.F) {
	f.Add(`{"model":"cwl-auto","input":"hi"}`)
	f.Add(`{"input":[{"type":"custom_tool_call_output","call_id":"c","output":"x"}]}`)
	f.Add(`{"tools":[{"type":"namespace","name":"n","tools":[{"type":"function","name":"a"}]}]}`)
	f.Fuzz(func(t *testing.T, body string) {
		var in responsesRequest
		if json.Unmarshal([]byte(body), &in) != nil {
			return
		}
		_, _, _ = buildChat(in, "sys")
	})
}

package gateway

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestProviderDeliversBeforeTerminalAndCancelsOnDisconnect(t *testing.T) {
	s, _, _, key := fixture(t, 5*time.Second)
	done := make(chan error, 1)
	s.provider = fixtureProvider{open: func(InferenceRequest) func(context.Context, func(InferenceEvent) error) error {
		return func(ctx context.Context, emit func(InferenceEvent) error) error {
			if err := emit(InferenceEvent{Kind: BlockStart, Block: block{Type: "text"}}); err != nil {
				return err
			}
			if err := emit(InferenceEvent{Kind: TextDelta, Delta: "incremental fixture"}); err != nil {
				return err
			}
			<-ctx.Done()
			done <- ctx.Err()
			return ctx.Err()
		}
	}}
	h := httptest.NewServer(s.Handler())
	t.Cleanup(h.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	req := request(ctx, http.MethodPost, h.URL+"/v1/messages", key, `{
		"model":"gateway-coding-fixture","max_tokens":20,"stream":true,
		"messages":[{"role":"user","content":"incremental test"}]
	}`)
	req.Host = s.host
	response, err := h.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	scan := bufio.NewScanner(response.Body)
	for scan.Scan() && !strings.Contains(scan.Text(), "incremental fixture") {
	}
	if response.StatusCode != 200 || !strings.Contains(scan.Text(), "incremental fixture") {
		t.Fatalf("expected content before provider completion: %d %v", response.StatusCode, scan.Err())
	}
	if err := response.Body.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatalf("client disconnect gave provider %v", err)
		}
	case <-ctx.Done():
		t.Fatal("provider did not observe disconnect")
	}
}

func TestProviderRejectsUnidentifiedToolAndMissingTerminal(t *testing.T) {
	for _, tc := range []struct {
		name, path, body, done string
		invalid                []InferenceEvent
	}{
		{
			name: "Messages missing tool identity", path: "/v1/messages", done: "event: message_stop",
			body: `{"model":"gateway-coding-fixture","max_tokens":20,"stream":true,"messages":[{"role":"user","content":"fixture"}]}`,
			invalid: []InferenceEvent{
				{Kind: BlockStart, Block: block{Type: "tool_use", Name: "unidentified_fixture_tool"}},
				{Kind: ToolInputDelta, Delta: `{}`}, {Kind: BlockStop}, {Kind: InferenceStop, StopReason: "tool_use"},
			},
		},
		{
			name: "Responses missing terminal", path: "/v1/responses", done: "event: response.completed",
			body: `{"model":"gateway-coding-fixture","input":"fixture","stream":true}`,
		},
		{
			name: "Chat missing terminal", path: "/v1/chat/completions", done: "data: [DONE]",
			body: `{"model":"gateway-coding-fixture","stream":true,"messages":[{"role":"user","content":"fixture"}]}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, base, _, key := fixture(t, time.Second)
			s.provider = fixtureProvider{open: func(InferenceRequest) func(context.Context, func(InferenceEvent) error) error {
				return func(_ context.Context, emit func(InferenceEvent) error) error {
					events := []InferenceEvent{{Kind: BlockStart, Block: block{Type: "text"}}, {Kind: TextDelta, Delta: "partial fixture text"}, {Kind: BlockStop}}
					for _, update := range append(events, tc.invalid...) {
						if err := emit(update); err != nil {
							return err
						}
					}
					return nil
				}
			}}
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, request(t.Context(), http.MethodPost, base+tc.path, key, tc.body))
			output := w.Body.String()
			partial, failure := strings.Index(output, "partial fixture text"), strings.Index(output, "PROVIDER_ERROR")
			if w.Code != http.StatusOK || partial < 0 || failure < partial || strings.Contains(output, tc.done) || strings.Contains(output, "unidentified_fixture_tool") {
				t.Fatalf("malformed turn did not end with only a provider error: %d %s", w.Code, output)
			}
		})
	}
}

func TestMessagesOptionsAreBoundedAndEstimatesAreLabeled(t *testing.T) {
	s, base, _, key := fixture(t, time.Second)
	do := func(version, body string) *httptest.ResponseRecorder {
		r := request(t.Context(), http.MethodPost, base+"/v1/messages/count_tokens", key, body)
		r.Header.Set("Anthropic-Version", version)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		return w
	}
	const model = `{"model":"chatgpt-web-manual",`
	const messages = `"messages":[{"role":"system","content":[{"type":"text","text":"fixture system","cache_control":{"type":"ephemeral"}}]},{"role":"user","content":"fixture"}]}`
	valid := do("2023-06-01", model+`"output_config":{"effort":"high"},"metadata":{"user_id":"fixture"},`+messages)
	if valid.Code != 200 || valid.Header().Get("X-Gateway-Token-Usage") != "estimated" || !strings.Contains(valid.Body.String(), "input_tokens") {
		t.Fatalf("count tokens: %d %s", valid.Code, valid.Body.String())
	}
	for _, field := range []string{
		`"thinking":{"type":"adaptive"},`,
		`"output_config":{"format":{"type":"json_schema"}},`,
		`"cache_control":{"type":"ephemeral","ttl":"2h"},`,
		`"tools":[{"name":"test","input_schema":[] }],`,
	} {
		if result := do("2023-06-01", model+field+messages); result.Code != 400 {
			t.Fatalf("accepted unsupported field %s: %d", field, result.Code)
		}
	}
	if result := do("2020-01-01", model+messages); result.Code != 400 || !strings.Contains(result.Body.String(), "UNSUPPORTED_API_VERSION") {
		t.Fatal("accepted an unsupported Anthropic version")
	}
}

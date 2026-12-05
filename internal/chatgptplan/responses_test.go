package chatgptplan

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenResponsesUsesPlanGrantAndTerminalStatus(t *testing.T) {
	for _, terminal := range []string{"completed", "failed", "truncated"} {
		t.Run(terminal, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]json.RawMessage
				if r.Method != "POST" || r.URL.Path != "/responses" ||
					r.Header.Get("Authorization") != "Bearer fixture-only" ||
					json.NewDecoder(r.Body).Decode(&body) != nil ||
					string(body["model"]) != `"fixture-model"` || string(body["store"]) != "false" ||
					string(body["stream"]) != "true" || body["max_output_tokens"] != nil {
					t.Error("unexpected authorized Responses request")
					w.WriteHeader(400)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"item_id\":\"fixture\",\"delta\":\"hello\"}\n\n")
				w.(http.Flusher).Flush()
				switch terminal {
				case "completed":
					fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":4,\"output_tokens\":2}}}\n\n")
				case "failed":
					fmt.Fprint(w, "data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"code\":\"subscription_sharing_usage_limit_exceeded\"}}}\n\n")
				}
			}))
			defer server.Close()
			stream, err := openResponse(t.Context(), Grant{AccessToken: "fixture-only", Scope: DirectScope}, server.URL,
				ResponsesRequest{Model: "fixture-model", Input: []any{map[string]string{"role": "user", "content": "hello"}}})
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Close()
			var events []ResponseEvent
			err = stream.Run(func(event ResponseEvent) error {
				events = append(events, event)
				return nil
			})
			if len(events) == 0 || events[0].Delta != "hello" {
				t.Fatal("missing incremental fixture text")
			}
			switch terminal {
			case "completed":
				if err != nil || len(events) != 2 || events[1].Response.Usage == nil || events[1].Response.Usage.OutputTokens != 2 {
					t.Fatalf("terminal event and usage: %v", err)
				}
			case "failed":
				var failure *StreamFailure
				if !errors.As(err, &failure) || failure.Code != "subscription_sharing_usage_limit_exceeded" {
					t.Fatalf("expected explicit terminal usage failure, got %v", err)
				}
			case "truncated":
				if err == nil || !strings.Contains(err.Error(), "response.completed") {
					t.Fatalf("expected interrupted stream, got %v", err)
				}
			}
		})
	}
}

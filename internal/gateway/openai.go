package gateway

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

type chatRequest struct {
	Model               string        `json:"model"`
	Messages            []textMessage `json:"messages"`
	MaxCompletionTokens int           `json:"max_completion_tokens,omitempty"`
	MaxTokens           int           `json:"max_tokens,omitempty"`
	Stream              bool          `json:"stream,omitempty"`
}

type responsesRequest struct {
	Model           string          `json:"model"`
	Input           json.RawMessage `json:"input"`
	Instructions    string          `json:"instructions,omitempty"`
	MaxOutputTokens int             `json:"max_output_tokens,omitempty"`
	Store           bool            `json:"store,omitempty"`
	Stream          bool            `json:"stream,omitempty"`
}

type textMessage struct {
	Type    string `json:"type,omitempty"`
	Role    string `json:"role"`
	Content string `json:"content"`
}

func (s *Server) openAI(w http.ResponseWriter, r *http.Request) {
	body := http.MaxBytesReader(w, r.Body, maxBody)
	chat := r.URL.Path == "/v1/chat/completions"
	var model string
	var stream bool
	var history []textMessage
	var prompt any
	invalid := func() {
		writeRequestError(w, r, 400, "invalid_request_error", "INVALID_REQUEST", "Expected a supported text-only stateless request.")
	}
	if chat {
		var request chatRequest
		if decode(body, &request) != nil || request.MaxTokens < 0 || request.MaxCompletionTokens < 0 || (request.MaxTokens > 0 && request.MaxCompletionTokens > 0) {
			invalid()
			return
		}
		model, stream, history, prompt = request.Model, request.Stream, request.Messages, request
	} else {
		var request responsesRequest
		if decode(body, &request) != nil || request.MaxOutputTokens < 0 || request.Store {
			invalid()
			return
		}
		var input string
		if json.Unmarshal(request.Input, &input) == nil && input != "" {
			history = []textMessage{{Role: "user", Content: input}}
		} else if decode(strings.NewReader(string(request.Input)), &history) != nil {
			invalid()
			return
		}
		model, stream, prompt = request.Model, request.Stream, request
	}
	if model != Route {
		writeRequestError(w, r, 404, "invalid_request_error", "MODEL_NOT_AVAILABLE", "Select the manual handoff route explicitly.")
		return
	}
	if len(history) == 0 {
		invalid()
		return
	}
	for _, m := range history {
		switch m.Role {
		case "user", "assistant", "system", "developer":
		default:
			invalid()
			return
		}
		if m.Content == "" || (m.Type != "" && (chat || m.Type != "message")) {
			invalid()
			return
		}
	}
	data, _ := json.MarshalIndent(prompt, "", "  ")
	t, remove := s.enqueue("Manual text handoff. Use the request below as context. Return only a JSON array like [{\"type\":\"text\",\"text\":\"your answer\"}].\n\n"+string(data), messageRequest{})
	if t == nil {
		writeRequestError(w, r, 429, "rate_limit_error", "GATEWAY_BUSY", "All manual handoff slots are occupied.")
		return
	}
	defer remove()
	w.Header().Set("X-Gateway-Token-Usage", "unavailable")
	w.Header().Set("X-Gateway-Handoff", "manual")
	if stream {
		s.streamOpenAI(w, r, t, chat)
		return
	}
	result := s.wait(r.Context(), t, nil)
	if r.Context().Err() != nil {
		return
	}
	if result.err != "" {
		status, detail := handoffError(result.err)
		writeRequestError(w, r, status, "api_error", result.err, detail)
		return
	}
	if chat {
		writeJSON(w, 200, map[string]any{
			"id": "chatcmpl_" + strings.TrimPrefix(t.ID, "msg_"), "object": "chat.completion", "created": time.Now().Unix(), "model": model,
			"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": joinedText(result.blocks)}, "finish_reason": "stop", "logprobs": nil}},
		})
		return
	}
	item := responseItem(t.ID, "completed", []any{outputText(joinedText(result.blocks))})
	writeJSON(w, 200, response(t.ID, time.Now().Unix(), "completed", nil, []any{item}))
}

func joinedText(content []block) string {
	var answer strings.Builder
	for _, b := range content {
		answer.WriteString(b.Text)
	}
	return answer.String()
}

func outputText(text string) map[string]any {
	return map[string]any{"type": "output_text", "text": text, "annotations": []any{}, "logprobs": []any{}}
}

func responseItem(id, status string, content []any) map[string]any {
	return map[string]any{"id": id, "type": "message", "role": "assistant", "status": status, "content": content}
}

func response(id string, created int64, status string, failure any, output []any) map[string]any {
	return map[string]any{
		"id": "resp_" + strings.TrimPrefix(id, "msg_"), "object": "response", "created_at": created,
		"model": Route, "status": status, "error": failure, "incomplete_details": nil, "usage": nil, "output": output,
	}
}

func (s *Server) streamOpenAI(w http.ResponseWriter, r *http.Request, t *task, chat bool) {
	stream := newEventStream(w)
	created := time.Now().Unix()
	chunk := func(delta map[string]any, finish any) error {
		return stream.send("", map[string]any{
			"id": "chatcmpl_" + strings.TrimPrefix(t.ID, "msg_"), "object": "chat.completion.chunk", "created": created, "model": Route,
			"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}},
		})
	}
	sequence := 0
	event := func(kind string, fields map[string]any) error {
		fields["type"], fields["sequence_number"] = kind, sequence
		sequence++
		return stream.send(kind, fields)
	}
	if chat {
		if chunk(map[string]any{"role": "assistant"}, nil) != nil {
			return
		}
	} else if event("response.created", map[string]any{"response": response(t.ID, created, "in_progress", nil, []any{})}) != nil {
		return
	}
	result := s.wait(r.Context(), t, func() error { return stream.frame(": waiting for manual handoff\n\n") })
	if r.Context().Err() != nil || result.err == "STREAM_INTERRUPTED" {
		return
	}
	if result.err != "" {
		_, detail := handoffError(result.err)
		failure := map[string]any{"code": result.err, "message": detail}
		if chat {
			failure["type"] = "api_error"
			_ = stream.send("", map[string]any{"error": failure})
		} else {
			_ = event("response.failed", map[string]any{"response": response(t.ID, created, "failed", failure, []any{})})
		}
		return
	}
	if chat {
		for _, b := range result.blocks {
			if chunk(map[string]any{"content": b.Text}, nil) != nil {
				return
			}
		}
		if chunk(map[string]any{}, "stop") == nil {
			_ = stream.frame("data: [DONE]\n\n")
		}
		return
	}
	active := responseItem(t.ID, "in_progress", []any{})
	text := joinedText(result.blocks)
	final := responseItem(t.ID, "completed", []any{outputText(text)})
	part := func(kind, field string, value any) error {
		return event(kind, map[string]any{"output_index": 0, "item_id": t.ID, "content_index": 0, field: value})
	}
	if event("response.output_item.added", map[string]any{"output_index": 0, "item": active}) != nil ||
		part("response.content_part.added", "part", outputText("")) != nil {
		return
	}
	for _, b := range result.blocks {
		if event("response.output_text.delta", map[string]any{"output_index": 0, "item_id": t.ID, "content_index": 0, "delta": b.Text, "logprobs": []any{}}) != nil {
			return
		}
	}
	if event("response.output_text.done", map[string]any{"output_index": 0, "item_id": t.ID, "content_index": 0, "text": text, "logprobs": []any{}}) != nil ||
		part("response.content_part.done", "part", outputText(text)) != nil ||
		event("response.output_item.done", map[string]any{"output_index": 0, "item": final}) != nil {
		return
	}
	_ = event("response.completed", map[string]any{"response": response(t.ID, created, "completed", nil, []any{final})})
}

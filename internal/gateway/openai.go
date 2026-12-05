package gateway

import (
	"context"
	"encoding/json"
	"errors"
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
	var instructions string
	var maxTokens int
	invalid := func() {
		writeRequestError(w, r, 400, "invalid_request_error", "INVALID_REQUEST", "Expected a supported text-only stateless request.")
	}
	if chat {
		var request chatRequest
		if decode(body, &request) != nil || request.MaxTokens < 0 || request.MaxCompletionTokens < 0 || (request.MaxTokens > 0 && request.MaxCompletionTokens > 0) {
			invalid()
			return
		}
		model, stream, history = request.Model, request.Stream, request.Messages
		maxTokens = max(request.MaxTokens, request.MaxCompletionTokens)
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
		model, stream, instructions, maxTokens = request.Model, request.Stream, request.Instructions, request.MaxOutputTokens
	}
	if !s.hasModel(model) {
		writeRequestError(w, r, 404, "invalid_request_error", "MODEL_NOT_AVAILABLE", "Select a model listed by this gateway.")
		return
	}
	if len(history) == 0 {
		invalid()
		return
	}
	inference := InferenceRequest{Model: model, MaxTokens: maxTokens, TextOnly: true}
	if instructions != "" {
		inference.System = []block{{Type: "text", Text: instructions}}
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
		inference.Messages = append(inference.Messages, Message{Role: m.Role, Content: []block{{Type: "text", Text: m.Content}}})
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.timeout)
	defer cancel()
	turn, err := s.openTurn(ctx, inference)
	if err != nil {
		failure := providerError(err)
		writeRequestError(w, r, failure.Status, "api_error", failure.Code, failure.Detail)
		return
	}
	defer turn.Close()
	id := turn.ID()
	w.Header().Set("X-Gateway-Token-Usage", "unavailable")
	if s.manual != nil {
		w.Header().Set("X-Gateway-Handoff", "manual")
	}
	if stream {
		streamOpenAI(w, r, ctx, turn, model, chat)
		return
	}
	result, err := collect(ctx, turn, textOnly)
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		failure := providerError(err)
		writeRequestError(w, r, failure.Status, "api_error", failure.Code, failure.Detail)
		return
	}
	if chat {
		writeJSON(w, 200, map[string]any{
			"id": "chatcmpl_" + strings.TrimPrefix(id, "msg_"), "object": "chat.completion", "created": time.Now().Unix(), "model": model,
			"choices": []any{map[string]any{"index": 0, "message": map[string]any{"role": "assistant", "content": joinedText(result.blocks)}, "finish_reason": "stop", "logprobs": nil}},
		})
		return
	}
	item := responseItem(id, "completed", []any{outputText(joinedText(result.blocks))})
	writeJSON(w, 200, response(id, model, time.Now().Unix(), "completed", nil, []any{item}))
}

func textOnly(event InferenceEvent) error {
	if event.Kind == BlockStart && event.Block.Type != "text" {
		return errors.New("text-only endpoint received a tool call")
	}
	return nil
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

func response(id, model string, created int64, status string, failure any, output []any) map[string]any {
	return map[string]any{
		"id": "resp_" + strings.TrimPrefix(id, "msg_"), "object": "response", "created_at": created,
		"model": model, "status": status, "error": failure, "incomplete_details": nil, "usage": nil, "output": output,
	}
}

func streamOpenAI(w http.ResponseWriter, r *http.Request, ctx context.Context, turn Turn, model string, chat bool) {
	stream := newEventStream(w)
	id := turn.ID()
	created := time.Now().Unix()
	chunk := func(delta map[string]any, finish any) error {
		return stream.send("", map[string]any{
			"id": "chatcmpl_" + strings.TrimPrefix(id, "msg_"), "object": "chat.completion.chunk", "created": created, "model": model,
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
	} else if event("response.created", map[string]any{"response": response(id, model, created, "in_progress", nil, []any{})}) != nil {
		return
	}
	part := func(kind, field string, value any) error {
		return event(kind, map[string]any{"output_index": 0, "item_id": id, "content_index": 0, field: value})
	}
	started := false
	result, err := collect(ctx, turn, func(update InferenceEvent) error {
		if err := textOnly(update); err != nil {
			return err
		}
		switch update.Kind {
		case KeepAlive:
			return stream.frame(": waiting for provider\n\n")
		case BlockStart:
			if !chat && !started {
				started = true
				active := responseItem(id, "in_progress", []any{})
				if err := event("response.output_item.added", map[string]any{"output_index": 0, "item": active}); err != nil {
					return err
				}
				return part("response.content_part.added", "part", outputText(""))
			}
		case TextDelta:
			if chat {
				return chunk(map[string]any{"content": update.Delta}, nil)
			}
			return event("response.output_text.delta", map[string]any{"output_index": 0, "item_id": id, "content_index": 0, "delta": update.Delta, "logprobs": []any{}})
		}
		return nil
	})
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		failed := providerError(err)
		failure := map[string]any{"code": failed.Code, "message": failed.Detail}
		if chat {
			failure["type"] = "api_error"
			_ = stream.send("", map[string]any{"error": failure})
		} else {
			_ = event("response.failed", map[string]any{"response": response(id, model, created, "failed", failure, []any{})})
		}
		return
	}
	if chat {
		if chunk(map[string]any{}, "stop") == nil {
			_ = stream.frame("data: [DONE]\n\n")
		}
		return
	}
	text := joinedText(result.blocks)
	final := responseItem(id, "completed", []any{outputText(text)})
	if !started {
		_ = event("response.completed", map[string]any{"response": response(id, model, created, "completed", nil, []any{})})
		return
	}
	if event("response.output_text.done", map[string]any{"output_index": 0, "item_id": id, "content_index": 0, "text": text, "logprobs": []any{}}) != nil ||
		part("response.content_part.done", "part", outputText(text)) != nil ||
		event("response.output_item.done", map[string]any{"output_index": 0, "item": final}) != nil {
		return
	}
	_ = event("response.completed", map[string]any{"response": response(id, model, created, "completed", nil, []any{final})})
}

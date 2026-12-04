package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   json.RawMessage `json:"content,omitempty"`
	IsError   bool            `json:"is_error,omitempty"`
}

type tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type choice struct {
	Type            string `json:"type"`
	Name            string `json:"name,omitempty"`
	DisableParallel bool   `json:"disable_parallel_tool_use,omitempty"`
}

type messageRequest struct {
	Model     string          `json:"model"`
	MaxTokens int             `json:"max_tokens"`
	System    json.RawMessage `json:"system,omitempty"`
	Messages  []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
	Tools         []tool   `json:"tools,omitempty"`
	ToolChoice    *choice  `json:"tool_choice,omitempty"`
	StopSequences []string `json:"stop_sequences,omitempty"`
	Stream        bool     `json:"stream,omitempty"`
}

func object(raw json.RawMessage) bool {
	return len(raw) > 0 && raw[0] == '{' && json.Valid(raw)
}

func blocks(raw json.RawMessage) ([]block, error) {
	var text string
	if len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &text) == nil {
		return []block{{Type: "text", Text: text}}, nil
	}
	var out []block
	if err := decode(strings.NewReader(string(raw)), &out); err != nil || len(out) == 0 {
		return nil, errors.New("content must be text or a non-empty array of supported content blocks")
	}
	return out, nil
}

func (r messageRequest) hasTool(name string) bool {
	for _, t := range r.Tools {
		if t.Name == name {
			return true
		}
	}
	return false
}

func (r messageRequest) validate() error {
	if r.MaxTokens < 1 || len(r.Messages) == 0 {
		return errors.New("positive max_tokens and messages are required")
	}
	for _, stop := range r.StopSequences {
		if stop == "" {
			return errors.New("stop sequences must be non-empty")
		}
	}
	toolNames := make(map[string]bool)
	for _, t := range r.Tools {
		if t.Name == "" || toolNames[t.Name] || !object(t.InputSchema) {
			return errors.New("tools require distinct names and object input_schema")
		}
		toolNames[t.Name] = true
	}
	if r.ToolChoice != nil {
		switch r.ToolChoice.Type {
		case "auto", "none":
		case "any":
			if len(r.Tools) == 0 {
				return errors.New("tool_choice any requires tools")
			}
		case "tool":
			if !toolNames[r.ToolChoice.Name] {
				return errors.New("tool_choice tool requires a declared name")
			}
		default:
			return errors.New("unsupported tool_choice")
		}
	}
	if len(r.System) != 0 {
		system, err := blocks(r.System)
		if err != nil {
			return err
		}
		for _, b := range system {
			if b.Type != "text" {
				return errors.New("system supports only text blocks")
			}
		}
	}
	pending := make(map[string]bool)
	seen := make(map[string]bool)
	for _, msg := range r.Messages {
		if msg.Role != "user" && msg.Role != "assistant" {
			return errors.New("message role must be user or assistant")
		}
		content, err := blocks(msg.Content)
		if err != nil {
			return err
		}
		for _, b := range content {
			switch b.Type {
			case "text":
			case "tool_use":
				if msg.Role != "assistant" || b.ID == "" || seen[b.ID] || b.Name == "" || !object(b.Input) {
					return errors.New("invalid tool_use in history")
				}
				seen[b.ID], pending[b.ID] = true, true
			case "tool_result":
				if msg.Role != "user" || !pending[b.ToolUseID] {
					return errors.New("tool_result must reference one unanswered tool_use")
				}
				if len(b.Content) != 0 {
					result, err := blocks(b.Content)
					if err != nil {
						return err
					}
					for _, item := range result {
						if item.Type != "text" {
							return errors.New("tool_result supports only text")
						}
					}
				}
				delete(pending, b.ToolUseID)
			default:
				return errors.New("unsupported content block")
			}
		}
	}
	if len(pending) != 0 {
		return errors.New("tool results are missing from history")
	}
	return nil
}

func (r messageRequest) prompt() string {
	r.Stream = false
	data, _ := json.MarshalIndent(r, "", "  ")
	return "Manual handoff. Use the request below as conversation context. Return only a JSON array of Anthropic content blocks. For text use {\"type\":\"text\",\"text\":\"...\"}. For a client tool use {\"type\":\"tool_use\",\"name\":\"declared_name\",\"input\":{}}. The client, if approved by its operator, will run the tool and send a later request containing the result. Observe tool_choice, max_tokens, and stop_sequences.\n\n" + string(data)
}

func (r messageRequest) validateReply(reply []block) error {
	if len(reply) == 0 || len(reply) > 64 {
		return errors.New("reply must have between 1 and 64 blocks")
	}
	calls := 0
	for _, b := range reply {
		if b.ID != "" || b.ToolUseID != "" || len(b.Content) > 0 || b.IsError {
			return errors.New("reply must contain only text or tool names and inputs")
		}
		switch b.Type {
		case "text":
			if b.Text == "" || b.Name != "" || len(b.Input) != 0 {
				return errors.New("text blocks require non-empty text")
			}
		case "tool_use":
			if !r.hasTool(b.Name) || !object(b.Input) || b.Text != "" {
				return errors.New("tool_use requires a declared tool name and an object input")
			}
			calls++
			if c := r.ToolChoice; c != nil && (c.Type == "none" || (c.Type == "tool" && c.Name != b.Name) || (c.DisableParallel && calls > 1)) {
				return errors.New("reply violates tool_choice")
			}
		default:
			return errors.New("unsupported reply block")
		}
	}
	if c := r.ToolChoice; c != nil && calls == 0 && (c.Type == "any" || c.Type == "tool") {
		return errors.New("tool_choice requires a tool call")
	}
	return nil
}

func (s *Server) messages(w http.ResponseWriter, r *http.Request) {
	var request messageRequest
	if err := decode(http.MaxBytesReader(w, r.Body, maxBody), &request); err != nil {
		writeAPIError(w, 400, "invalid_request_error", "INVALID_REQUEST", "Invalid, unsupported or oversized Messages payload.")
		return
	}
	if request.Model != Route {
		writeAPIError(w, 404, "not_found_error", "MODEL_NOT_AVAILABLE", "Select the manual handoff route explicitly.")
		return
	}
	if err := request.validate(); err != nil {
		writeAPIError(w, 400, "invalid_request_error", "INVALID_REQUEST", err.Error())
		return
	}
	t, remove := s.enqueue(request.prompt(), request)
	if t == nil {
		writeAPIError(w, 429, "rate_limit_error", "GATEWAY_BUSY", "All manual handoff slots are occupied.")
		return
	}
	defer remove()
	w.Header().Set("X-Gateway-Token-Usage", "unavailable")
	w.Header().Set("X-Gateway-Handoff", "manual")
	if request.Stream {
		s.streamMessages(w, r, t)
		return
	}
	result := s.wait(r.Context(), t, nil)
	if r.Context().Err() != nil {
		return
	}
	if result.err != "" {
		status, message := handoffError(result.err)
		writeAPIError(w, status, "api_error", result.err, message)
		return
	}
	content, reason, sequence := finish(result.blocks, request.StopSequences)
	writeJSON(w, 200, message(t.ID, content, reason, sequence))
}

func finish(content []block, stops []string) ([]block, string, any) {
	for _, b := range content {
		if b.Type == "tool_use" {
			return content, "tool_use", nil
		}
	}
	for i := range content {
		index := len(content[i].Text)
		var matched string
		for _, stop := range stops {
			if at := strings.Index(content[i].Text, stop); at >= 0 && at < index {
				index, matched = at, stop
			}
		}
		if matched != "" {
			content[i].Text = content[i].Text[:index]
			return content[:i+1], "stop_sequence", matched
		}
	}
	return content, "end_turn", nil
}

func handoffError(code string) (int, string) {
	if code == "RESPONSE_TIMEOUT" {
		return 504, "The operator did not deliver the manual handoff before the deadline."
	}
	return 503, "The manual handoff was stopped."
}

func message(id string, content []block, reason, sequence any) map[string]any {
	items := make([]map[string]any, 0, len(content))
	for _, b := range content {
		if b.Type == "tool_use" {
			items = append(items, map[string]any{"type": b.Type, "id": b.ID, "name": b.Name, "input": b.Input})
		} else {
			items = append(items, map[string]any{"type": b.Type, "text": b.Text})
		}
	}
	return map[string]any{
		"id": id, "type": "message", "role": "assistant", "model": Route, "content": items,
		"stop_reason": reason, "stop_sequence": sequence, "usage": map[string]int{"input_tokens": 0, "output_tokens": 0},
	}
}

func (s *Server) streamMessages(w http.ResponseWriter, r *http.Request, t *task) {
	stream := newEventStream(w)
	send := func(kind string, payload map[string]any) error {
		payload["type"] = kind
		return stream.send(kind, payload)
	}
	if send("message_start", map[string]any{"message": message(t.ID, []block{}, nil, nil)}) != nil {
		return
	}
	result := s.wait(r.Context(), t, func() error { return send("ping", map[string]any{}) })
	if r.Context().Err() != nil || result.err == "STREAM_INTERRUPTED" {
		return
	}
	if result.err != "" {
		_, detail := handoffError(result.err)
		_ = send("error", apiError("api_error", result.err, detail, w.Header().Get("Request-Id")))
		return
	}
	content, reason, sequence := finish(result.blocks, t.request.StopSequences)
	for index, b := range content {
		start := map[string]any{"type": "text", "text": ""}
		delta := map[string]any{"type": "text_delta", "text": b.Text}
		if b.Type == "tool_use" {
			start = map[string]any{"type": "tool_use", "name": b.Name, "id": b.ID, "input": map[string]any{}}
			delta = map[string]any{"type": "input_json_delta", "partial_json": string(b.Input)}
		}
		if send("content_block_start", map[string]any{"index": index, "content_block": start}) != nil ||
			send("content_block_delta", map[string]any{"index": index, "delta": delta}) != nil ||
			send("content_block_stop", map[string]any{"index": index}) != nil {
			return
		}
	}
	if send("message_delta", map[string]any{"delta": map[string]any{"stop_reason": reason, "stop_sequence": sequence}, "usage": map[string]int{"output_tokens": 0}}) == nil {
		_ = send("message_stop", map[string]any{})
	}
}

package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

type block = ContentBlock
type tool = ToolDefinition
type choice = ToolChoice

type ContentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	ToolUseID string          `json:"tool_use_id,omitempty"`
	Content   json.RawMessage `json:"content,omitempty"`
	IsError   bool            `json:"is_error,omitempty"`
	Cache     *cacheControl   `json:"cache_control,omitempty"`
}

type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
	Cache       *cacheControl   `json:"cache_control,omitempty"`
}

type cacheControl struct {
	Type string `json:"type"`
	TTL  string `json:"ttl,omitempty"`
}

func (c *cacheControl) valid() bool {
	return c == nil || (c.Type == "ephemeral" && (c.TTL == "" || c.TTL == "5m" || c.TTL == "1h"))
}

type ToolChoice struct {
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
		Cache   *cacheControl   `json:"cache_control,omitempty"`
	} `json:"messages"`
	Tools         []tool        `json:"tools,omitempty"`
	ToolChoice    *choice       `json:"tool_choice,omitempty"`
	StopSequences []string      `json:"stop_sequences,omitempty"`
	Stream        bool          `json:"stream,omitempty"`
	Cache         *cacheControl `json:"cache_control,omitempty"`
	Metadata      *struct {
		UserID string `json:"user_id,omitempty"`
	} `json:"metadata,omitempty"`
	Thinking *struct {
		Type   string `json:"type"`
		Budget int    `json:"budget_tokens,omitempty"`
	} `json:"thinking,omitempty"`
	OutputConfig *struct {
		Effort string `json:"effort,omitempty"`
	} `json:"output_config,omitempty"`
}

type nativeRequestHints struct {
	Class      string `json:"class,omitempty"`
	Compaction string `json:"compaction,omitempty"`
}

// Claude Code's optional hints are advisory metadata. Retain the documented
// names only; these values do not grant authority or identify a session.
func requestHints(headers http.Header) nativeRequestHints {
	var hints nativeRequestHints
	switch class := headers.Get("X-Claude-Code-Request-Class"); class {
	case "main", "subagent", "workflow", "compaction", "auxiliary":
		hints.Class = class
	}
	if hints.Class == "compaction" {
		switch reason := headers.Get("X-Claude-Code-Compaction"); reason {
		case "auto", "manual", "reactive":
			hints.Compaction = reason
		}
	}
	return hints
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

func (r InferenceRequest) hasTool(name string) bool {
	for _, t := range r.Tools {
		if t.Name == name {
			return true
		}
	}
	return false
}

func (r messageRequest) validate() error {
	if len(r.Messages) == 0 {
		return errors.New("messages are required")
	}
	if !r.Cache.valid() || (r.Metadata != nil && len(r.Metadata.UserID) > 1024) {
		return errors.New("invalid cache_control or metadata")
	}
	if r.Thinking != nil && (r.Thinking.Type != "disabled" || r.Thinking.Budget != 0) {
		return errors.New("this route does not support enabled thinking")
	}
	if r.OutputConfig != nil {
		switch r.OutputConfig.Effort {
		case "", "low", "medium", "high", "xhigh", "max":
		default:
			return errors.New("unsupported output_config.effort")
		}
	}
	for _, stop := range r.StopSequences {
		if stop == "" {
			return errors.New("stop sequences must be non-empty")
		}
	}
	toolNames := make(map[string]bool)
	for _, t := range r.Tools {
		if t.Name == "" || toolNames[t.Name] || !object(t.InputSchema) || !t.Cache.valid() {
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
			if b.Type != "text" || !b.Cache.valid() || b.ID != "" || b.Name != "" || len(b.Input) > 0 || b.ToolUseID != "" || len(b.Content) > 0 || b.IsError {
				return errors.New("system supports only text blocks")
			}
		}
	}
	pending := make(map[string]bool)
	seen := make(map[string]bool)
	for _, msg := range r.Messages {
		if !msg.Cache.valid() || (msg.Role != "user" && msg.Role != "assistant" && msg.Role != "system") {
			return errors.New("invalid message role or cache_control")
		}
		content, err := blocks(msg.Content)
		if err != nil {
			return err
		}
		for _, b := range content {
			if !b.Cache.valid() {
				return errors.New("invalid content cache_control")
			}
			switch b.Type {
			case "text":
				if b.ID != "" || b.Name != "" || len(b.Input) > 0 || b.ToolUseID != "" || len(b.Content) > 0 || b.IsError {
					return errors.New("invalid text block fields")
				}
			case "tool_use":
				if msg.Role != "assistant" || b.ID == "" || seen[b.ID] || b.Name == "" || !object(b.Input) || b.Text != "" || b.ToolUseID != "" || len(b.Content) > 0 || b.IsError {
					return errors.New("invalid tool_use in history")
				}
				seen[b.ID], pending[b.ID] = true, true
			case "tool_result":
				if msg.Role != "user" || !pending[b.ToolUseID] || b.ID != "" || b.Name != "" || len(b.Input) > 0 || b.Text != "" {
					return errors.New("tool_result must reference one unanswered tool_use")
				}
				if len(b.Content) != 0 {
					result, err := blocks(b.Content)
					if err != nil && !bytes.Equal(b.Content, []byte("[]")) {
						return err
					}
					for _, item := range result {
						if item.Type != "text" || !item.Cache.valid() || item.ID != "" || item.Name != "" || len(item.Input) > 0 || item.ToolUseID != "" || len(item.Content) > 0 || item.IsError {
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

func (r messageRequest) inference(headers http.Header) InferenceRequest {
	system, _ := blocks(r.System)
	request := InferenceRequest{Model: r.Model, System: system, Tools: r.Tools, ToolChoice: r.ToolChoice,
		StopSequences: r.StopSequences, MaxTokens: r.MaxTokens, NativeHints: requestHints(headers),
		AnthropicVersion: headers.Get("Anthropic-Version"), AnthropicBeta: strings.Join(headers.Values("Anthropic-Beta"), ",")}
	if r.OutputConfig != nil {
		request.Effort = r.OutputConfig.Effort
	}
	for _, m := range r.Messages {
		content, _ := blocks(m.Content)
		request.Messages = append(request.Messages, Message{Role: m.Role, Content: content, Cache: m.Cache})
	}
	return request
}

func (r InferenceRequest) validateReply(reply []block) error {
	if len(reply) == 0 || len(reply) > 64 {
		return errors.New("reply must have between 1 and 64 blocks")
	}
	calls := 0
	for _, b := range reply {
		if b.ID != "" || b.ToolUseID != "" || len(b.Content) > 0 || b.IsError || b.Cache != nil {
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

func (s *Server) readMessages(w http.ResponseWriter, r *http.Request, count bool) (messageRequest, bool) {
	var request messageRequest
	if version := r.Header.Get("Anthropic-Version"); version != "" && version != "2023-06-01" {
		writeAPIError(w, 400, "invalid_request_error", "UNSUPPORTED_API_VERSION", "Use Anthropic-Version 2023-06-01.")
		return request, false
	}
	if err := decode(http.MaxBytesReader(w, r.Body, maxBody), &request); err != nil {
		writeAPIError(w, 400, "invalid_request_error", "INVALID_REQUEST", "Invalid, unsupported or oversized Messages payload.")
		return request, false
	}
	if _, ok := s.provider.(*PlanProvider); ok {
		caps := s.provider.Capabilities()
		if !caps.Ready {
			writeAPIError(w, 503, "api_error", caps.Authorization, "Load an authorized account and verify a selected model in Web Admin.")
			return request, false
		}
	}
	if !s.hasModel(request.Model) {
		writeAPIError(w, 404, "not_found_error", "MODEL_NOT_AVAILABLE", "Select a model listed by this gateway.")
		return request, false
	}
	if (!count && request.MaxTokens < 1) || (count && (request.MaxTokens != 0 || request.Stream || len(request.StopSequences) > 0)) {
		writeAPIError(w, 400, "invalid_request_error", "INVALID_REQUEST", "Positive max_tokens is required for Messages. Token counting has no generation settings.")
		return request, false
	}
	if err := request.validate(); err != nil {
		writeAPIError(w, 400, "invalid_request_error", "INVALID_REQUEST", err.Error())
		return request, false
	}
	return request, true
}

func (s *Server) countTokens(w http.ResponseWriter, r *http.Request) {
	request, ok := s.readMessages(w, r, true)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.timeout)
	defer cancel()
	inference := request.inference(r.Header)
	inference.Model = s.resolveModel(inference.Model)
	if inference.Model == "" {
		writeAPIError(w, 404, "not_found_error", "MODEL_NOT_AVAILABLE", "Select a model listed by this gateway.")
		return
	}
	count, err := s.provider.CountTokens(ctx, inference)
	if err != nil {
		failure := providerError(err)
		writeAPIError(w, failure.Status, "api_error", failure.Code, failure.Detail)
		return
	}
	w.Header().Set("X-Gateway-Token-Usage", s.provider.Capabilities().TokenCounting)
	writeJSON(w, 200, map[string]int{"input_tokens": count})
}

func (s *Server) messages(w http.ResponseWriter, r *http.Request) {
	request, ok := s.readMessages(w, r, false)
	if !ok {
		return
	}
	if len(request.Tools) != 0 && !s.provider.Capabilities().ToolCalls {
		writeAPIError(w, 400, "invalid_request_error", "TOOLS_UNAVAILABLE", "This route does not support client tools.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.timeout)
	defer cancel()
	turn, err := s.openTurn(ctx, request.inference(r.Header))
	if err != nil {
		failure := providerError(err)
		writeAPIError(w, failure.Status, "api_error", failure.Code, failure.Detail)
		return
	}
	defer turn.Close()
	w.Header().Set("X-Gateway-Token-Usage", "unavailable")
	w.Header().Set("X-Gateway-Ignored-Options", "cache_control, metadata, output_config.effort")
	if s.manual != nil {
		w.Header().Set("X-Gateway-Handoff", "manual")
	}
	if _, ok := s.provider.(*PlanProvider); ok {
		w.Header().Set("X-Gateway-Token-Usage", "provider-terminal")
		w.Header().Set("X-Gateway-Ignored-Options", "cache_control, metadata, max_tokens")
	}
	if request.Stream {
		streamMessages(w, r, ctx, turn, request.Model)
		return
	}
	result, err := collect(ctx, turn, nil)
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		failure := providerError(err)
		writeAPIError(w, failure.Status, "api_error", failure.Code, failure.Detail)
		return
	}
	reply := message(turn.ID(), request.Model, result.blocks, result.reason, optionalSequence(result.sequence))
	if result.usage != nil {
		reply["usage"] = result.usage
	}
	writeJSON(w, 200, reply)
}

func optionalSequence(sequence string) any {
	if sequence == "" {
		return nil
	}
	return sequence
}

func finish(content []block, stops []string) ([]block, string, string) {
	for _, b := range content {
		if b.Type == "tool_use" {
			return content, "tool_use", ""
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
	return content, "end_turn", ""
}

func message(id, model string, content []block, reason, sequence any) map[string]any {
	items := make([]map[string]any, 0, len(content))
	for _, b := range content {
		if b.Type == "tool_use" {
			items = append(items, map[string]any{"type": b.Type, "id": b.ID, "name": b.Name, "input": b.Input})
		} else {
			items = append(items, map[string]any{"type": b.Type, "text": b.Text})
		}
	}
	return map[string]any{
		"id": id, "type": "message", "role": "assistant", "model": model, "content": items,
		"stop_reason": reason, "stop_sequence": sequence, "usage": map[string]int{"input_tokens": 0, "output_tokens": 0},
	}
}

func streamMessages(w http.ResponseWriter, r *http.Request, ctx context.Context, turn Turn, model string) {
	stream := newEventStream(w)
	send := func(kind string, payload map[string]any) error {
		payload["type"] = kind
		return stream.send(kind, payload)
	}
	if send("message_start", map[string]any{"message": message(turn.ID(), model, nil, nil, nil)}) != nil {
		return
	}
	index := 0
	result, err := collect(ctx, turn, func(event InferenceEvent) error {
		switch event.Kind {
		case KeepAlive:
			return send("ping", map[string]any{})
		case BlockStart:
			start := map[string]any{"type": "text", "text": ""}
			if b := event.Block; b.Type == "tool_use" {
				start = map[string]any{"type": "tool_use", "name": b.Name, "id": b.ID, "input": map[string]any{}}
			}
			return send("content_block_start", map[string]any{"index": index, "content_block": start})
		case TextDelta:
			return send("content_block_delta", map[string]any{"index": index, "delta": map[string]any{"type": "text_delta", "text": event.Delta}})
		case ToolInputDelta:
			return send("content_block_delta", map[string]any{"index": index, "delta": map[string]any{"type": "input_json_delta", "partial_json": event.Delta}})
		case BlockStop:
			err := send("content_block_stop", map[string]any{"index": index})
			index++
			return err
		}
		return nil
	})
	if r.Context().Err() != nil {
		return
	}
	if err != nil {
		failure := providerError(err)
		_ = send("error", apiError("api_error", failure.Code, failure.Detail, w.Header().Get("Request-Id")))
		return
	}
	usage := map[string]int{"output_tokens": 0}
	if result.usage != nil {
		usage["input_tokens"], usage["output_tokens"] = result.usage.Input, result.usage.Output
	}
	if send("message_delta", map[string]any{"delta": map[string]any{"stop_reason": result.reason, "stop_sequence": optionalSequence(result.sequence)}, "usage": usage}) == nil {
		_ = send("message_stop", map[string]any{})
	}
}

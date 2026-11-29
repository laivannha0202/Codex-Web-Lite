package localapi

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// chatMessage is one OpenAI chat message this provider builds from a Responses
// request. The local backend speaks the chat-completions dialect; the mapping
// is lossy only where the two protocols genuinely differ (reasoning items,
// namespaced tool bundles), and each omission is stated rather than faked.
type chatMessage struct {
	Role       string          `json:"role"`
	Content    json.RawMessage `json:"content,omitempty"`
	ToolCalls  []chatToolCall  `json:"tool_calls,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
}

type chatToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// chatRequest is what the backend receives.
type chatRequest struct {
	Model      string           `json:"model"`
	Messages   []chatMessage    `json:"messages"`
	Tools      []map[string]any `json:"tools,omitempty"`
	ToolChoice any              `json:"tool_choice,omitempty"`
	Stream     bool             `json:"stream"`
	StreamOpts map[string]any   `json:"stream_options,omitempty"`
}

// chatResult is the model's answer in Responses terms.
type chatResult struct {
	Text      string
	ToolCalls []chatToolCall
	Usage     map[string]any
}

// buildChat maps a Responses request onto one chat completion. It returns the
// custom-tool names so replies come back as custom_tool_call items.
func buildChat(in responsesRequest, instructions string) (chatRequest, map[string]bool, error) {
	custom := map[string]bool{}
	tools := make([]map[string]any, 0, len(in.Tools))
	var addTool func(raw map[string]any)
	addTool = func(raw map[string]any) {
		switch raw["type"] {
		case "function":
			name, _ := raw["name"].(string)
			if name == "" {
				return
			}
			fn := map[string]any{"name": name}
			for _, k := range []string{"description", "parameters", "strict"} {
				if v, ok := raw[k]; ok {
					fn[k] = v
				}
			}
			tools = append(tools, map[string]any{"type": "function", "function": fn})
		case "custom":
			// A custom (free-text) tool becomes a function taking one string,
			// `input`; the reply is turned back into a custom_tool_call.
			name, _ := raw["name"].(string)
			if name == "" {
				return
			}
			custom[name] = true
			desc, _ := raw["description"].(string)
			tools = append(tools, map[string]any{"type": "function", "function": map[string]any{
				"name":        name,
				"description": desc + "\n\nCall this with {\"input\": \"<the raw tool input>\"}.",
				"parameters": map[string]any{
					"type": "object", "properties": map[string]any{"input": map[string]any{"type": "string"}},
					"required": []string{"input"},
				},
			}})
		case "namespace":
			// A bundle of nested tools (Codex "code mode"). Chat-completions
			// has no namespace concept, so each nested function is offered at
			// one level, named exactly as Codex named it.
			nested, _ := raw["tools"].([]any)
			for _, n := range nested {
				if m, ok := n.(map[string]any); ok {
					addTool(m)
				}
			}
		case "web_search", "image_generation":
			// Server-side tools this provider cannot run. Offering them would
			// promise a capability the backend lacks.
		}
	}

	// Tools arrive either at the request top level (the protocol's own shape)
	// or bundled in an `additional_tools` input item (what Codex 0.171 sends);
	// both are accepted, and both are flattened the same way.
	for _, raw := range in.Tools {
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil {
			addTool(m)
		}
	}
	input, err := decodeInput(in.Input)
	if err != nil {
		return chatRequest{}, nil, err
	}
	var msgs []chatMessage
	if strings.TrimSpace(instructions) != "" {
		b, _ := json.Marshal(instructions)
		msgs = append(msgs, chatMessage{Role: "system", Content: b})
	}
	for _, item := range input {
		if item.Type == "additional_tools" && item.Tools != nil {
			for _, raw := range item.Tools {
				addTool(raw)
			}
			continue
		}
		switch item.Type {
		case "message":
			role := item.Role
			if role == "developer" {
				role = "system"
			}
			if role != "user" && role != "assistant" && role != "system" {
				continue
			}
			parts, err := contentParts(item.Content)
			if err != nil {
				return chatRequest{}, nil, err
			}
			if len(parts) == 0 {
				continue
			}
			if role == "assistant" {
				msgs = append(msgs, chatMessage{Role: "assistant", Content: textOnly(parts)})
				continue
			}
			msgs = append(msgs, chatMessage{Role: role, Content: parts})
		case "function_call", "custom_tool_call":
			args := item.Arguments
			if item.Type == "custom_tool_call" {
				b, _ := json.Marshal(map[string]string{"input": item.Input})
				args = string(b)
			}
			tc := chatToolCall{ID: item.CallID, Type: "function"}
			tc.Function.Name, tc.Function.Arguments = item.Name, args
			msgs = append(msgs, chatMessage{Role: "assistant", Content: json.RawMessage(`""`), ToolCalls: []chatToolCall{tc}})
		case "function_call_output", "custom_tool_call_output":
			msgs = append(msgs, chatMessage{Role: "tool", ToolCallID: item.CallID, Content: item.Output})
		case "reasoning":
			// Codex sends encrypted reasoning for its own replay; a local
			// backend cannot use it, so it is dropped rather than mangled.
		}
	}
	req := chatRequest{Model: "", Messages: msgs, Tools: tools}
	if len(tools) > 0 {
		req.ToolChoice = mapToolChoice(in.ToolChoice)
	}
	return req, custom, nil
}

// decodeInput accepts both the array and the single-string `input` shape.
func decodeInput(raw json.RawMessage) ([]inputItem, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, err
		}
		b, _ := json.Marshal(s)
		return []inputItem{{Type: "message", Role: "user", Content: b}}, nil
	}
	var items []inputItem
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("input must be a string or an array of items: %w", err)
	}
	return items, nil
}

// inputItem is any Responses input element this provider understands.
type inputItem struct {
	Type      string           `json:"type"`
	Role      string           `json:"role"`
	Content   json.RawMessage  `json:"content"`
	Tools     []map[string]any `json:"tools"`
	Name      string           `json:"name"`
	Arguments string           `json:"arguments"`
	Input     string           `json:"input"`
	CallID    string           `json:"call_id"`
	Output    json.RawMessage  `json:"output"`
}

// contentParts converts a message's content to chat content: a plain string
// when it is all text, or a multimodal array when images are present.
func contentParts(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if raw[0] == '"' {
		return raw, nil
	}
	var parts []struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		ImageURL string `json:"image_url"`
	}
	if err := json.Unmarshal(raw, &parts); err != nil {
		return nil, fmt.Errorf("message content: %w", err)
	}
	text := make([]string, 0, len(parts))
	var multi []map[string]any
	images := false
	for _, p := range parts {
		switch p.Type {
		case "input_text", "output_text", "text":
			text = append(text, p.Text)
			multi = append(multi, map[string]any{"type": "text", "text": p.Text})
		case "input_image":
			images = true
			multi = append(multi, map[string]any{"type": "image_url", "image_url": map[string]any{"url": p.ImageURL}})
		}
	}
	if !images {
		b, _ := json.Marshal(strings.Join(text, "\n"))
		return b, nil
	}
	b, _ := json.Marshal(multi)
	return b, nil
}

func textOnly(parts json.RawMessage) json.RawMessage {
	if len(parts) == 0 || parts[0] == '"' {
		return parts
	}
	var multi []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	_ = json.Unmarshal(parts, &multi)
	var sb strings.Builder
	for _, p := range multi {
		if p.Type == "text" {
			sb.WriteString(p.Text)
		}
	}
	b, _ := json.Marshal(sb.String())
	return b
}

// mapToolChoice translates Responses tool_choice into the chat dialect.
func mapToolChoice(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		switch s {
		case "auto", "none", "required":
			return s
		}
		return nil
	}
	var obj struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Name != "" {
		return map[string]any{"type": "function", "function": map[string]any{"name": obj.Name}}
	}
	return nil
}

// chatURL joins the backend root and a path without doubling slashes.
func chatURL(base, path string) string {
	return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(path, "/")
}

// stream asks the backend for one streaming completion, translating its deltas
// into Responses events as they arrive. Tool calls are buffered until complete,
// because their arguments are only meaningful as a whole.
func (p *Provider) stream(ctx context.Context, e Entry, req chatRequest, sw *sseWriter, rid string, itemID func(string) string, custom map[string]bool) (*chatResult, error) {
	req.Model = e.Model
	req.Stream = true
	req.StreamOpts = map[string]any{"include_usage": true}
	resp, err := p.post(ctx, e.Base, req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	out := &chatResult{}
	var msgStarted bool
	var text strings.Builder
	msgID := itemID("msg")
	var order []string
	calls := map[int]*chatToolCall{}

	startMessage := func() error {
		if msgStarted {
			return nil
		}
		msgStarted = true
		if err := sw.event("response.output_item.added", map[string]any{"type": "response.output_item.added", "output_index": len(order), "item": map[string]any{
			"type": "message", "id": msgID, "role": "assistant", "status": "in_progress", "content": []any{},
		}}); err != nil {
			return err
		}
		order = append(order, "message")
		return sw.event("response.content_part.added", map[string]any{"type": "response.content_part.added", "item_id": msgID, "output_index": 0, "content_index": 0, "part": map[string]any{"type": "output_text", "text": "", "annotations": []any{}}})
	}

	err = readSSE(ctx, resp.Body, func(data []byte) error {
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal(data, &chunk); err != nil {
			return fmt.Errorf("%w: unreadable stream event", errUpstream)
		}
		if chunk.Usage != nil && chunk.Usage.PromptTokens+chunk.Usage.CompletionTokens > 0 {
			out.Usage = map[string]any{
				"input_tokens": chunk.Usage.PromptTokens, "output_tokens": chunk.Usage.CompletionTokens,
				"total_tokens": chunk.Usage.PromptTokens + chunk.Usage.CompletionTokens,
			}
		}
		for _, ch := range chunk.Choices {
			if ch.Delta.Content != "" {
				if err := startMessage(); err != nil {
					return err
				}
				text.WriteString(ch.Delta.Content)
				if text.Len() > maxReplyBytes {
					return fmt.Errorf("%w: reply exceeded %d bytes", errUpstream, maxReplyBytes)
				}
				if err := sw.event("response.output_text.delta", map[string]any{"type": "response.output_text.delta", "item_id": msgID, "output_index": 0, "content_index": 0, "delta": ch.Delta.Content}); err != nil {
					return err
				}
			}
			for _, tc := range ch.Delta.ToolCalls {
				cur := calls[tc.Index]
				if cur == nil {
					cur = &chatToolCall{Type: "function"}
					calls[tc.Index] = cur
				}
				if tc.ID != "" {
					cur.ID = tc.ID
				}
				cur.Function.Name += tc.Function.Name
				cur.Function.Arguments += tc.Function.Arguments
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out.Text = text.String()
	if msgStarted {
		if err := sw.event("response.output_text.done", map[string]any{"type": "response.output_text.done", "item_id": msgID, "output_index": 0, "content_index": 0, "text": out.Text}); err != nil {
			return nil, err
		}
		if err := sw.event("response.output_item.done", map[string]any{"type": "response.output_item.done", "output_index": 0, "item": map[string]any{
			"type": "message", "id": msgID, "role": "assistant", "status": "completed",
			"content": []any{map[string]any{"type": "output_text", "text": out.Text, "annotations": []any{}}},
		}}); err != nil {
			return nil, err
		}
	}
	idxs := make([]int, 0, len(calls))
	for i := range calls {
		idxs = append(idxs, i)
	}
	sort.Ints(idxs)
	for n, i := range idxs {
		tc := normaliseCall(*calls[i], custom)
		out.ToolCalls = append(out.ToolCalls, tc)
		idx := len(order)
		item := map[string]any{"type": "function_call", "id": itemID("fc"), "call_id": tc.ID, "name": tc.Function.Name, "arguments": "", "status": "in_progress"}
		if custom[tc.Function.Name] {
			item = map[string]any{"type": "custom_tool_call", "id": itemID("ctc"), "call_id": tc.ID, "name": tc.Function.Name, "input": "", "status": "in_progress"}
		}
		item["output_index"] = idx
		if err := sw.event("response.output_item.added", map[string]any{"type": "response.output_item.added", "output_index": idx, "item": item}); err != nil {
			return nil, err
		}
		final := make(map[string]any, len(item))
		for k, v := range item {
			final[k] = v
		}
		final["status"] = "completed"
		delete(final, "output_index")
		if custom[tc.Function.Name] {
			final["input"] = tc.Function.Arguments
		} else {
			final["arguments"] = tc.Function.Arguments
		}
		if err := sw.event("response.output_item.done", map[string]any{"type": "response.output_item.done", "output_index": idx, "item": final}); err != nil {
			return nil, err
		}
		order = append(order, "tool")
		_ = n
	}
	return out, nil
}

// complete is the buffered path (stream:false in the client's request).
func (p *Provider) complete(ctx context.Context, e Entry, req chatRequest) (*chatResult, error) {
	req.Model = e.Model
	resp, err := p.post(ctx, e.Base, req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var body struct {
		Choices []struct {
			Message struct {
				Content   string `json:"content"`
				ToolCalls []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("%w: unreadable reply", errUpstream)
	}
	out := &chatResult{}
	if body.Usage != nil {
		out.Usage = map[string]any{"input_tokens": body.Usage.PromptTokens, "output_tokens": body.Usage.CompletionTokens, "total_tokens": body.Usage.PromptTokens + body.Usage.CompletionTokens}
	}
	for _, ch := range body.Choices {
		out.Text += ch.Message.Content
		for _, tc := range ch.Message.ToolCalls {
			out.ToolCalls = append(out.ToolCalls, normaliseCall(chatToolCall{ID: tc.ID, Type: "function", Function: struct {
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			}{Name: tc.Function.Name, Arguments: tc.Function.Arguments}}, nil))
		}
	}
	return out, nil
}

// normaliseCall unwraps the {"input": "..."} envelope used for custom tools and
// gives a tool call an id when the backend omitted one.
func normaliseCall(tc chatToolCall, custom map[string]bool) chatToolCall {
	if tc.ID == "" {
		tc.ID = "call_" + randomID()
	}
	tc.Type = "function"
	if custom[tc.Function.Name] {
		var wrap struct {
			Input string `json:"input"`
		}
		if json.Unmarshal([]byte(tc.Function.Arguments), &wrap) == nil && wrap.Input != "" {
			tc.Function.Arguments = wrap.Input
		}
	}
	if strings.TrimSpace(tc.Function.Arguments) == "" {
		tc.Function.Arguments = "{}"
	}
	return tc
}

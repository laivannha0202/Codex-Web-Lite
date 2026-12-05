package gateway

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"sync"

	"github.com/laivannha0202/codex-web-lite/internal/chatgptplan"
)

const nativeNamespace = "claude_code"

var planToolName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

func planPayload(req InferenceRequest) chatgptplan.ResponsesRequest {
	out := chatgptplan.ResponsesRequest{Model: req.Model}
	message := func(role string, blocks []string) {
		if len(blocks) != 0 {
			out.Input = append(out.Input, map[string]any{"type": "message", "role": role, "content": strings.Join(blocks, "\n")})
		}
	}
	var system []string
	for _, b := range req.System {
		system = append(system, b.Text)
	}
	message("developer", system)
	for _, msg := range req.Messages {
		role := msg.Role
		if role == "system" {
			role = "developer"
		}
		for _, b := range msg.Content {
			switch b.Type {
			case "text":
				message(role, []string{b.Text})
			case "tool_use":
				out.Input = append(out.Input, map[string]any{
					"type": "function_call", "call_id": b.ID, "name": b.Name, "namespace": nativeNamespace,
					"arguments": string(b.Input),
				})
			case "tool_result":
				result, _ := blocks(b.Content)
				var parts []string
				for _, item := range result {
					parts = append(parts, item.Text)
				}
				output := strings.Join(parts, "\n")
				if b.IsError {
					output = "Tool execution failed:\n" + output
				}
				out.Input = append(out.Input, map[string]any{"type": "function_call_output", "call_id": b.ToolUseID, "output": output})
			}
		}
	}
	if len(req.Tools) != 0 {
		var functions []any
		for _, tool := range req.Tools {
			if c := req.ToolChoice; c != nil && c.Type == "tool" && c.Name != tool.Name {
				continue
			}
			functions = append(functions, map[string]any{
				"type": "function", "name": tool.Name, "description": tool.Description,
				"parameters": tool.InputSchema, "strict": false,
			})
		}
		out.Tools = []any{map[string]any{
			"type": "namespace", "name": nativeNamespace, "description": "Tools executed by the local Claude Code client.",
			"tools": functions,
		}}
		if c := req.ToolChoice; c != nil {
			out.ToolChoice = c.Type
			if c.Type == "tool" || c.Type == "any" {
				out.ToolChoice = "required"
			}
			parallel := !c.DisableParallel
			out.ParallelTools = &parallel
		}
	}
	if req.Effort != "" {
		out.Reasoning = &struct {
			Effort string `json:"effort"`
		}{req.Effort}
	}
	return out
}

type planTurn struct {
	id        string
	request   InferenceRequest
	stream    planStream
	ctx       context.Context
	release   func()
	onFailure func(*inferenceError)
	closed    sync.Once
}

func (t *planTurn) ID() string { return t.id }

func (t *planTurn) Close() {
	t.closed.Do(func() {
		t.stream.Close()
		if t.release != nil {
			t.release()
		}
	})
}

func (t *planTurn) Run(ctx context.Context, emit func(InferenceEvent) error) error {
	if t.ctx != nil {
		ctx = t.ctx
	}
	var currentText string
	var callbackErr error
	calls := make(map[string]bool)
	for _, msg := range t.request.Messages {
		for _, item := range msg.Content {
			if item.Type == "tool_use" {
				calls[item.ID] = true
			}
		}
	}
	newCalls := 0
	invalid := &inferenceError{502, "STREAM_INTERRUPTED", "ChatGPT returned an invalid or unsupported output item."}
	send := func(events ...InferenceEvent) error {
		for _, event := range events {
			if err := emit(event); err != nil {
				callbackErr = err
				return err
			}
		}
		return nil
	}
	finishText := func() error {
		if currentText == "" {
			return nil
		}
		currentText = ""
		return send(InferenceEvent{Kind: BlockStop})
	}
	err := t.stream.Run(func(event chatgptplan.ResponseEvent) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch event.Type {
		case "":
			return send(InferenceEvent{Kind: KeepAlive})
		case "response.output_text.delta", "response.refusal.delta":
			if event.ItemID == "" || currentText != "" && currentText != event.ItemID {
				return invalid
			}
			if currentText == "" {
				currentText = event.ItemID
				if err := send(InferenceEvent{Kind: BlockStart, Block: block{Type: "text"}}); err != nil {
					return err
				}
			}
			return send(InferenceEvent{Kind: TextDelta, Delta: event.Delta})
		case "response.output_item.done":
			item := event.Item
			switch item.Type {
			case "message":
				if currentText != "" && currentText != item.ID {
					return invalid
				}
				return finishText()
			case "reasoning":
				return nil
			case "function_call":
				choice := t.request.ToolChoice
				if currentText != "" || item.Status != "completed" || item.Namespace != nativeNamespace ||
					!planToolName.MatchString(item.CallID) || calls[item.CallID] || !t.request.hasTool(item.Name) ||
					!object(json.RawMessage(item.Arguments)) ||
					choice != nil && (choice.Type == "none" || choice.Type == "tool" && choice.Name != item.Name || choice.DisableParallel && newCalls != 0) {
					return invalid
				}
				calls[item.CallID] = true
				newCalls++
				return send(InferenceEvent{Kind: BlockStart, Block: block{Type: "tool_use", Name: item.Name, ID: item.CallID}},
					InferenceEvent{Kind: ToolInputDelta, Delta: item.Arguments}, InferenceEvent{Kind: BlockStop})
			default:
				return invalid
			}
		case "response.completed":
			if currentText != "" {
				return invalid
			}
			reason := "end_turn"
			if newCalls > 0 {
				reason = "tool_use"
			} else if c := t.request.ToolChoice; c != nil && (c.Type == "any" || c.Type == "tool") {
				return invalid
			}
			end := InferenceEvent{Kind: InferenceStop, StopReason: reason}
			if usage := event.Response.Usage; usage != nil && usage.InputTokens >= 0 && usage.OutputTokens >= 0 {
				end.Usage = &TokenUsage{usage.InputTokens, usage.OutputTokens}
			}
			return send(end)
		}
		return nil
	})
	if callbackErr != nil {
		return callbackErr
	}
	if err == nil {
		return nil
	}
	if err == invalid {
		return err
	}
	var failure *inferenceError
	if ctx.Err() != nil {
		failure = providerError(ctx.Err())
	} else if _, ok := err.(*chatgptplan.StreamFailure); ok {
		failure = planError(ctx, err)
	} else {
		failure = &inferenceError{502, "STREAM_INTERRUPTED", "ChatGPT ended the stream before a valid completion."}
	}
	if t.onFailure != nil {
		t.onFailure(failure)
	}
	return failure
}

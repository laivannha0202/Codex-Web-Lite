package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

type Model struct {
	ID, Name, Owner string
	Created         time.Time
}

type ProviderCapabilities struct {
	Mode               string
	Authorization      string
	Ready              bool
	ToolCalls          bool
	Incremental        bool
	TokenCounting      string
	GatewayReadHarness bool
	GatewayHarness     bool
}

type InferenceRequest struct {
	Model                           string
	Messages                        []Message
	System                          []ContentBlock
	Tools                           []ToolDefinition
	ToolChoice                      *ToolChoice
	StopSequences                   []string
	MaxTokens                       int
	Effort                          string
	AnthropicVersion, AnthropicBeta string
	NativeHints                     nativeRequestHints
	// TextOnly applies to the text-only OpenAI endpoints in this gateway.
	TextOnly bool
}

type Message struct {
	Role    string         `json:"role"`
	Content []ContentBlock `json:"content"`
	Cache   *cacheControl  `json:"cache_control,omitempty"`
}

type EventKind int

const (
	BlockStart EventKind = iota + 1
	TextDelta
	ToolInputDelta
	BlockStop
	InferenceStop
	KeepAlive
)

type InferenceEvent struct {
	Kind                     EventKind
	Block                    ContentBlock
	Delta                    string
	StopReason, StopSequence string
	Usage                    *TokenUsage
}

type TokenUsage struct {
	Input  int `json:"input_tokens"`
	Output int `json:"output_tokens"`
}

// A Turn delivers events in order, with one open content block at a time and
// one terminal event on success. Run must stop on a callback error or context
// cancellation. The synchronous callback provides backpressure.
type Turn interface {
	ID() string
	Run(context.Context, func(InferenceEvent) error) error
	Close()
}

type Provider interface {
	Capabilities() ProviderCapabilities
	Models() []Model
	Open(context.Context, InferenceRequest) (Turn, error)
	CountTokens(context.Context, InferenceRequest) (int, error)
}

type inferenceError struct {
	Status       int
	Code, Detail string
}

func (e *inferenceError) Error() string { return e.Detail }

func providerError(err error) *inferenceError {
	var failure *inferenceError
	switch {
	case errors.As(err, &failure):
		return failure
	case errors.Is(err, context.DeadlineExceeded):
		return &inferenceError{504, "RESPONSE_TIMEOUT", "The provider did not complete the turn before the deadline."}
	case errors.Is(err, context.Canceled):
		return &inferenceError{503, "INFERENCE_CANCELLED", "The turn was cancelled."}
	default:
		return &inferenceError{502, "PROVIDER_ERROR", "The provider could not complete the request."}
	}
}

func estimateInput(request InferenceRequest) int {
	input, _ := json.Marshal(struct {
		System     []ContentBlock
		Messages   []Message
		Tools      []ToolDefinition
		ToolChoice *ToolChoice
	}{request.System, request.Messages, request.Tools, request.ToolChoice})
	return (len(input) + 3) / 4
}

type inferenceResult struct {
	blocks           []block
	reason, sequence string
	building         []byte
	open             bool
	size             int
	usage            *TokenUsage
}

func (r *inferenceResult) apply(event InferenceEvent) error {
	incomplete := errors.New("invalid provider event order")
	if r.reason != "" && event.Kind != KeepAlive {
		return incomplete
	}
	switch event.Kind {
	case KeepAlive:
	case BlockStart:
		if r.open || len(r.blocks) == 64 || (event.Block.Type != "text" && event.Block.Type != "tool_use") {
			return incomplete
		}
		if event.Block.Type == "tool_use" && (event.Block.ID == "" || event.Block.Name == "") {
			return errors.New("provider tool call is missing its ID or name")
		}
		r.blocks = append(r.blocks, event.Block)
		r.open = true
	case TextDelta, ToolInputDelta:
		if !r.open || len(event.Delta) > maxBody-r.size {
			return incomplete
		}
		active := r.blocks[len(r.blocks)-1]
		if (event.Kind == TextDelta) != (active.Type == "text") {
			return incomplete
		}
		r.building = append(r.building, event.Delta...)
		r.size += len(event.Delta)
	case BlockStop:
		if !r.open {
			return incomplete
		}
		active := &r.blocks[len(r.blocks)-1]
		if active.Type == "text" {
			active.Text = string(r.building)
		} else if object(r.building) {
			active.Input = append(json.RawMessage(nil), r.building...)
		} else {
			return incomplete
		}
		r.building = r.building[:0]
		r.open = false
	case InferenceStop:
		if r.open || event.StopReason == "" {
			return incomplete
		}
		r.reason, r.sequence = event.StopReason, event.StopSequence
		r.usage = event.Usage
	default:
		return incomplete
	}
	return nil
}

func collect(ctx context.Context, turn Turn, emit func(InferenceEvent) error) (inferenceResult, error) {
	var result inferenceResult
	err := turn.Run(ctx, func(event InferenceEvent) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := result.apply(event); err != nil {
			return err
		}
		if emit != nil {
			return emit(event)
		}
		return nil
	})
	if err == nil && result.reason == "" {
		err = errors.New("provider stream ended without a terminal event")
	}
	return result, err
}

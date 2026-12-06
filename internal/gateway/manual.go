package gateway

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const Route = "chatgpt-web-manual"
const maxTasks = 8
const deliveryReceiptTTL = 2 * time.Minute
const maxDeliveryReceipts = 32

type task struct {
	ID         string
	Prompt     string
	request    InferenceRequest
	result     chan handoffResult
	context    context.Context
	stopTurn   context.CancelFunc
	capability string
	input      string
	toolsCtx   context.Context
	stopTools  context.CancelFunc
	mutations  map[string]struct{} // guarded by manualProvider.mu
	toolCalls  int                 // guarded by manualProvider.mu
	revision   atomic.Uint64
	workspace  harnessWorkspace
}

type handoffResult struct {
	blocks []block
	err    error
}

type deliveryReceipt struct {
	handle, answer [sha256.Size]byte
	expires        time.Time
}

type manualProvider struct {
	mu                sync.Mutex
	tasks             map[string]*task
	receipts          []deliveryReceipt
	readHarness       bool
	fullHarness       bool
	defaultWorkspace  harnessWorkspace
	workspaceRequired bool
	execution         map[string]executionGrant // keyed by admitted workspace scope
	projects          map[string]bool           // active isolated project sessions
}

func (p *manualProvider) Capabilities() ProviderCapabilities {
	p.mu.Lock()
	defer p.mu.Unlock()
	return ProviderCapabilities{
		Mode: "manual_handoff", Authorization: "operator_handoff",
		Ready: len(p.tasks) < maxTasks, ToolCalls: true, TokenCounting: "estimated",
		GatewayReadHarness: p.readHarness,
		GatewayHarness:     p.fullHarness || len(p.projects) != 0,
	}
}

func (*manualProvider) Models() []Model {
	return []Model{{ID: Route, Name: "Manual ChatGPT Web handoff", Owner: "local-manual-handoff",
		Created: time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)}}
}

func (*manualProvider) CountTokens(_ context.Context, req InferenceRequest) (int, error) {
	return estimateInput(req), nil
}

func (p *manualProvider) Open(ctx context.Context, req InferenceRequest) (Turn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	selected, bound := ctx.Value(harnessWorkspaceKey{}).(harnessWorkspace)
	project := bound && p.projects[selected.scope]
	fullHarness := p.fullHarness || project
	if p.workspaceRequired {
		if !fullHarness && len(p.projects) == 0 {
			return nil, webUnavailable()
		}
		if !project && (!bound || selected.scope != p.defaultWorkspace.scope) {
			return nil, &inferenceError{403, "KEY_WORKSPACE_MISMATCH", "Use a key bound to the configured Gateway workspace."}
		}
	}
	if len(p.tasks) >= maxTasks {
		return nil, &inferenceError{429, "GATEWAY_BUSY", "All manual handoff slots are occupied."}
	}
	var capability string
	if p.readHarness || fullHarness {
		if req.ToolChoice != nil && (req.ToolChoice.Type == "any" || req.ToolChoice.Type == "tool") {
			return nil, &inferenceError{400, "CLIENT_TOOLS_UNAVAILABLE", "The Gateway-owned harness returns text to the client."}
		}
		req.Tools, req.ToolChoice, req.TextOnly = nil, nil, true
		capability = token()
	}
	instructions := "Manual handoff. Use the request below as conversation context. Return only a JSON array. For text use {\"type\":\"text\",\"text\":\"...\"}."
	if fullHarness {
		instructions = "Manual handoff using the Gateway MCP app. Call task_context first to retrieve the coding request. Pass this exact turn to each workspace tool. Wait for their results, then send the complete final answer via task_deliver. Your turn: " + capability
	} else if p.readHarness {
		instructions = "Gateway read harness. Use the configured MCP connection and pass this exact turn capability to task_context, read_file, and task_deliver. Finish with task_deliver and a text answer. Turn capability: " + capability
	} else if !req.TextOnly {
		instructions += " For client tools use {\"type\":\"tool_use\",\"name\":\"declared_name\",\"input\":{}}. The client may run tools with operator approval and send their results in a later request. Observe tool_choice, max_tokens and stop_sequences."
	}
	data, err := json.Marshal(struct {
		Model         string         `json:"model"`
		Messages      []Message      `json:"messages"`
		System        []ContentBlock `json:"system,omitempty"`
		Tools         []tool         `json:"tools,omitempty"`
		ToolChoice    *choice        `json:"tool_choice,omitempty"`
		StopSequences []string       `json:"stop_sequences,omitempty"`
		MaxTokens     int            `json:"max_tokens,omitempty"`
	}{req.Model, req.Messages, req.System, req.Tools, req.ToolChoice, req.StopSequences, req.MaxTokens})
	if err != nil {
		return nil, err
	}
	input := string(data)
	if !fullHarness {
		instructions += "\n\n" + input
	}
	turnCtx, stopTurn := context.WithCancel(ctx)
	t := &task{ID: "msg_" + token(), Prompt: instructions, request: req,
		result: make(chan handoffResult, 1), context: turnCtx, stopTurn: stopTurn, capability: capability, input: input}
	if fullHarness {
		t.workspace = p.defaultWorkspace
		if bound {
			t.workspace = selected
		}
		if grant, ok := p.execution[t.workspace.scope]; ok {
			t.workspace = grant.apply(t.workspace)
		}
		t.toolsCtx, t.stopTools = context.WithCancel(turnCtx)
		t.mutations = make(map[string]struct{})
	}
	p.tasks[t.ID] = t
	return &manualTurn{provider: p, task: t}, nil
}

func (p *manualProvider) complete(t *task, result handoffResult) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.completeLocked(t, result)
}

func (p *manualProvider) completeLocked(t *task, result handoffResult) bool {
	if p.tasks[t.ID] != t || t.context.Err() != nil {
		return false
	}
	delete(p.tasks, t.ID)
	if t.stopTools != nil {
		t.stopTools()
	}
	t.result <- result
	return true
}

// activeTaskLocked resolves only live capabilities. Completed delivery receipts
// are never usable for task context or workspace tools.
func (p *manualProvider) activeTaskLocked(handle string) *task {
	if handle != "" {
		for _, t := range p.tasks {
			if equalSecret(t.capability, handle) && t.context.Err() == nil {
				return t
			}
		}
	}
	return nil
}

func (p *manualProvider) deliver(ctx context.Context, handle, text string) error {
	if len(text) > maxBody || strings.TrimSpace(text) == "" {
		return errors.New("expected a bounded text reply")
	}
	handleHash, answerHash := sha256.Sum256([]byte(handle)), sha256.Sum256([]byte(text))
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	now := time.Now()
	for _, receipt := range p.receipts {
		if now.Before(receipt.expires) && subtle.ConstantTimeCompare(receipt.handle[:], handleHash[:]) == 1 {
			if subtle.ConstantTimeCompare(receipt.answer[:], answerHash[:]) == 1 {
				return nil
			}
			return errors.New("this turn already accepted a different answer")
		}
	}
	t := p.activeTaskLocked(handle)
	if t == nil {
		return errors.New("task capability expired or was not issued to this task")
	}
	if t.toolCalls != 0 {
		return errors.New("workspace calls are still running; wait for results before delivering")
	}
	if !p.completeLocked(t, handoffResult{blocks: []block{{Type: "text", Text: text}}}) {
		return errors.New("task already ended")
	}
	if len(p.receipts) == maxDeliveryReceipts {
		copy(p.receipts, p.receipts[1:])
		p.receipts = p.receipts[:maxDeliveryReceipts-1]
	}
	p.receipts = append(p.receipts, deliveryReceipt{handleHash, answerHash, now.Add(deliveryReceiptTTL)})
	return nil
}

func (p *manualProvider) cancelLocked(scope string) {
	result := handoffResult{err: &inferenceError{503, "HANDOFF_CANCELLED", "The operator cancelled the manual handoff."}}
	for _, t := range p.tasks {
		if scope == "" || t.workspace.scope == scope {
			p.completeLocked(t, result)
		}
	}
}

type manualTurn struct {
	provider *manualProvider
	task     *task
}

func (turn *manualTurn) ID() string { return turn.task.ID }

func (turn *manualTurn) Close() {
	turn.task.stopTurn()
	p := turn.provider
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.tasks, turn.task.ID)
}

func (turn *manualTurn) Run(ctx context.Context, emit func(InferenceEvent) error) error {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case result := <-turn.task.result:
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := turn.task.context.Err(); err != nil {
				return err
			}
			if result.err != nil {
				return result.err
			}
			return turn.deliver(result.blocks, emit)
		case <-ctx.Done():
			return ctx.Err()
		case <-turn.task.context.Done():
			return turn.task.context.Err()
		case <-ticker.C:
			if err := emit(InferenceEvent{Kind: KeepAlive}); err != nil {
				return err
			}
		}
	}
}

func (turn *manualTurn) deliver(blocks []block, emit func(InferenceEvent) error) error {
	content, reason, sequence := finish(blocks, turn.task.request.StopSequences)
	for _, b := range content {
		start := block{Type: b.Type, ID: b.ID, Name: b.Name}
		delta := InferenceEvent{Kind: TextDelta, Delta: b.Text}
		if b.Type == "tool_use" {
			delta = InferenceEvent{Kind: ToolInputDelta, Delta: string(b.Input)}
		}
		for _, event := range []InferenceEvent{{Kind: BlockStart, Block: start}, delta, {Kind: BlockStop}} {
			if err := emit(event); err != nil {
				return err
			}
		}
	}
	return emit(InferenceEvent{Kind: InferenceStop, StopReason: reason, StopSequence: sequence})
}

// Package session drives one native Codex thread through the app-server RPC,
// routing approvals and streaming events to the terminal.
package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/codex"
	"github.com/laivannha0202/codex-web-lite/internal/rpc"
)

// ClientInfo is the stable app identity sent in initialize. It matches the
// agent_name_hint used during registration.
const ClientInfo = "cwl"

// Version is the application version reported to Codex for attribution.
const Version = "0.1.0"

// Handshake and RPC timeouts. All bounded; nothing polls.
const (
	InitTimeout  = 30 * time.Second
	RPCGrace     = 60 * time.Second
	StopGrace    = 10 * time.Second
	RefreshLimit = 8 * time.Second // server times out refresh requests at ~10s
)

// Approver answers native approval requests. Implementations must return a
// decision for every request; unknown kinds are denied by the caller.
type Approver interface {
	ApproveCommand(ctx context.Context, req CommandApproval) string
	ApproveFileChange(ctx context.Context, req FileChangeApproval) string
	RequestUserInput(ctx context.Context, req UserInputRequest) (map[string][]string, error)
}

// TokenRefresher answers app-server's external-token refresh request. Returning
// an error makes the server fail the turn with an auth error, which is the
// truthful outcome.
type TokenRefresher interface {
	RefreshTokens(ctx context.Context, previousAccountID string) (accessToken, accountID, planType string, err error)
}

// CommandApproval is the subset of item/commandExecution/requestApproval shown
// to the user.
type CommandApproval struct {
	ItemID     string          `json:"itemId"`
	ThreadID   string          `json:"threadId"`
	TurnID     string          `json:"turnId"`
	Command    string          `json:"command"`
	Cwd        string          `json:"cwd"`
	Reason     string          `json:"reason"`
	Network    json.RawMessage `json:"networkApprovalContext"`
	Decisions  []string        `json:"availableDecisions"`
	HasActions bool            `json:"-"`
}

// FileChangeApproval is item/fileChange/requestApproval.
type FileChangeApproval struct {
	ItemID    string `json:"itemId"`
	ThreadID  string `json:"threadId"`
	TurnID    string `json:"turnId"`
	Reason    string `json:"reason"`
	GrantRoot string `json:"grantRoot"`
}

// UserInputQuestion is one entry of item/tool/requestUserInput.
type UserInputQuestion struct {
	ID      string `json:"id"`
	Header  string `json:"header"`
	Quest   string `json:"question"`
	IsOther bool   `json:"isOther"`
	Options []struct {
		Label       string `json:"label"`
		Description string `json:"description"`
	} `json:"options"`
}

// UserInputRequest is item/tool/requestUserInput.
type UserInputRequest struct {
	ThreadID  string              `json:"threadId"`
	TurnID    string              `json:"turnId"`
	ItemID    string              `json:"itemId"`
	Blocking  bool                `json:"isBlocking"`
	Questions []UserInputQuestion `json:"questions"`
}

// Model is one entry of model/list.
type Model struct {
	ID          string `json:"id"`
	Model       string `json:"model"`
	DisplayName string `json:"displayName"`
	Description string `json:"description"`
	Hidden      bool   `json:"hidden"`
	IsDefault   bool   `json:"isDefault"`
	Efforts     []struct {
		ReasoningEffort string `json:"reasoningEffort"`
	} `json:"supportedReasoningEfforts"`
}

// ThreadStart describes a new native thread.
type ThreadStart struct {
	Model          string
	Cwd            string
	ApprovalPolicy string // untrusted | on-request | never
	Sandbox        string // read-only | workspace-write | danger-full-access
}

// Options are per-turn overrides.
type Options struct {
	Model  string
	Effort string
	Cwd    string
}

// Event kinds streamed from a turn.
type EventKind int

const (
	EventText        EventKind = iota // assistant text delta
	EventReasoning                    // reasoning summary delta
	EventItemStarted                  // a tool call / file change / plan began
	EventItemDone                     // authoritative final item
	EventOutput                       // streamed command output
	EventTurnDone                     // terminal status
	EventServerError                  // retryable error notification
	EventWarning                      // non-fatal protocol note
)

// Event is one rendering instruction.
type Event struct {
	Kind    EventKind
	Text    string // text/reasoning/output payload or rendered summary
	Item    Item   // for EventItemStarted / EventItemDone
	Status  string // turn status for EventTurnDone
	TurnErr string // failure message for EventTurnDone
}

// Item is a decoded ThreadItem subset used for display.
type Item struct {
	ID      string
	Type    string
	Text    string // agentMessage text / plan text / query
	Command string
	Cwd     string
	Status  string
	Exit    *int
	Output  string
	Changes []FileChange
	Server  string
	Tool    string
}

// FileChange is one entry of a fileChange item.
type FileChange struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
	Diff string `json:"diff"`
}

// Turn is one in-flight turn with its event stream.
type Turn struct {
	ID     string
	Events <-chan Event
	ch     chan Event
	done   chan struct{}
	sendMu sync.Mutex
	closed bool
}

// Wait blocks until the turn reaches a terminal state or ctx expires.
func (t *Turn) Wait(ctx context.Context) {
	select {
	case <-t.done:
	case <-ctx.Done():
	}
}

// Done closes when the turn reaches a terminal state.
func (t *Turn) Done() <-chan struct{} { return t.done }

// Client is one owned app-server process plus its RPC connection.
type Client struct {
	proc   *codex.Process
	conn   *rpc.Conn
	approx Approver
	tokens TokenRefresher

	threadID string
	turnID   string

	mu      sync.Mutex
	turn    *Turn
	out     chan Event
	closed  bool
	lastErr string
}

// Open starts app-server with the documented provider configuration and
// completes the initialize/initialized handshake.
func Open(ctx context.Context, exe string, cfg codex.Config, cwd string, approx Approver, tokens TokenRefresher) (*Client, error) {
	return OpenWith(ctx, exe, codex.Args(cfg), codex.Env(cfg), cwd, approx, tokens)
}

// OpenWith starts a resolved executable with an explicit argv/environment and
// completes the handshake. Tests use it with a stand-in server; production goes
// through Open and the official binary.
func OpenWith(ctx context.Context, exe string, args, env []string, cwd string, approx Approver, tokens TokenRefresher) (*Client, error) {
	proc, err := codex.Start(ctx, exe, cwd, args, env)
	if err != nil {
		return nil, err
	}
	c := &Client{proc: proc, approx: approx, tokens: tokens}
	c.conn = rpc.NewConn(proc.Reader(), proc.Writer(), c)
	if err := c.handshake(ctx); err != nil {
		_ = proc.Stop(2 * time.Second)
		if tail := proc.StderrTail(); tail != "" {
			return nil, fmt.Errorf("%w (%s)", err, tail)
		}
		return nil, err
	}
	return c, nil
}

// handshake sends initialize and, on success, the initialized notification.
func (c *Client) handshake(ctx context.Context) error {
	initCtx, cancel := context.WithTimeout(ctx, InitTimeout)
	defer cancel()
	_, err := c.conn.Call(initCtx, "initialize", map[string]any{
		"clientInfo": map[string]string{
			"name":    ClientInfo,
			"title":   "Codex Web Lite",
			"version": Version,
		},
		"capabilities": map[string]any{"experimentalApi": true},
	})
	if err != nil {
		return fmt.Errorf("session: initialize failed: %w", err)
	}
	if err := c.conn.Notify("initialized", map[string]any{}); err != nil {
		return fmt.Errorf("session: initialized notification: %w", err)
	}
	return nil
}

// StartThread creates a native thread and records its id.
func (c *Client) StartThread(ctx context.Context, ts ThreadStart) (string, error) {
	params := map[string]any{
		"model":          ts.Model,
		"cwd":            ts.Cwd,
		"approvalPolicy": ts.ApprovalPolicy,
		"sandbox":        ts.Sandbox,
		"serviceName":    ClientInfo,
	}
	raw, err := c.conn.Call(ctx, "thread/start", params)
	if err != nil {
		return "", fmt.Errorf("session: thread/start: %w", err)
	}
	var out struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Thread.ID == "" {
		return "", errors.New("session: thread/start returned no thread id")
	}
	c.threadID = out.Thread.ID
	return c.threadID, nil
}

// ResumeThread reopens a stored thread. excludeTurns keeps the response small
// for paginated threads.
func (c *Client) ResumeThread(ctx context.Context, threadID string) error {
	_, err := c.conn.Call(ctx, "thread/resume", map[string]any{
		"threadId":     threadID,
		"excludeTurns": true,
	})
	if err != nil {
		return fmt.Errorf("session: thread/resume: %w", err)
	}
	c.threadID = threadID
	return nil
}

// ThreadID is the active native thread id.
func (c *Client) ThreadID() string { return c.threadID }

// StartTurn begins a turn and returns its event stream.
func (c *Client) StartTurn(ctx context.Context, text string, opts Options) (*Turn, error) {
	params := map[string]any{
		"threadId": c.threadID,
		"input":    []map[string]string{{"type": "text", "text": text}},
	}
	if opts.Model != "" {
		params["model"] = opts.Model
	}
	if opts.Effort != "" {
		params["effort"] = opts.Effort
	}
	if opts.Cwd != "" {
		params["cwd"] = opts.Cwd
	}
	// The stream is registered before the call: the server starts streaming the
	// instant it answers, so a stream attached afterwards loses first deltas.
	events := make(chan Event, 256)
	t := &Turn{Events: events, ch: events, done: make(chan struct{})}
	c.mu.Lock()
	c.out = events
	c.turn = t
	c.mu.Unlock()

	raw, err := c.conn.Call(ctx, "turn/start", params)
	if err != nil {
		c.finishTurn()
		return nil, fmt.Errorf("session: turn/start: %w", err)
	}
	var out struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Turn.ID == "" {
		c.finishTurn()
		return nil, errors.New("session: turn/start returned no turn id")
	}
	c.mu.Lock()
	c.turnID = out.Turn.ID
	t.ID = out.Turn.ID
	c.mu.Unlock()
	return t, nil
}

// Interrupt asks Codex to stop the active turn. The turn still terminates with
// status "interrupted"; the caller waits for that.
func (c *Client) Interrupt(ctx context.Context, turnID string) error {
	_, err := c.conn.Call(ctx, "turn/interrupt", map[string]any{
		"threadId": c.threadID,
		"turnId":   turnID,
	})
	if err != nil {
		return fmt.Errorf("session: turn/interrupt: %w", err)
	}
	return nil
}

// Models lists the model catalog the app-server offers.
func (c *Client) Models(ctx context.Context) ([]Model, error) {
	raw, err := c.conn.Call(ctx, "model/list", map[string]any{})
	if err != nil {
		return nil, fmt.Errorf("session: model/list: %w", err)
	}
	var out struct {
		Data   []Model `json:"data"`
		Models []Model `json:"models"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("session: parse model/list: %w", err)
	}
	if len(out.Data) > 0 {
		return out.Data, nil
	}
	return out.Models, nil
}

// RateLimits reads native ChatGPT rate-limit state, if the account provides it.
func (c *Client) RateLimits(ctx context.Context) (json.RawMessage, error) {
	return c.conn.Call(ctx, "account/rateLimits/read", map[string]any{})
}

// Account reads native account state (auth mode, plan).
func (c *Client) Account(ctx context.Context) (json.RawMessage, error) {
	return c.conn.Call(ctx, "account/read", map[string]any{"refreshToken": false})
}

// Close stops the child process and fails pending calls.
func (c *Client) Close() error {
	c.conn.Close()
	return c.proc.Stop(StopGrace)
}

// StderrTail exposes the child's last diagnostic lines.
func (c *Client) StderrTail() string { return c.proc.StderrTail() }

// notifyWarning surfaces a client-side protocol remark to the active turn.
func (c *Client) notifyWarning(text string) {
	c.mu.Lock()
	out := c.out
	turn := c.turn
	c.mu.Unlock()
	e := Event{Kind: EventWarning, Text: text}
	if turn != nil {
		turn.sendMu.Lock()
		if !turn.closed {
			select {
			case turn.ch <- e:
				turn.sendMu.Unlock()
				return
			default:
			}
		}
		turn.sendMu.Unlock()
	}
	if out != nil {
		select {
		case out <- e:
		default:
		}
	}
}

// ---- rpc.Handler ----

// Notify routes notifications to the active turn's event stream.
func (c *Client) Notify(method string, params json.RawMessage) {
	c.mu.Lock()
	out := c.out
	turn := c.turn
	c.mu.Unlock()
	// Prefer the turn's concrete channel even after its reader-facing view was
	// cleared, so late warnings still reach the consumer.
	send := func(ch chan Event, e Event) bool {
		if turn != nil && ch == turn.ch {
			turn.sendMu.Lock()
			defer turn.sendMu.Unlock()
			if turn.closed {
				return false
			}
			select {
			case ch <- e:
				return true
			default:
				return false
			}
		}
		select {
		case ch <- e:
			return true
		default:
			return false
		}
	}
	emit := func(e Event) {
		if turn != nil && send(turn.ch, e) {
			return
		}
		if out != nil {
			send(out, e)
		}
	}
	switch method {
	case "item/agentMessage/delta":
		var p struct {
			ThreadID string `json:"threadId"`
			Delta    string `json:"delta"`
		}
		if json.Unmarshal(params, &p) == nil {
			emit(Event{Kind: EventText, Text: p.Delta})
		}
	case "item/reasoning/summaryTextDelta":
		var p struct {
			Delta string `json:"delta"`
		}
		if json.Unmarshal(params, &p) == nil && p.Delta != "" {
			emit(Event{Kind: EventReasoning, Text: p.Delta})
		}
		// Raw reasoning text is never displayed: only exposed summaries.
	case "item/commandExecution/outputDelta":
		var p struct {
			Delta string `json:"delta"`
		}
		if json.Unmarshal(params, &p) == nil {
			emit(Event{Kind: EventOutput, Text: p.Delta})
		}
	case "item/started", "item/completed":
		var p struct {
			ThreadID string          `json:"threadId"`
			TurnID   string          `json:"turnId"`
			Item     json.RawMessage `json:"item"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}
		it := decodeItem(p.Item)
		kind := EventItemStarted
		if method == "item/completed" {
			kind = EventItemDone
		}
		emit(Event{Kind: kind, Item: it})
	case "turn/completed":
		var p struct {
			ThreadID string `json:"threadId"`
			Turn     struct {
				ID     string `json:"id"`
				Status string `json:"status"`
				Error  *struct {
					Message string `json:"message"`
				} `json:"error"`
			} `json:"turn"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}
		e := Event{Kind: EventTurnDone, Status: p.Turn.Status}
		if p.Turn.Error != nil {
			e.TurnErr = p.Turn.Error.Message
		}
		emit(e)
		c.finishTurn()
	case "error":
		var p struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
			WillRetry bool `json:"willRetry"`
		}
		if json.Unmarshal(params, &p) == nil {
			if p.WillRetry {
				emit(Event{Kind: EventServerError, Text: p.Error.Message})
			} else {
				c.mu.Lock()
				c.lastErr = p.Error.Message
				c.mu.Unlock()
				emit(Event{Kind: EventServerError, Text: p.Error.Message})
			}
		}
	case "turn/diff/updated", "turn/plan/updated", "thread/tokenUsage/updated",
		"thread/started", "thread/status/changed", "account/updated",
		"serverRequest/resolved", "model/rerouted", "model/verification",
		"model/safetyBuffering/updated", "hook/started", "hook/completed":
		// Known and intentionally not rendered; items are the source of truth.
	case "cwl/closed":
		// The child died or the pipe broke. End the active turn as failed so no
		// caller mistakes a dead transport for a completed turn.
		var reason string
		_ = json.Unmarshal(params, &reason)
		emit(Event{Kind: EventTurnDone, Status: "failed", TurnErr: "app-server connection lost: " + reason})
		c.finishTurn()
	default:
		emit(Event{Kind: EventWarning, Text: "unhandled notification: " + method})
	}
}

// finishTurn closes the active turn's stream exactly once.
func (c *Client) finishTurn() {
	c.mu.Lock()
	out := c.out
	t := c.turn
	c.out = nil
	c.turn = nil
	c.mu.Unlock()
	if t == nil {
		if out != nil {
			close(out)
		}
		return
	}
	t.sendMu.Lock()
	if t.closed {
		t.sendMu.Unlock()
		return
	}
	t.closed = true
	close(t.ch)
	t.sendMu.Unlock()
	close(t.done)
}

// Request answers server-initiated requests. Unknown kinds are refused, which
// keeps the default fail-closed.
func (c *Client) Request(msg rpc.Message, reply func(any, *rpc.Error)) {
	switch msg.Method {
	case "item/commandExecution/requestApproval":
		var req CommandApproval
		if err := json.Unmarshal(msg.Params, &req); err != nil {
			reply(nil, &rpc.Error{Code: -32602, Message: "bad approval params"})
			return
		}
		decision := "decline"
		if c.approx != nil {
			decision = c.approx.ApproveCommand(context.Background(), req)
		}
		reply(map[string]string{"decision": decision}, nil)
	case "item/fileChange/requestApproval":
		var req FileChangeApproval
		if err := json.Unmarshal(msg.Params, &req); err != nil {
			reply(nil, &rpc.Error{Code: -32602, Message: "bad approval params"})
			return
		}
		decision := "decline"
		if c.approx != nil {
			decision = c.approx.ApproveFileChange(context.Background(), req)
		}
		reply(map[string]string{"decision": decision}, nil)
	case "item/tool/requestUserInput":
		var req UserInputRequest
		if err := json.Unmarshal(msg.Params, &req); err != nil {
			reply(nil, &rpc.Error{Code: -32602, Message: "bad user-input params"})
			return
		}
		if c.approx == nil {
			reply(map[string]any{"answers": map[string]any{}}, nil)
			return
		}
		answers, err := c.approx.RequestUserInput(context.Background(), req)
		if err != nil {
			reply(nil, &rpc.Error{Code: -32000, Message: err.Error()})
			return
		}
		out := make(map[string]any, len(answers))
		for id, vals := range answers {
			out[id] = map[string]any{"answers": vals}
		}
		reply(map[string]any{"answers": out}, nil)
	case "account/chatgptAuthTokens/refresh":
		var req struct {
			PreviousAccountID string `json:"previousAccountId"`
		}
		_ = json.Unmarshal(msg.Params, &req)
		if c.tokens == nil {
			reply(nil, &rpc.Error{Code: -32000, Message: "no token refresher configured"})
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), RefreshLimit)
		defer cancel()
		access, accountID, planType, err := c.tokens.RefreshTokens(ctx, req.PreviousAccountID)
		if err != nil {
			reply(nil, &rpc.Error{Code: -32000, Message: err.Error()})
			return
		}
		reply(map[string]any{
			"accessToken":      access,
			"chatgptAccountId": accountID,
			"chatgptPlanType":  planType,
		}, nil)
	default:
		// Refused requests are surfaced, never silently dropped: the operator
		// needs to know the server asked for something this client will not do.
		c.notifyWarning("refused server request: " + msg.Method)
		reply(nil, &rpc.Error{Code: -32601, Message: "unsupported server request: " + msg.Method})
	}
}

// decodeItem extracts the displayable subset of a ThreadItem union.
func decodeItem(raw json.RawMessage) Item {
	var head struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &head) != nil {
		return Item{Type: "unknown"}
	}
	it := Item{ID: head.ID, Type: head.Type}
	switch head.Type {
	case "agentMessage":
		var p struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(raw, &p)
		it.Text = p.Text
	case "reasoning":
		var p struct {
			Summary []struct {
				Text string `json:"text"`
			} `json:"summary"`
		}
		_ = json.Unmarshal(raw, &p)
		for _, s := range p.Summary {
			it.Text += s.Text
		}
	case "commandExecution":
		var p struct {
			Command          string `json:"command"`
			Cwd              string `json:"cwd"`
			Status           string `json:"status"`
			AggregatedOutput string `json:"aggregatedOutput"`
			ExitCode         *int   `json:"exitCode"`
		}
		_ = json.Unmarshal(raw, &p)
		it.Command, it.Cwd, it.Status, it.Output, it.Exit = p.Command, p.Cwd, p.Status, p.AggregatedOutput, p.ExitCode
	case "fileChange":
		var p struct {
			Status  string       `json:"status"`
			Changes []FileChange `json:"changes"`
		}
		_ = json.Unmarshal(raw, &p)
		it.Status, it.Changes = p.Status, p.Changes
	case "mcpToolCall", "dynamicToolCall":
		var p struct {
			Server string `json:"server"`
			Tool   string `json:"tool"`
			Status string `json:"status"`
		}
		_ = json.Unmarshal(raw, &p)
		it.Server, it.Tool, it.Status = p.Server, p.Tool, p.Status
	case "webSearch":
		var p struct {
			Query string `json:"query"`
		}
		_ = json.Unmarshal(raw, &p)
		it.Text = p.Query
	case "plan":
		var p struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(raw, &p)
		it.Text = p.Text
	case "collabAgentToolCall":
		var p struct {
			Tool           string `json:"tool"`
			Status         string `json:"status"`
			ReceiverThread string `json:"receiverThreadId"`
		}
		_ = json.Unmarshal(raw, &p)
		it.Tool, it.Status, it.Text = p.Tool, p.Status, p.ReceiverThread
	case "contextCompaction", "enteredReviewMode", "exitedReviewMode":
		// Rendered by type alone.
	}
	return it
}

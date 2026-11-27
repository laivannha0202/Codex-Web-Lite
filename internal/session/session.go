// Package session drives one native Codex thread through the app-server RPC,
// routing approvals and streaming events to the terminal.
package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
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

// turnQueue is how many events a turn may buffer before a slow consumer applies
// backpressure. Critical events wait for room; optional ones are dropped.
const turnQueue = 256

// ErrTurnActive is returned when a turn is started while one is still running.
var ErrTurnActive = errors.New("session: a turn is already in progress")

// Approver answers native approval requests. Implementations must return a
// decision for every request; unknown kinds are denied by the caller. ctx is
// cancelled when the owning connection closes, so a blocked prompt can unblock.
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
	Kind       string          `json:"kind"`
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

// chunk is one queued delivery. end marks the single terminal delivery.
type chunk struct {
	ev  Event
	end bool
}

// Turn is one in-flight turn with its event stream. The stream is closed by
// exactly one owner (the turn's forwarder) after the terminal event, so a
// consumer can simply range over Events.
type Turn struct {
	ID     string
	Events <-chan Event

	q    chan chunk // producer queue; never closed
	quit chan struct{}
	done chan struct{}
	idc  chan struct{} // closed once the native turn id is known

	finished  bool
	quitOnce  sync.Once
	dropped   int32
	status    string
	turnErr   string
	finishMu  sync.Mutex
	delivered int32
}

// Wait blocks until the turn reaches a terminal state or ctx expires.
func (t *Turn) Wait(ctx context.Context) {
	select {
	case <-t.done:
	case <-ctx.Done():
	}
}

// Done closes when the turn's stream is final.
func (t *Turn) Done() <-chan struct{} { return t.done }

// Started reports whether the native turn id is known yet.
func (t *Turn) Started() bool { return t.ID != "" }

func newTurn() *Turn {
	t := &Turn{
		q:    make(chan chunk, turnQueue),
		quit: make(chan struct{}),
		done: make(chan struct{}),
		idc:  make(chan struct{}),
	}
	out := make(chan Event, turnQueue)
	t.Events = out
	go t.forward(out)
	return t
}

// forward is the only goroutine that closes Events and Done. It reads the
// producer queue in order, so the consumer sees queue order and the terminal
// event last. quit means "no consumer is left" and only then are sends shed.
func (t *Turn) forward(out chan<- Event) {
	defer close(t.done)
	defer close(out)
	abandoned := false
	for {
		if abandoned {
			select {
			case ch := <-t.q:
				select {
				case out <- ch.ev:
				default:
				}
				if ch.end {
					return
				}
				continue
			default:
				return
			}
		}
		select {
		case ch := <-t.q:
			if ch.end {
				out <- ch.ev
				return
			}
			select {
			case out <- ch.ev:
			case <-t.quit:
				abandoned = true
			}
		case <-t.quit:
			abandoned = true
		}
	}
}

// push delivers a critical event, waiting for room until the turn is abandoned.
// Every call either queues the event or reports the turn is gone; nothing is
// silently lost while the turn is alive.
func (t *Turn) push(ev Event) bool {
	select {
	case t.q <- chunk{ev: ev}:
		return true
	case <-t.quit:
		return false
	}
}

// offer delivers an optional progress event, dropping it under backpressure.
func (t *Turn) offer(ev Event) {
	select {
	case t.q <- chunk{ev: ev}:
	case <-t.quit:
	default:
		atomic.AddInt32(&t.dropped, 1)
	}
}

// abandon stops the turn without a terminal event; used only when the turn was
// never handed to a consumer.
func (t *Turn) abandon() {
	t.finishMu.Lock()
	defer t.finishMu.Unlock()
	t.quitOnce.Do(func() { close(t.quit) })
}

// Client is one owned app-server process plus its RPC connection.
type Client struct {
	proc   *codex.Process
	conn   *rpc.Conn
	approx Approver
	tokens TokenRefresher

	mu       sync.Mutex
	threadID string
	active   *Turn
	arg      *Turn // turn started, native id not yet known
	turns    map[string]*Turn
	closed   bool
	lastErr  string

	closeOnce sync.Once
	closeErr  error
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
	c := &Client{proc: proc, approx: approx, tokens: tokens, turns: make(map[string]*Turn)}
	c.conn = rpc.NewConn(proc.Reader(), proc.Writer(), c)
	// turn/start's response carries this turn's native id. Binding it here, on
	// the reader, means the very next notification is routed by an exact id
	// instead of being guessed at from an unknown one.
	c.conn.SetResponseHook(c.bindStartResponse)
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
	c.mu.Lock()
	c.threadID = out.Thread.ID
	c.mu.Unlock()
	return out.Thread.ID, nil
}

// ResumeThread reopens a stored thread. excludeTurns keeps the response small
// for paginated threads.
func (c *Client) ResumeThread(ctx context.Context, threadID string) error {
	_, err := c.conn.Call(ctx, "thread/resume", map[string]any{"threadId": threadID, "excludeTurns": true})
	if err != nil {
		return fmt.Errorf("session: thread/resume: %w", err)
	}
	c.mu.Lock()
	c.threadID = threadID
	c.mu.Unlock()
	return nil
}

// ThreadID is the active native thread id.
func (c *Client) ThreadID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.threadID
}

// StartTurn begins a turn and returns its event stream. Only one turn may run at
// a time; a second call is refused rather than overwriting the active turn.
func (c *Client) StartTurn(ctx context.Context, text string, opts Options) (*Turn, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, rpc.ErrClosed
	}
	if c.active != nil {
		c.mu.Unlock()
		return nil, ErrTurnActive
	}
	t := newTurn()
	c.active, c.arg = t, t
	threadID := c.threadID
	c.mu.Unlock()

	params := map[string]any{
		"threadId": threadID,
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
	raw, err := c.conn.Call(ctx, "turn/start", params)
	if err != nil {
		t.abandon()
		c.mu.Lock()
		if c.active == t {
			c.active = nil
		}
		if c.arg == t {
			c.arg = nil
		}
		c.mu.Unlock()
		return nil, fmt.Errorf("session: turn/start: %w", err)
	}
	var out struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Turn.ID == "" {
		c.finish(t, "failed", "turn/start returned no turn id")
		return nil, errors.New("session: turn/start returned no turn id")
	}
	c.mu.Lock()
	if t.ID == "" {
		t.ID = out.Turn.ID
		t.markID()
		if c.turns[t.ID] == nil {
			c.turns[t.ID] = t
		}
	}
	if c.arg == t {
		c.arg = nil
	}
	c.mu.Unlock()
	return t, nil
}

// Interrupt asks Codex to stop a turn. The turn still terminates with status
// "interrupted"; the caller waits for that authoritative status.
func (c *Client) Interrupt(ctx context.Context, turnID string) error {
	c.mu.Lock()
	threadID := c.threadID
	if turnID == "" && c.active != nil {
		turnID = c.active.ID
	}
	c.mu.Unlock()
	if turnID == "" {
		return errors.New("session: turn/interrupt: no turn in progress")
	}
	_, err := c.conn.Call(ctx, "turn/interrupt", map[string]any{
		"threadId": threadID,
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

// Close stops the child process and fails pending calls. It is idempotent.
func (c *Client) Close() error {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		turns := make([]*Turn, 0, len(c.turns)+1)
		if c.active != nil {
			turns = append(turns, c.active)
		}
		for _, t := range c.turns {
			if t != c.active {
				turns = append(turns, t)
			}
		}
		c.closed = true
		c.mu.Unlock()

		c.conn.Close()
		for _, t := range turns {
			t.finishMu.Lock()
			t.signalEnd("interrupted", "client closed")
			t.finishMu.Unlock()
		}
		c.closeErr = c.proc.Stop(StopGrace)
	})
	return c.closeErr
}

// StderrTail exposes the child's last diagnostic lines.
func (c *Client) StderrTail() string { return c.proc.StderrTail() }

// notifyWarning surfaces a client-side protocol remark to the active turn.
func (c *Client) notifyWarning(text string) {
	c.mu.Lock()
	t := c.active
	c.mu.Unlock()
	if t != nil {
		t.offer(Event{Kind: EventWarning, Text: text})
	}
}

// bindStartResponse records the native turn id as soon as the turn/start
// response is decoded. It runs on the reader goroutine and takes only the
// client lock, which no caller holds while waiting for a response.
func (c *Client) bindStartResponse(res json.RawMessage) {
	var out struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if json.Unmarshal(res, &out) != nil || out.Turn.ID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.arg == nil || c.arg.ID != "" {
		return
	}
	c.arg.ID = out.Turn.ID
	c.arg.markID()
	if c.turns[out.Turn.ID] == nil {
		c.turns[out.Turn.ID] = c.arg
	}
}

// ---- turn routing ----

// turnFor resolves the turn a notification belongs to. Exact thread and turn
// ids win; a notification that arrives before the turn/start response is bound
// to the one turn still awaiting its id; anything else is stale and dropped.
func (c *Client) turnFor(threadID, turnID string) *Turn {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.threadID != "" && threadID != "" && threadID != c.threadID {
		return nil
	}
	if turnID != "" {
		if t, ok := c.turns[turnID]; ok {
			return t
		}
		// A delta can beat the turn/start response, so an unknown id is adopted
		// only by the one turn still awaiting one. Notifications for turns that
		// were already answered carry a foreign id and stay stale here.
		if c.arg != nil && c.arg.ID == "" {
			c.arg.ID = turnID
			c.arg.markID()
			c.turns[turnID] = c.arg
			c.arg = nil
			return c.turns[turnID]
		}
		return nil
	}
	if c.arg != nil {
		return c.arg
	}
	return c.active
}

// finish ends a turn exactly once and delivers its terminal event.
func (c *Client) finish(t *Turn, status, errText string) bool {
	if t == nil {
		return false
	}
	c.mu.Lock()
	if c.active == t {
		c.active = nil
	}
	if c.arg == t {
		c.arg = nil
	}
	if t.ID != "" && c.turns[t.ID] == t {
		delete(c.turns, t.ID) // late notifications for this turn are stale
	}
	c.mu.Unlock()

	t.finishMu.Lock()
	defer t.finishMu.Unlock()
	t.signalEnd(status, errText)
	return true
}

// signalEnd queues the terminal event and closes the stream. Caller holds
// finishMu; a second call is a no-op.
func (t *Turn) signalEnd(status, errText string) {
	if t.finished {
		return
	}
	t.finished = true
	t.status, t.turnErr = status, errText
	if n := atomic.LoadInt32(&t.dropped); n > 0 {
		t.push(Event{Kind: EventWarning, Text: fmt.Sprintf("%d progress event(s) dropped: consumer too slow", n)})
	}
	// The producer queue is never closed, so this send cannot panic. Room is
	// guaranteed: the forwarder empties the queue as fast as the consumer reads.
	select {
	case t.q <- chunk{ev: Event{Kind: EventTurnDone, Status: status, TurnErr: errText}, end: true}:
	case <-t.done:
		// The stream is already closed; nothing left to deliver to.
	}
}

// Status reports the terminal status; empty while the turn is running.
func (t *Turn) Status() string {
	t.finishMu.Lock()
	defer t.finishMu.Unlock()
	return t.status
}

// ---- rpc.Handler ----

// Notify routes notifications to their turn's event stream. Assistant text,
// command output, item and terminal events are never dropped; reasoning and
// warnings are optional and shed under backpressure.
func (c *Client) Notify(method string, params json.RawMessage) {
	switch method {
	case "item/agentMessage/delta":
		var p struct {
			ThreadID string `json:"threadId"`
			TurnID   string `json:"turnId"`
			Delta    string `json:"delta"`
		}
		if json.Unmarshal(params, &p) != nil || p.Delta == "" {
			return
		}
		if t := c.turnFor(p.ThreadID, p.TurnID); t != nil {
			t.push(Event{Kind: EventText, Text: p.Delta})
		}
	case "item/reasoning/summaryTextDelta":
		var p struct {
			ThreadID string `json:"threadId"`
			TurnID   string `json:"turnId"`
			Delta    string `json:"delta"`
		}
		if json.Unmarshal(params, &p) != nil || p.Delta == "" {
			return
		}
		// Raw reasoning text is never displayed: only exposed summaries.
		if t := c.turnFor(p.ThreadID, p.TurnID); t != nil {
			t.offer(Event{Kind: EventReasoning, Text: p.Delta})
		}
	case "item/commandExecution/outputDelta":
		var p struct {
			ThreadID string `json:"threadId"`
			TurnID   string `json:"turnId"`
			Delta    string `json:"delta"`
		}
		if json.Unmarshal(params, &p) != nil || p.Delta == "" {
			return
		}
		if t := c.turnFor(p.ThreadID, p.TurnID); t != nil {
			t.push(Event{Kind: EventOutput, Text: p.Delta})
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
		if t := c.turnFor(p.ThreadID, p.TurnID); t != nil {
			t.push(Event{Kind: kind, Item: it})
		}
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
		if json.Unmarshal(params, &p) != nil || p.Turn.ID == "" {
			return
		}
		t := c.turnFor(p.ThreadID, p.Turn.ID)
		if t == nil {
			return // a turn this client does not own, or one already finished
		}
		status := p.Turn.Status
		if status == "" {
			status = "failed"
		}
		msg := ""
		if p.Turn.Error != nil {
			msg = p.Turn.Error.Message
		}
		c.finish(t, status, msg)
	case "error":
		var p struct {
			ThreadID string `json:"threadId"`
			TurnID   string `json:"turnId"`
			Error    struct {
				Message string `json:"message"`
			} `json:"error"`
			WillRetry bool `json:"willRetry"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}
		if t := c.turnFor(p.ThreadID, p.TurnID); t != nil {
			if !p.WillRetry {
				c.mu.Lock()
				c.lastErr = p.Error.Message
				c.mu.Unlock()
			}
			t.push(Event{Kind: EventServerError, Text: p.Error.Message})
		}
	case "turn/diff/updated", "turn/plan/updated", "thread/tokenUsage/updated",
		"thread/started", "thread/status/changed", "account/updated",
		"serverRequest/resolved", "model/rerouted", "model/verification",
		"model/safetyBuffering/updated", "hook/started", "hook/completed",
		"turn/started", "turn/moderationMetadata", "account/rateLimits/updated":
		// Known and intentionally not rendered; items are the source of truth.
	case "cwl/parseError":
		var text string
		_ = json.Unmarshal(params, &text)
		c.notifyWarning("unparsable frame from app-server: " + text)
	case "cwl/closed":
		// The child died or the pipe broke. End every live turn as failed so no
		// caller mistakes a dead transport for a completed turn.
		var reason string
		_ = json.Unmarshal(params, &reason)
		c.mu.Lock()
		turns := make([]*Turn, 0, len(c.turns)+1)
		if c.active != nil {
			turns = append(turns, c.active)
		}
		for _, t := range c.turns {
			if t != c.active {
				turns = append(turns, t)
			}
		}
		c.mu.Unlock()
		for _, t := range turns {
			c.finish(t, "failed", "app-server connection lost: "+reason)
		}
	default:
		c.notifyWarning("unhandled notification: " + method)
	}
}

// Request answers server-initiated requests. Unknown kinds are refused, which
// keeps the default fail-closed. It runs on an rpc worker, never the reader.
func (c *Client) Request(ctx context.Context, msg rpc.Message, reply func(any, *rpc.Error)) {
	switch msg.Method {
	case "item/commandExecution/requestApproval":
		var req CommandApproval
		if err := json.Unmarshal(msg.Params, &req); err != nil {
			reply(nil, &rpc.Error{Code: -32602, Message: "bad approval params"})
			return
		}
		decision := "decline"
		if c.approx != nil {
			decision = c.approx.ApproveCommand(ctx, req)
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
			decision = c.approx.ApproveFileChange(ctx, req)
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
		answers, err := c.approx.RequestUserInput(ctx, req)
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
		ctx, cancel := context.WithTimeout(ctx, RefreshLimit)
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

// TurnID is the native turn id, or "" while the turn/start response is pending.
func (t *Turn) TurnID() string {
	if t == nil {
		return ""
	}
	return t.ID
}

// markID releases WaitID waiters. The id is written under the client lock, and
// this channel carries that write to the interrupt path without polling.
func (t *Turn) markID() {
	select {
	case <-t.idc:
	default:
		close(t.idc)
	}
}

// WaitID waits until the native turn id is known. ok is false on timeout or when
// the turn already ended, so an interrupt is never sent blind.
func (t *Turn) WaitID(ctx context.Context, limit time.Duration) (string, bool) {
	if t == nil {
		return "", false
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	for {
		select {
		case <-t.idc:
			return t.ID, t.ID != ""
		case <-t.done:
			return t.ID, t.ID != ""
		case <-ctx.Done():
			return "", false
		case <-timer.C:
			return "", false
		}
	}
}

// ForceEnd delivers a terminal status when the native server never confirms
// one (for example a wedged interrupt). It is the last line of defence before a
// forced shutdown, and it reports whether it ended the turn.
func (c *Client) ForceEnd(t *Turn, status, reason string) bool {
	return c.finish(t, status, reason)
}

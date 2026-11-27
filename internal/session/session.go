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

// Turn stream bounds. A critical event is queued or the turn fails loudly; the
// bound is in events and in bytes, because one tool-output delta can be as
// large as a thousand text deltas.
//
// PushTimeout is the maximum one critical event may wait for queue room before
// the turn is declared stalled. It also bounds the protocol reader, which is the
// only thing that could otherwise hold it forever.
var PushTimeout = 20 * time.Second

// FinalGrace is how long a turn that lost its consumer keeps the outcome
// (notice plus terminal status) available before the stream is closed for good.
const FinalGrace = 30 * time.Second

const (
	turnQueueEvents = 256
	turnQueueBytes  = 1 << 20
)

// Pre-response staging bounds. Events that arrive before turn/start answers
// carry a turn id this client has not been told to own, so they are held per
// exact identity until the matching response confirms it.
const (
	stageMaxTurns   = 8
	stageMaxBytes   = 2 << 20 // one turn
	stageTotalBytes = 8 << 20 // all staged turns
	stageTTL        = 60 * time.Second
	stageEvictedCap = 64
)

// ErrTurnActive is returned when a turn is started while one is still running.
var ErrTurnActive = errors.New("session: a turn is already in progress")

// ErrPoisoned means the native side had to be force-terminated: the connection
// can no longer be trusted to run a turn, and every further request fails until
// a new client is opened.
var ErrPoisoned = errors.New("session: native app-server was force-terminated; reopen the session")

// Approver answers native approval requests. Implementations must return a
// decision for every request; unknown kinds are denied by the caller. ctx is
// cancelled when the owning turn ends or the connection closes, so a blocked
// prompt can unblock.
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

// eventBytes is the queued cost of one event. It bounds what a turn can pin in
// memory: a command-output delta is routinely kilobytes, a text delta a few
// hundred bytes.
func eventBytes(ev Event) int {
	n := 96 + len(ev.Text) + len(ev.Status) + len(ev.TurnErr)
	n += len(ev.Item.Text) + len(ev.Item.Command) + len(ev.Item.Output) +
		len(ev.Item.Cwd) + len(ev.Item.Server) + len(ev.Item.Tool) + len(ev.Item.Status) + len(ev.Item.Type)
	for _, c := range ev.Item.Changes {
		n += len(c.Path) + len(c.Kind) + len(c.Diff)
	}
	return n
}

// chunk is one queued delivery. end marks the single terminal delivery, and warn
// carries a notice that must precede it even when the queue was full.
type chunk struct {
	ev   Event
	end  bool
	warn string
	n    int
}

// Turn is one in-flight turn with its event stream. The stream is closed by
// exactly one owner (the turn's forwarder) after the terminal event, so a
// consumer can simply range over Events.
type Turn struct {
	ID     string // written once by setID, read through turnID
	Events <-chan Event

	q    chan chunk // producer queue; never closed
	room chan struct{}
	quit chan struct{}
	done chan struct{}
	idc  chan struct{} // closed once the native turn id is known
	ctx  context.Context
	stop context.CancelFunc

	qmu       sync.Mutex // guards qbytes
	qbytes    int
	idMu      sync.RWMutex // guards ID
	finished  bool
	quitOnce  sync.Once
	dropped   int32
	status    string
	turnErr   string
	overflow  string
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
func (t *Turn) Started() bool { return t.turnID() != "" }

// setID records the confirmed native turn id once and releases WaitID.
func (t *Turn) setID(id string) {
	t.idMu.Lock()
	t.ID = id
	t.idMu.Unlock()
	t.markID()
}

// turnID reads the native turn id.
func (t *Turn) turnID() string {
	t.idMu.RLock()
	defer t.idMu.RUnlock()
	return t.ID
}

func newTurn() *Turn {
	ctx, stop := context.WithCancel(context.Background())
	t := &Turn{
		q:    make(chan chunk, turnQueueEvents),
		room: make(chan struct{}, 1),
		quit: make(chan struct{}),
		done: make(chan struct{}),
		idc:  make(chan struct{}),
		ctx:  ctx,
		stop: stop,
	}
	out := make(chan Event, 64)
	t.Events = out
	go t.forward(out)
	return t
}

// forward is the only goroutine that closes Events and Done. It reads the
// producer queue in order, so the consumer sees queue order and the terminal
// event last. quit means "no consumer is left" and only then are sends shed; the
// recorded terminal status is still offered once so a consumer that is reading
// learns the authoritative outcome.
func (t *Turn) forward(out chan<- Event) {
	defer close(t.done)
	defer close(out)
	abandoned := false
	for {
		if abandoned {
			// No consumer was reading when the turn ended, so the queued text
			// is truncated rather than replayed: the turn failed and says so.
			// The notice and the authoritative status still get a bounded
			// window, so a consumer that resumes learns the outcome.
			for {
				select {
				case ch := <-t.q:
					t.free(ch.n)
					if ch.end {
						goto final
					}
				default:
					goto final
				}
			}
		final:
			grace := time.After(FinalGrace)
			if ev, ok := t.terminalEvent(); ok {
				select {
				case out <- Event{Kind: EventWarning, Text: ev.Text}:
				case <-grace:
					return
				}
				select {
				case out <- Event{Kind: EventTurnDone, Status: ev.Status, TurnErr: ev.TurnErr}:
				case <-grace:
				}
			}
			return
		}
		select {
		case ch := <-t.q:
			t.free(ch.n)
			if ch.warn != "" {
				select {
				case out <- Event{Kind: EventWarning, Text: ch.warn}:
				case <-t.quit:
					abandoned = true
					continue
				}
			}
			select {
			case out <- ch.ev:
			case <-t.quit:
				abandoned = true
				continue
			}
			if ch.end {
				return
			}
			t.wake()
		case <-t.quit:
			abandoned = true
		}
	}
}

// terminalEvent reports the recorded terminal status once, for an abandoned
// stream whose terminal chunk could not be delivered inline. Text carries the
// drop notice, which a reading consumer still deserves.
func (t *Turn) terminalEvent() (Event, bool) {
	t.finishMu.Lock()
	defer t.finishMu.Unlock()
	if !t.finished || atomic.LoadInt32(&t.delivered) > 0 {
		return Event{}, false
	}
	atomic.AddInt32(&t.delivered, 1)
	return Event{Kind: EventTurnDone, Status: t.status, TurnErr: t.turnErr, Text: t.notice()}, true
}

// free returns reserved bytes to the turn's budget and wakes one waiter.
func (t *Turn) free(n int) {
	if n == 0 {
		return
	}
	t.qmu.Lock()
	t.qbytes -= n
	t.qmu.Unlock()
	t.wake()
}

// wake signals that room may have appeared. A single token is enough: every
// blocked sender re-checks its own need.
func (t *Turn) wake() {
	select {
	case t.room <- struct{}{}:
	default:
	}
}

// gone reports that no consumer is left.
func (t *Turn) gone() bool {
	select {
	case <-t.quit:
		return true
	default:
		return false
	}
}

// push delivers a critical event: assistant text, command output, items and the
// terminal event are never dropped while the turn is alive. It waits for room
// for at most PushTimeout; a longer wait means the consumer stalled, which the
// caller turns into an explicit failure instead of a silent loss.
func (t *Turn) push(ev Event) bool {
	ch := chunk{ev: ev, n: eventBytes(ev)}
	deadline := time.NewTimer(PushTimeout)
	defer deadline.Stop()
	for {
		t.qmu.Lock()
		room := len(t.q) < cap(t.q) && t.qbytes+ch.n <= turnQueueBytes
		if room {
			t.qbytes += ch.n
		}
		t.qmu.Unlock()
		if room {
			select {
			case t.q <- ch:
				return true
			case <-t.quit:
				t.free(ch.n)
				return false
			}
		}
		select {
		case <-t.quit:
			return false
		case <-t.room:
		case <-deadline.C:
			return false
		}
	}
}

// offer delivers an optional progress event, dropping it under backpressure. It
// shares the byte budget, so progress can never crowd out assistant text.
func (t *Turn) offer(ev Event) {
	n := eventBytes(ev)
	t.qmu.Lock()
	room := len(t.q) < cap(t.q) && t.qbytes+n <= turnQueueBytes
	if room {
		t.qbytes += n
	}
	t.qmu.Unlock()
	if !room {
		atomic.AddInt32(&t.dropped, 1)
		return
	}
	select {
	case t.q <- chunk{ev: ev, n: n}:
	case <-t.quit:
		t.free(n)
	default:
		t.free(n)
		atomic.AddInt32(&t.dropped, 1)
	}
}

// abandon stops the turn without a terminal event; used when the turn was never
// handed to a consumer, or when a forced shutdown must not wait for one.
func (t *Turn) abandon() { t.quitOnce.Do(func() { close(t.quit) }) }

// isFinished reports whether a terminal status is already recorded.
func (t *Turn) isFinished() bool {
	t.finishMu.Lock()
	defer t.finishMu.Unlock()
	return t.finished
}

// markOverloaded reports the first overload only, so one stalled turn produces
// one failure.
func (t *Turn) markOverloaded(reason string) bool {
	t.finishMu.Lock()
	defer t.finishMu.Unlock()
	if t.overflow != "" {
		return false
	}
	t.overflow = reason
	return true
}

// scoped derives a context cancelled when the turn ends or parent is done. The
// returned func must be called to stop watching parent.
func (t *Turn) scoped(parent context.Context) (context.Context, func()) {
	stop := context.AfterFunc(parent, t.stop)
	return t.ctx, func() { stop() }
}

// stagedEvent is one pre-response event with its delivery class.
type stagedEvent struct {
	ev       Event
	critical bool
	end      bool
}

// stagedEntry is every pre-response event seen for one exact thread and turn
// identity, held until the turn/start response confirms that identity.
type stagedEntry struct {
	thread   string
	turn     string
	at       time.Time
	bytes    int
	overflow bool
	evs      []stagedEvent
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
	poisoned bool
	lastErr  string

	staged     map[string]*stagedEntry
	stageBytes int
	evicted    map[string]time.Time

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
	c := &Client{
		proc:    proc,
		approx:  approx,
		tokens:  tokens,
		turns:   make(map[string]*Turn),
		staged:  make(map[string]*stagedEntry),
		evicted: make(map[string]time.Time),
	}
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
	if c.poisoned {
		c.mu.Unlock()
		return nil, ErrPoisoned
	}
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
	// The hook is bound to this request on this connection for this method: it
	// sees this turn/start's own result and nothing else, so no foreign or
	// cancelled response can be mistaken for this turn's identity.
	raw, err := c.conn.CallOpt(ctx, "turn/start", params, rpc.WithResponseHook(func(res json.RawMessage) {
		c.confirmStart(t, threadID, res)
	}))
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
	c.confirmStart(t, threadID, raw)
	c.mu.Lock()
	if c.arg == t {
		c.arg = nil
	}
	id := t.turnID()
	c.mu.Unlock()
	if id == "" {
		c.finish(t, "failed", "turn/start returned no turn id")
		return nil, errors.New("session: turn/start returned no turn id")
	}
	return t, nil
}

// confirmStart binds the native turn id from this turn/start's response, then
// replays only the events staged under that exact thread and turn identity.
// Everything staged for other identities stays where it is and expires.
func (c *Client) confirmStart(t *Turn, threadID string, res json.RawMessage) {
	var out struct {
		ThreadID string `json:"threadId"`
		Turn     struct {
			ID       string `json:"id"`
			ThreadID string `json:"threadId"`
		} `json:"turn"`
	}
	if json.Unmarshal(res, &out) != nil || out.Turn.ID == "" {
		return
	}
	switch {
	case out.Turn.ThreadID != "":
		threadID = out.Turn.ThreadID
	case out.ThreadID != "":
		threadID = out.ThreadID
	}
	id := out.Turn.ID
	key := stageKey(threadID, id)

	c.mu.Lock()
	if c.arg != t || t.turnID() != "" {
		c.mu.Unlock()
		return
	}
	if c.threadID != "" && threadID != "" && threadID != c.threadID {
		c.mu.Unlock()
		c.finish(t, "failed", "turn/start answered for a different thread; refusing its events")
		return
	}
	t.setID(id)
	c.turns[id] = t
	c.arg = nil
	entry := c.staged[key]
	if entry != nil {
		delete(c.staged, key)
		c.stageBytes -= entry.bytes
	}
	_, evicted := c.evicted[key]
	delete(c.evicted, key)
	c.mu.Unlock()

	if evicted {
		c.finish(t, "failed", "pre-response events for this turn were dropped under load; turn outcome unknown")
		return
	}
	if entry == nil {
		return
	}
	if entry.thread != "" && c.ThreadID() != "" && entry.thread != c.ThreadID() {
		return // mismatched thread: rejected wholesale
	}
	for _, se := range entry.evs {
		if se.end {
			c.finish(t, se.ev.Status, se.ev.TurnErr)
			break
		}
		if se.critical {
			if !t.push(se.ev) && !t.gone() {
				c.overload(t)
				return
			}
			continue
		}
		t.offer(se.ev)
	}
	if entry.overflow && t.markOverloaded("pre-response stream overflowed") {
		c.finish(t, "failed", "pre-response stream overflowed: staged events were dropped")
	}
}

func stageKey(threadID, turnID string) string { return threadID + "\x00" + turnID }

// stage holds one event for an unconfirmed turn identity. Everything is bounded:
// expired entries are reaped, the oldest entry is evicted past stageMaxTurns,
// and a turn stops staging past its byte budget.
func (c *Client) stage(key, threadID, turnID string, se stagedEvent, size int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for k, v := range c.staged {
		if now.Sub(v.at) > stageTTL {
			delete(c.staged, k)
			c.stageBytes -= v.bytes
			if k == key {
				c.markEvicted(k)
			}
		}
	}
	e := c.staged[key]
	if e == nil {
		if len(c.staged) >= stageMaxTurns {
			oldKey, oldAt := "", time.Time{}
			for k, v := range c.staged {
				if oldKey == "" || v.at.Before(oldAt) {
					oldKey, oldAt = k, v.at
				}
			}
			if old := c.staged[oldKey]; old != nil {
				delete(c.staged, oldKey)
				c.stageBytes -= old.bytes
				c.markEvicted(oldKey)
			}
		}
		e = &stagedEntry{thread: threadID, turn: turnID, at: now}
		c.staged[key] = e
	}
	if e.overflow {
		return
	}
	if e.bytes+size > stageMaxBytes || c.stageBytes+size > stageTotalBytes {
		// Keep what was staged so order survives, and record that the turn must
		// be reported failed rather than silently missing its head.
		e.overflow = true
		return
	}
	e.evs = append(e.evs, se)
	e.bytes += size
	c.stageBytes += size
}

// markEvicted remembers that a turn's pre-response events were dropped, so its
// confirmation fails explicitly instead of running on a truncated stream.
func (c *Client) markEvicted(key string) {
	if len(c.evicted) >= stageEvictedCap {
		c.evicted = make(map[string]time.Time, stageEvictedCap)
	}
	c.evicted[key] = time.Now()
}

// Interrupt asks Codex to stop a turn. The turn still terminates with status
// "interrupted"; the caller waits for that authoritative status.
func (c *Client) Interrupt(ctx context.Context, turnID string) error {
	c.mu.Lock()
	if c.poisoned {
		c.mu.Unlock()
		return ErrPoisoned
	}
	threadID := c.threadID
	if turnID == "" && c.active != nil {
		turnID = c.active.turnID()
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

// Close stops the child process and fails pending calls. It is idempotent and
// bounded: no turn delivery may hold it open.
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
			// Release any consumer first, so the terminal delivery below can
			// never wait for room a stalled reader will not free.
			t.abandon()
			c.finish(t, "interrupted", "client closed")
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

// ---- turn routing ----

// route resolves the turn a notification belongs to. Only an exact thread and
// turn identity is authoritative; an identified turn still waiting for its
// turn/start response is staged under that identity, never adopted.
func (c *Client) route(threadID, turnID string) (*Turn, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if threadID == "" {
		threadID = c.threadID
	}
	if c.threadID != "" && threadID != "" && threadID != c.threadID {
		return nil, ""
	}
	if turnID != "" {
		if t, ok := c.turns[turnID]; ok {
			return t, ""
		}
		if c.arg != nil && c.arg.turnID() == "" {
			return nil, stageKey(threadID, turnID)
		}
		return nil, ""
	}
	if c.arg != nil {
		return c.arg, ""
	}
	return c.active, ""
}

// deliver queues one event on its owning turn, or stages it until ownership is
// confirmed. Nothing is adopted on faith and nothing is silently redirected.
func (c *Client) deliver(threadID, turnID string, ev Event, critical bool) {
	t, key := c.route(threadID, turnID)
	if key != "" {
		c.stage(key, threadID, turnID, stagedEvent{ev: ev, critical: critical}, eventBytes(ev))
		return
	}
	if t == nil {
		return // foreign thread, unknown or finished turn
	}
	c.enqueue(t, ev, critical)
}

// enqueue pushes a critical event or offers an optional one, and turns a
// stalled consumer into one explicit failure.
func (c *Client) enqueue(t *Turn, ev Event, critical bool) {
	if !critical {
		t.offer(ev)
		return
	}
	if !t.push(ev) && !t.gone() {
		c.overload(t)
	}
}

// overload ends a turn whose consumer stopped reading, instead of blocking the
// protocol reader or dropping its text silently.
func (c *Client) overload(t *Turn) {
	reason := fmt.Sprintf("event stream stalled: consumer made no progress for %s", PushTimeout)
	if !t.markOverloaded(reason) {
		return
	}
	// The turn's record is sealed before the stream is abandoned, so the
	// forwarder still has a bounded chance to hand a resuming consumer the
	// notice and the authoritative outcome.
	c.finish(t, "failed", reason)
	t.abandon()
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
	if id := t.turnID(); id != "" && c.turns[id] == t {
		delete(c.turns, id) // late notifications for this turn are stale
	}
	c.mu.Unlock()

	t.finishMu.Lock()
	defer t.finishMu.Unlock()
	t.signalEnd(status, errText)
	return true
}

// signalEnd queues the terminal event and closes the stream. Caller holds
// finishMu; a second call is a no-op. A stalled consumer is already abandoned by
// then, so this send cannot wait on it.
func (t *Turn) signalEnd(status, errText string) {
	if t.finished {
		return
	}
	t.finished = true
	t.status, t.turnErr = status, errText
	t.stop() // cancel pending approvals and question prompts for this turn
	ch := chunk{ev: Event{Kind: EventTurnDone, Status: status, TurnErr: errText}, end: true, warn: t.notice()}
	select {
	case t.q <- ch:
	case <-t.done:
	case <-t.quit:
	}
}

// notice is the one warning a consumer is owed before the terminal event: why
// the turn failed, or that optional progress events were shed.
func (t *Turn) notice() string {
	if t.turnErr != "" {
		return t.turnErr
	}
	if n := atomic.LoadInt32(&t.dropped); n > 0 {
		return fmt.Sprintf("%d progress event(s) dropped: consumer too slow", n)
	}
	return ""
}

// Status reports the terminal status; empty while the turn is running.
func (t *Turn) Status() string {
	t.finishMu.Lock()
	defer t.finishMu.Unlock()
	return t.status
}

// Err reports why the turn failed, or "".
func (t *Turn) Err() string {
	t.finishMu.Lock()
	defer t.finishMu.Unlock()
	return t.turnErr
}

// ---- rpc.Handler ----

// Notify routes notifications to their turn's event stream. Assistant text,
// command output, item and terminal events are never dropped; reasoning and
// warnings are optional and shed under backpressure. It never blocks on a
// consumer: the queue is bounded and a stall becomes an explicit turn failure.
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
		c.deliver(p.ThreadID, p.TurnID, Event{Kind: EventText, Text: p.Delta}, true)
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
		c.deliver(p.ThreadID, p.TurnID, Event{Kind: EventReasoning, Text: p.Delta}, false)
	case "item/commandExecution/outputDelta":
		var p struct {
			ThreadID string `json:"threadId"`
			TurnID   string `json:"turnId"`
			Delta    string `json:"delta"`
		}
		if json.Unmarshal(params, &p) != nil || p.Delta == "" {
			return
		}
		c.deliver(p.ThreadID, p.TurnID, Event{Kind: EventOutput, Text: p.Delta}, true)
	case "item/started", "item/completed":
		var p struct {
			ThreadID string          `json:"threadId"`
			TurnID   string          `json:"turnId"`
			Item     json.RawMessage `json:"item"`
		}
		if json.Unmarshal(params, &p) != nil {
			return
		}
		kind := EventItemStarted
		if method == "item/completed" {
			kind = EventItemDone
		}
		c.deliver(p.ThreadID, p.TurnID, Event{Kind: kind, Item: decodeItem(p.Item)}, true)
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
		status := p.Turn.Status
		if status == "" {
			status = "failed"
		}
		msg := ""
		if p.Turn.Error != nil {
			msg = p.Turn.Error.Message
		}
		term := Event{Kind: EventTurnDone, Status: status, TurnErr: msg}
		t, key := c.route(p.ThreadID, p.Turn.ID)
		if key != "" {
			// A terminal status before ownership is confirmed is staged with the
			// rest and replayed only if this exact turn is confirmed.
			c.stage(key, p.ThreadID, p.Turn.ID, stagedEvent{ev: term, critical: true, end: true}, eventBytes(term))
			return
		}
		if t == nil {
			return // a turn this client does not own, or one already finished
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
		if !p.WillRetry {
			c.mu.Lock()
			c.lastErr = p.Error.Message
			c.mu.Unlock()
		}
		c.deliver(p.ThreadID, p.TurnID, Event{Kind: EventServerError, Text: p.Error.Message}, true)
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
			t.abandon()
			c.finish(t, "failed", "app-server connection lost: "+reason)
		}
	default:
		c.notifyWarning("unhandled notification: " + method)
	}
}

// approvalTurn resolves the turn an approval or question belongs to, or reports
// that the request is stale. A request for a turn this client does not own is
// refused instead of being shown to the operator.
func (c *Client) approvalTurn(threadID, turnID string) (*Turn, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.poisoned {
		return nil, false
	}
	if threadID != "" && c.threadID != "" && threadID != c.threadID {
		return nil, false
	}
	if turnID != "" {
		if t, ok := c.turns[turnID]; ok {
			return t, !t.isFinished()
		}
		if c.arg != nil && c.arg.turnID() == "" {
			return c.arg, true
		}
		return nil, false
	}
	if c.arg != nil {
		return c.arg, true
	}
	if c.active != nil {
		return c.active, !c.active.isFinished()
	}
	return nil, false
}

// validDecision keeps an approver from inventing a decision the server did not
// offer; anything unrecognized fails closed.
func validDecision(decisions []string, want string) string {
	if want == "" {
		return "decline"
	}
	if len(decisions) == 0 {
		switch want {
		case "accept", "acceptForSession", "decline", "cancel":
			return want
		}
		return "decline"
	}
	for _, d := range decisions {
		if d == want {
			return want
		}
	}
	return "decline"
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
		t, owned := c.approvalTurn(req.ThreadID, req.TurnID)
		if !owned {
			reply(map[string]string{"decision": "cancel"}, nil)
			return
		}
		actx, done := t.scoped(ctx)
		defer done()
		decision := "decline"
		if c.approx != nil {
			decision = c.approx.ApproveCommand(actx, req)
		}
		reply(map[string]string{"decision": validDecision(req.Decisions, decision)}, nil)
	case "item/fileChange/requestApproval":
		var req FileChangeApproval
		if err := json.Unmarshal(msg.Params, &req); err != nil {
			reply(nil, &rpc.Error{Code: -32602, Message: "bad approval params"})
			return
		}
		t, owned := c.approvalTurn(req.ThreadID, req.TurnID)
		if !owned {
			reply(map[string]string{"decision": "cancel"}, nil)
			return
		}
		actx, done := t.scoped(ctx)
		defer done()
		decision := "decline"
		if c.approx != nil {
			decision = c.approx.ApproveFileChange(actx, req)
		}
		reply(map[string]string{"decision": validDecision(nil, decision)}, nil)
	case "item/tool/requestUserInput":
		var req UserInputRequest
		if err := json.Unmarshal(msg.Params, &req); err != nil {
			reply(nil, &rpc.Error{Code: -32602, Message: "bad user-input params"})
			return
		}
		t, owned := c.approvalTurn(req.ThreadID, req.TurnID)
		if !owned {
			reply(nil, &rpc.Error{Code: -32000, Message: "request belongs to a turn this client does not own"})
			return
		}
		if c.approx == nil {
			reply(map[string]any{"answers": map[string]any{}}, nil)
			return
		}
		actx, done := t.scoped(ctx)
		defer done()
		answers, err := c.approx.RequestUserInput(actx, req)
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
		rctx, cancel := context.WithTimeout(ctx, RefreshLimit)
		defer cancel()
		access, accountID, planType, err := c.tokens.RefreshTokens(rctx, req.PreviousAccountID)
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
	return t.turnID()
}

// markID releases WaitID waiters. The id is written under idMu, and this channel
// carries that write to the interrupt path without polling.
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
			id := t.turnID()
			return id, id != ""
		case <-t.done:
			id := t.turnID()
			return id, id != ""
		case <-ctx.Done():
			return "", false
		case <-timer.C:
			return "", false
		}
	}
}

// ForceEnd delivers a terminal status when the native server never confirms one
// (for example a wedged interrupt) and retires the native process with every
// descendant it owns. The connection is poisoned: native work cannot continue
// behind a client-side "ended" status, so no further turn is accepted until a
// new client is opened. It is the last line of defence before shutdown.
func (c *Client) ForceEnd(t *Turn, status, reason string) bool {
	ended := c.finish(t, status, reason)
	c.poison(reason)
	return ended
}

// poison retires the native side after a forced termination. It never blocks:
// the process teardown runs detached and every turn stream is already final.
func (c *Client) poison(reason string) {
	c.mu.Lock()
	if c.poisoned {
		c.mu.Unlock()
		return
	}
	c.poisoned = true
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

	c.conn.Close()
	for _, t := range turns {
		t.abandon()
		c.finish(t, "failed", "native app-server force-terminated: "+reason)
	}
	go func() { _ = c.proc.Kill() }()
}

// Poisoned reports whether the native side was force-terminated.
func (c *Client) Poisoned() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.poisoned
}

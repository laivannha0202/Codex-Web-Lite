// Package rpc speaks the Codex app-server JSON-RPC 2.0 dialect: newline
// delimited JSON over stdio, with server-initiated requests (approvals) that
// must be answered by the client.
package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// MaxLineBytes bounds a single inbound frame. Tool output frames are large.
const MaxLineBytes = 32 << 20

// ErrClosed is returned by Call when the connection is gone.
var ErrClosed = errors.New("rpc: connection closed")

// ErrOverloaded is the documented backpressure rejection code.
const ErrOverloaded = -32001

// ErrPendingLimit refuses new calls before the pending table grows without
// bound.
var ErrPendingLimit = errors.New("rpc: too many pending requests")

// ErrReaderStalled means the client could not finish one frame within
// ReadTimeout: the connection is retired instead of hanging the turn.
var ErrReaderStalled = errors.New("rpc: client stalled on a frame")

// pendingCall is one outstanding Call. Settling it is a compare-and-swap under
// settledMu, so a response racing a cancellation resolves the caller exactly
// once: whichever side wins, resolution is observed and the response payload
// reaches the caller instead of being dropped into a vacated slot.
type pendingCall struct {
	method    string
	onResult  func(json.RawMessage) // reader-side hook, scoped to this request
	ch        chan Message
	settledMu sync.Mutex
	settled   bool
}

// Frames are handled in order on the reader, so resolving a call inline keeps
// the server's own ordering: a turn/start response is observed before any
// notification that follows it. Deferring that resolution to a worker would let
// a later frame act on stale client state.

// settle marks the call as owned by the caller; the loser must not deliver.
func (p *pendingCall) settle() bool {
	p.settledMu.Lock()
	defer p.settledMu.Unlock()
	if p.settled {
		return false
	}
	p.settled = true
	return true
}

// resolve delivers the server's answer when the caller still waits for it.
func (p *pendingCall) resolve(m Message) {
	if !p.settle() {
		return
	}
	p.ch <- m
}

// Defaults: bounded fan-out and bounded memory.
const (
	defaultRequestWorkers = 4
	defaultMaxPending     = 256
	// writeTimeout bounds one frame write so a wedged child cannot hold the
	// writer forever. SetWriteTimeout may extend it.
	writeTimeout = 2 * time.Minute
	// ReadTimeout bounds how long the client may hold one frame. Blowing it
	// means no further frame can be decoded, so the connection is retired
	// rather than left half-alive.
	ReadTimeout = 30 * time.Second
	// ReplayWindow is how many answered server-request ids stay remembered. A
	// followup request cites the id of the request it answers, so the window
	// must outlive one turn's approval chain. In-flight ids are never retired.
	ReplayWindow = 1024
)

// Message is one inbound frame. Requests and notifications are distinguished by
// ID being absent (notification) or present.
type Message struct {
	ID     *json.RawMessage `json:"id,omitempty"`
	Method string           `json:"method,omitempty"`
	Params json.RawMessage  `json:"params,omitempty"`
	Result json.RawMessage  `json:"result,omitempty"`
	Error  *Error           `json:"error,omitempty"`
}

// Error is the JSON-RPC error object.
type Error struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *Error) Error() string { return fmt.Sprintf("rpc error %d: %s", e.Code, e.Message) }

// Handler receives server-initiated requests and notifications.
type Handler interface {
	// Request is a server->client request. reply is safe to call exactly once,
	// from any goroutine, including after Request returns. Handler calls run on
	// a bounded worker set, never on the protocol reader.
	Request(ctx context.Context, msg Message, reply func(result any, err *Error))
	// Notify is a server->client notification. It is called on the protocol
	// reader, so it must not block: whatever it queues must be bounded by
	// itself, never by waiting here. A Notify that outlives ReadTimeout is
	// treated as a stalled client and the connection is retired.
	Notify(method string, params json.RawMessage)
}

// Conn is a bidirectional JSON-RPC session over a byte stream pair.
type Conn struct {
	r       *bufio.Reader
	w       *writeMux
	handler Handler

	mu      sync.Mutex
	nextID  int64
	pending map[int64]*pendingCall
	maxPend int
	err     error
	done    chan struct{}
	once    sync.Once

	requests chan Message
	memo     map[string]*answeredEntry // id → our reply, for idempotent replay
	replySeq int64                     // reply counter; followup values cite it

	// One frame is handled at a time, so a frame older than ReadTimeout means
	// the client cannot make progress.
	frameStart  atomic.Int64
	inFrame     atomic.Bool
	readTimeout time.Duration
}

// NewConn wires a connection and starts its reader.
func NewConn(r io.Reader, w io.Writer, h Handler) *Conn {
	c := &Conn{
		r:           bufio.NewReaderSize(r, 64<<10),
		w:           &writeMux{w: w, limit: writeTimeout},
		handler:     h,
		pending:     make(map[int64]*pendingCall),
		maxPend:     defaultMaxPending,
		done:        make(chan struct{}),
		requests:    make(chan Message, defaultRequestWorkers),
		memo:        make(map[string]*answeredEntry, 8),
		readTimeout: ReadTimeout,
	}
	if c.w.limit > 0 {
		if f, ok := w.(interface{ SetWriteDeadline(time.Time) error }); ok {
			c.w.deadliner = f
		}
	}
	go c.readLoop()
	go c.watchdog()
	for range defaultRequestWorkers {
		go c.requestWorker()
	}
	return c
}

// SetReadTimeout bounds how long the client may hold one frame before the
// connection is retired. Tests shorten it; production uses ReadTimeout.
func (c *Conn) SetReadTimeout(d time.Duration) {
	if d > 0 {
		c.readTimeout = d
	}
}

// SetMaxPending bounds how many outbound calls may be in flight.
func (c *Conn) SetMaxPending(n int) {
	if n <= 0 {
		return
	}
	c.mu.Lock()
	c.maxPend = n
	c.mu.Unlock()
}

// watchdog retires a connection whose reader is stuck in one frame. It is the
// only observer of a stalled client, and it costs one ticker.
func (c *Conn) watchdog() {
	// One tick a second: the tick is cheap, and the threshold is re-read so a
	// test (or a caller) can tighten it after construction.
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-t.C:
			if c.inFrame.Load() && time.Since(time.Unix(0, c.frameStart.Load())) > c.readTimeout {
				c.shutdown(ErrReaderStalled)
				return
			}
		}
	}
}

// readLoop decodes one JSON frame per line until the stream fails, then fails
// every pending call. A malformed line is reported and skipped: framing is
// line-based, so the next frame is still readable.
func (c *Conn) readLoop() {
	defer c.shutdown(ErrClosed)
	for {
		line, err := readLine(c.r)
		if len(line) > 0 {
			c.frameStart.Store(time.Now().UnixNano())
			c.inFrame.Store(true)
			c.handleLine(line)
			c.inFrame.Store(false)
		}
		if err != nil {
			return
		}
	}
}

// readLine returns one frame without its newline. A line longer than
// MaxLineBytes is not buffered; the read fails and the connection closes.
func readLine(br *bufio.Reader) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if len(buf)+len(chunk) > MaxLineBytes {
			return nil, fmt.Errorf("rpc: frame exceeds %d bytes", MaxLineBytes)
		}
		buf = append(buf, chunk...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			return bytes.TrimRight(buf, "\r\n"), err
		}
		return bytes.TrimRight(buf, "\r\n"), nil
	}
}

func (c *Conn) handleLine(line []byte) {
	if len(bytes.TrimSpace(line)) == 0 {
		return
	}
	var msg Message
	if err := json.Unmarshal(line, &msg); err != nil {
		c.notify("cwl/parseError", json.RawMessage(strconv.Quote(err.Error())))
		return
	}
	c.dispatch(msg)
}

func (c *Conn) dispatch(msg Message) {
	switch {
	case msg.ID == nil:
		if msg.Method != "" {
			c.notify(msg.Method, msg.Params)
		}
	case msg.Method != "":
		c.serveInbound(msg)
	default:
		c.settleResponse(msg)
	}
}

// settleResponse routes one response frame to its call. A call cancelled while
// its response was in flight no longer holds a slot, so the frame is answered
// explicitly instead of being echoed back as a request, which would look like a
// duplicate id to the server.
func (c *Conn) settleResponse(msg Message) {
	id, ok := canonicalID(*msg.ID)
	if !ok {
		return
	}
	c.mu.Lock()
	pc, live := c.pending[id]
	if live {
		delete(c.pending, id)
	}
	c.mu.Unlock()
	if !live {
		c.replyRaw(msg, nil, &Error{Code: -32600, Message: "response to unknown or cancelled request"})
		return
	}
	// The hook runs here, on the reader, before the next frame is decoded: a
	// caller that must update state ahead of the following notification gets
	// to do it in the server's own order. It is scoped to this request only.
	if pc.onResult != nil && msg.Result != nil {
		c.frameStart.Store(time.Now().UnixNano())
		pc.onResult(msg.Result)
	}
	pc.resolve(msg)
}

// canonicalID normalizes a JSON-RPC id to an int64. The protocol allows an
// integer or a string; both spellings of one number are one identity.
func canonicalID(raw json.RawMessage) (int64, bool) {
	var n int64
	if json.Unmarshal(raw, &n) == nil {
		return n, true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if v, err := strconv.ParseInt(s, 10, 64); err == nil {
			return v, true
		}
	}
	return 0, false
}

// serveInbound accepts a server->client request exactly once. A retransmission
// of an answered id is answered from the memo; one still executing is not
// executed again and needs no second reply, because its single answer is on the
// way. Saturation is answered with the overload code instead of stalling the
// reader.
func (c *Conn) serveInbound(msg Message) {
	id, ok := canonicalID(*msg.ID)
	if !ok {
		c.replyRaw(msg, nil, &Error{Code: -32600, Message: "unsupported request id type"})
		return
	}
	if c.handler == nil {
		c.replyRaw(msg, nil, &Error{Code: -32601, Message: "unsupported by client"})
		return
	}
	key := strconv.FormatInt(id, 10)
	c.mu.Lock()
	e := c.memo[key]
	switch {
	case e != nil && !e.inUse:
		// Already answered: replay the identical frame.
		frame := e.frame
		c.mu.Unlock()
		if frame != nil {
			_ = c.writeRaw(frame)
		}
		return
	case e != nil:
		// Still executing: its one answer is already coming, so a second reply
		// would contradict it.
		c.mu.Unlock()
		return
	}
	c.memo[key] = &answeredEntry{at: time.Now(), inUse: true}
	c.evictLocked()
	c.mu.Unlock()

	select {
	case c.requests <- msg:
	case <-c.done:
		c.endInflight(key)
	default:
		// Worker set saturated: refuse instead of blocking the reader.
		c.endInflight(key)
		c.replyRaw(msg, nil, &Error{Code: ErrOverloaded, Message: "client busy; request rejected"})
	}
}

// evictLocked retires the oldest idle memo entry past the window. Caller holds
// c.mu. Ids still executing, and ids younger than replayTTL, are never retired.
func (c *Conn) evictLocked() {
	if len(c.memo) <= ReplayWindow {
		return
	}
	oldKey, oldest := "", time.Time{}
	for k, v := range c.memo {
		if v.inUse || time.Since(v.at) < replayTTL {
			continue
		}
		if oldKey == "" || v.at.Before(oldest) {
			oldKey, oldest = k, v.at
		}
	}
	if oldKey != "" {
		delete(c.memo, oldKey)
	}
}

// endInflight marks a request's answer complete, or drops the memo entry when it
// never produced one.
func (c *Conn) endInflight(key string) {
	c.mu.Lock()
	if e := c.memo[key]; e != nil {
		if e.frame == nil {
			delete(c.memo, key)
		} else {
			e.inUse = false
			e.at = time.Now()
		}
	}
	c.mu.Unlock()
}

// notify hands a notification to the handler on the reader. The handler is
// expected not to block; the watchdog retires the connection if it does.
func (c *Conn) notify(method string, params json.RawMessage) {
	if c.handler == nil {
		return
	}
	c.handler.Notify(method, params)
}

// requestWorker runs handler requests off the reader, so an interactive prompt
// never stalls frame decoding.
func (c *Conn) requestWorker() {
	for {
		select {
		case msg := <-c.requests:
			c.serveRequest(msg)
		case <-c.done:
			return
		}
	}
}

func (c *Conn) serveRequest(msg Message) {
	id, _ := canonicalID(*msg.ID)
	key := strconv.FormatInt(id, 10)
	var once sync.Once
	reply := func(result any, rerr *Error) {
		once.Do(func() {
			c.replyRaw(msg, result, rerr)
			c.endInflight(key)
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	stop := make(chan struct{})
	go func() {
		select {
		case <-c.done:
			cancel()
		case <-stop:
		}
	}()
	defer func() {
		close(stop)
		cancel()
	}()
	defer func() {
		// A handler panic must still answer the server: an unanswered request
		// blocks the turn forever.
		if r := recover(); r != nil {
			reply(nil, &Error{Code: -32603, Message: fmt.Sprintf("client handler panic: %v", r)})
		}
	}()
	c.handler.Request(ctx, msg, reply)
}

// CallOption scopes one outbound call.
type CallOption func(*pendingCall)

// WithResponseHook registers a callback that runs on the protocol reader for
// this call's own result, before the caller is woken and before the next frame
// is decoded. It never sees another request's frame.
func WithResponseHook(fn func(json.RawMessage)) CallOption {
	return func(p *pendingCall) { p.onResult = fn }
}

// Call sends a request and waits for its response.
func (c *Conn) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	return c.CallOpt(ctx, method, params)
}

// CallOpt is Call with per-request options.
func (c *Conn) CallOpt(ctx context.Context, method string, params any, opts ...CallOption) (json.RawMessage, error) {
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return nil, err
	}
	if len(c.pending) >= c.maxPend {
		c.mu.Unlock()
		return nil, fmt.Errorf("rpc: %s: %w", method, ErrPendingLimit)
	}
	c.nextID++
	id := c.nextID
	pc := &pendingCall{method: method, ch: make(chan Message, 1)}
	for _, o := range opts {
		o(pc)
	}
	c.pending[id] = pc
	c.mu.Unlock()

	if err := c.write(map[string]any{"method": method, "id": id, "params": params}); err != nil {
		c.abandonCall(id, pc)
		return nil, err
	}
	select {
	case msg := <-pc.ch:
		if msg.Error != nil {
			return nil, msg.Error
		}
		return msg.Result, nil
	case <-ctx.Done():
		c.abandonCall(id, pc)
		return nil, fmt.Errorf("rpc: %s: %w", method, ctx.Err())
	case <-c.done:
		c.abandonCall(id, pc)
		return nil, c.reason()
	}
}

// abandonCall drops a waiter that stopped caring; the reader answers a late
// response for it instead of dropping it silently.
func (c *Conn) abandonCall(id int64, pc *pendingCall) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
	pc.settle()
}

// Notify sends a notification (no id, no response).
func (c *Conn) Notify(method string, params any) error {
	return c.write(map[string]any{"method": method, "params": params})
}

// replyRaw answers one server request, memoizing the exact bytes so a
// retransmission gets the identical frame.
func (c *Conn) replyRaw(msg Message, result any, rerr *Error) {
	if msg.ID == nil {
		return
	}
	id, ok := canonicalID(*msg.ID)
	if !ok {
		return
	}
	c.mu.Lock()
	c.replySeq++
	seq := c.replySeq
	c.mu.Unlock()
	frame := map[string]any{
		"id":       json.RawMessage(*msg.ID),
		"followup": strconv.FormatInt(seq, 10),
	}
	if rerr != nil {
		frame["error"] = rerr
	} else {
		if result == nil {
			result = struct{}{}
		}
		frame["result"] = result
	}
	b, err := encodeFrame(frame)
	if err != nil {
		return
	}
	key := strconv.FormatInt(id, 10)
	c.mu.Lock()
	if c.memo == nil {
		c.memo = make(map[string]*answeredEntry, 8)
	}
	if e := c.memo[key]; e != nil {
		e.seq, e.frame = seq, b
		e.inUse = false
	} else {
		c.memo[key] = &answeredEntry{seq: seq, frame: b, at: time.Now()}
	}
	c.mu.Unlock()
	_ = c.writeRaw(b)
}

// encodeFrame marshals one frame with its trailing newline and bounds it.
func encodeFrame(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("rpc: encode: %w", err)
	}
	b = append(b, '\n')
	if len(b) > MaxLineBytes {
		return nil, fmt.Errorf("rpc: frame of %d bytes exceeds limit", len(b))
	}
	return b, nil
}

func (c *Conn) write(v any) error {
	if c == nil || c.w == nil {
		return ErrClosed
	}
	c.mu.Lock()
	closed := c.err
	c.mu.Unlock()
	if closed != nil {
		return closed
	}
	b, err := encodeFrame(v)
	if err != nil {
		return err
	}
	return c.writeRaw(b)
}

// writeRaw sends one already-encoded frame and retires the connection on a dead
// sink, so later calls fail fast instead of queueing behind a broken pipe.
func (c *Conn) writeRaw(b []byte) error {
	if c == nil || c.w == nil {
		return ErrClosed
	}
	c.mu.Lock()
	closed := c.err
	c.mu.Unlock()
	if closed != nil {
		return closed
	}
	if err := c.w.write(b); err != nil {
		c.shutdown(err)
		return err
	}
	return nil
}

// Close fails pending calls. It does not close the owner's process pipes.
func (c *Conn) Close() { c.shutdown(ErrClosed) }

// Done is closed when the connection is dead.
func (c *Conn) Done() <-chan struct{} { return c.done }

// shutdown marks the connection dead and releases every waiter. It never
// blocks. The handler is told detached, so a saturated handler queue cannot
// hold shutdown open.
func (c *Conn) shutdown(reason error) {
	c.once.Do(func() {
		c.mu.Lock()
		if c.err == nil {
			c.err = reason
		}
		reason = c.err
		pending := c.pending
		c.pending = map[int64]*pendingCall{}
		c.mu.Unlock()
		close(c.done)
		// Tell the handler the stream is gone so it can end the active turn
		// truthfully instead of leaving the consumer waiting.
		if c.handler != nil {
			go c.handler.Notify("cwl/closed", json.RawMessage(strconv.Quote(reason.Error())))
		}
		for _, pc := range pending {
			pc.resolve(Message{Error: &Error{Code: -32603, Message: reason.Error()}})
		}
	})
}

func (c *Conn) reason() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err == nil {
		return ErrClosed
	}
	return c.err
}

// writeMux serializes concurrent writes so frames never interleave, and bounds
// a single write with a deadline when the sink supports one. A short write is an
// error: the stream would otherwise lose the rest of the frame.
type writeMux struct {
	mu        sync.Mutex
	w         io.Writer
	limit     time.Duration
	deadliner interface{ SetWriteDeadline(time.Time) error }
	broken    atomic.Bool
}

func (m *writeMux) write(b []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.broken.Load() {
		return fmt.Errorf("rpc: write: stream already broken")
	}
	if m.deadliner != nil && m.limit > 0 {
		_ = m.deadliner.SetWriteDeadline(time.Now().Add(m.limit))
		defer func() { _ = m.deadliner.SetWriteDeadline(time.Time{}) }()
	}
	n, err := m.w.Write(b)
	if err == nil && n != len(b) {
		err = io.ErrShortWrite
	}
	if err != nil {
		m.broken.Store(true)
		return fmt.Errorf("rpc: write: %w", err)
	}
	return nil
}

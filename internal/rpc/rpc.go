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

// pendingCall is one outstanding Call. Settling it is a compare-and-swap under
// settledMu, so a response racing a cancellation resolves the caller exactly
// once: whichever side wins, resolution is observed and the response payload
// reaches the caller instead of being dropped into a vacated slot.
type pendingCall struct {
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
	// Notify is a server->client notification. It must not block: it is called
	// on the protocol reader.
	Notify(method string, params json.RawMessage)
}

// Conn is a bidirectional JSON-RPC session over a byte stream pair.
type Conn struct {
	r       *bufio.Reader
	w       *writeMux
	handler Handler

	mu         sync.Mutex
	nextID     int64
	pending    map[int64]*pendingCall
	onResponse func(json.RawMessage)
	maxPend    int
	err        error
	done       chan struct{}
	once       sync.Once
	requests   chan Message
	reqWg      sync.WaitGroup
	seen       map[string]struct{} // recent inbound request ids, for duplicate detection
}

// NewConn wires a connection and starts its reader.
func NewConn(r io.Reader, w io.Writer, h Handler) *Conn {
	c := &Conn{
		r:        bufio.NewReaderSize(r, 64<<10),
		w:        &writeMux{w: w, limit: writeTimeout},
		handler:  h,
		pending:  make(map[int64]*pendingCall),
		maxPend:  defaultMaxPending,
		done:     make(chan struct{}),
		requests: make(chan Message, defaultRequestWorkers),
		seen:     make(map[string]struct{}, 64),
	}
	if c.w.limit > 0 {
		if f, ok := w.(interface{ SetWriteDeadline(time.Time) error }); ok {
			c.w.deadliner = f
		}
	}
	go c.readLoop()
	for i := 0; i < defaultRequestWorkers; i++ {
		go c.requestWorker()
	}
	return c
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

// readLoop decodes one JSON frame per line until the stream fails, then fails
// every pending call. A malformed line is reported and skipped: framing is
// line-based, so the next frame is still readable.
func (c *Conn) readLoop() {
	defer c.shutdown(ErrClosed)
	for {
		line, err := readLine(c.r)
		if len(line) > 0 {
			c.handleLine(line)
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
		if c.handler != nil {
			c.handler.Notify("cwl/parseError", json.RawMessage(strconv.Quote(err.Error())))
		}
		return
	}
	c.dispatch(msg)
}

func (c *Conn) dispatch(msg Message) {
	switch {
	case msg.ID == nil:
		if c.handler != nil && msg.Method != "" {
			c.handler.Notify(msg.Method, msg.Params)
		}
	case msg.Method != "":
		if c.handler == nil {
			c.replyRaw(msg, nil, &Error{Code: -32601, Message: "unsupported by client"})
			return
		}
		key := string(*msg.ID)
		c.mu.Lock()
		dup := false
		if _, ok := c.seen[key]; ok {
			dup = true
		} else {
			c.seen[key] = struct{}{}
			if len(c.seen) > 1024 {
				c.seen = make(map[string]struct{}, 64)
				c.seen[key] = struct{}{}
			}
		}
		c.mu.Unlock()
		if dup {
			// One response per request id is the contract; answer the duplicate
			// explicitly instead of running the handler twice.
			c.replyRaw(msg, nil, &Error{Code: -32600, Message: "duplicate request id"})
			return
		}
		select {
		case c.requests <- msg:
		case <-c.done:
		default:
			// Worker set saturated: refuse instead of blocking the reader.
			c.replyRaw(msg, nil, &Error{Code: ErrOverloaded, Message: "client busy; request rejected"})
		}
	default:
		var id int64
		if err := json.Unmarshal(*msg.ID, &id); err != nil {
			return
		}
		c.mu.Lock()
		pc, ok := c.pending[id]
		if ok {
			delete(c.pending, id)
		}
		hook := c.onResponse
		c.mu.Unlock()
		if ok {
			// The hook runs here, on the reader, before the next frame is
			// decoded: a caller that must update state ahead of the following
			// notification gets to do it in the server's own order.
			if hook != nil && msg.Result != nil {
				hook(msg.Result)
			}
			pc.resolve(msg)
		}
	}
}

// SetResponseHook registers a callback invoked on the reader for every response
// result, before the caller is woken and before the next frame is decoded. It
// must not block or call back into the connection.
func (c *Conn) SetResponseHook(fn func(json.RawMessage)) {
	c.mu.Lock()
	c.onResponse = fn
	c.mu.Unlock()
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
	var once sync.Once
	reply := func(result any, rerr *Error) {
		once.Do(func() { c.replyRaw(msg, result, rerr) })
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

// Call sends a request and waits for its response.
func (c *Conn) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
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
	pc := &pendingCall{ch: make(chan Message, 1)}
	c.pending[id] = pc
	c.mu.Unlock()

	if err := c.write(map[string]any{"method": method, "id": id, "params": params}); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
	select {
	case msg := <-pc.ch:
		if msg.Error != nil {
			return nil, msg.Error
		}
		return msg.Result, nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		pc.settle()
		return nil, fmt.Errorf("rpc: %s: %w", method, ctx.Err())
	case <-c.done:
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		pc.settle()
		return nil, c.reason()
	}
}

// Notify sends a notification (no id, no response).
func (c *Conn) Notify(method string, params any) error {
	return c.write(map[string]any{"method": method, "params": params})
}

func (c *Conn) replyRaw(msg Message, result any, rerr *Error) {
	if msg.ID == nil {
		return
	}
	frame := map[string]any{"id": json.RawMessage(*msg.ID)}
	if rerr != nil {
		frame["error"] = rerr
	} else {
		if result == nil {
			result = struct{}{}
		}
		frame["result"] = result
	}
	_ = c.write(frame)
}

func (c *Conn) write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("rpc: encode: %w", err)
	}
	b = append(b, '\n')
	if len(b) > MaxLineBytes {
		return fmt.Errorf("rpc: frame of %d bytes exceeds limit", len(b))
	}
	c.mu.Lock()
	closed := c.err
	c.mu.Unlock()
	if closed != nil {
		return closed
	}
	return c.w.write(b)
}

// Close fails pending calls. It does not close the owner's process pipes.
func (c *Conn) Close() { c.shutdown(ErrClosed) }

// Done is closed when the connection is dead.
func (c *Conn) Done() <-chan struct{} { return c.done }

func (c *Conn) shutdown(reason error) {
	c.once.Do(func() {
		c.mu.Lock()
		c.err = reason
		pending := c.pending
		c.pending = map[int64]*pendingCall{}
		handler := c.handler
		c.mu.Unlock()
		close(c.done)
		// Tell the handler the stream is gone so it can end the active turn
		// truthfully instead of leaving the consumer waiting.
		if handler != nil {
			handler.Notify("cwl/closed", json.RawMessage(strconv.Quote(reason.Error())))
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
// a single write with a deadline when the sink supports one.
type writeMux struct {
	mu        sync.Mutex
	w         io.Writer
	limit     time.Duration
	deadliner interface{ SetWriteDeadline(time.Time) error }
}

func (m *writeMux) write(b []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.deadliner != nil && m.limit > 0 {
		_ = m.deadliner.SetWriteDeadline(time.Now().Add(m.limit))
		defer func() { _ = m.deadliner.SetWriteDeadline(time.Time{}) }()
	}
	if _, err := m.w.Write(b); err != nil {
		return fmt.Errorf("rpc: write: %w", err)
	}
	return nil
}

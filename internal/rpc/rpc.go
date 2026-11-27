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
)

// MaxLineBytes bounds a single inbound frame. Tool output frames are large.
const MaxLineBytes = 32 << 20

// ErrClosed is returned by Call when the connection is gone.
var ErrClosed = errors.New("rpc: connection closed")

// ErrOverloaded is the documented backpressure rejection code.
const ErrOverloaded = -32001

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
	// from any goroutine, including after Request returns.
	Request(msg Message, reply func(result any, err *Error))
	// Notify is a server->client notification.
	Notify(method string, params json.RawMessage)
}

// Conn is a bidirectional JSON-RPC session over a byte stream pair.
type Conn struct {
	r       *bufio.Reader
	w       *writeMux
	handler Handler

	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan Message
	err     error
	done    chan struct{}
	once    sync.Once
}

// NewConn wires a connection and starts its reader.
func NewConn(r io.Reader, w io.Writer, h Handler) *Conn {
	c := &Conn{
		r:       bufio.NewReaderSize(r, 64<<10),
		w:       &writeMux{w: w},
		handler: h,
		pending: make(map[int64]chan Message),
		done:    make(chan struct{}),
	}
	go c.readLoop()
	return c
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
		c.handler.Request(msg, func(result any, err *Error) { c.replyRaw(msg, result, err) })
	default:
		var id int64
		if err := json.Unmarshal(*msg.ID, &id); err != nil {
			return
		}
		c.mu.Lock()
		ch, ok := c.pending[id]
		delete(c.pending, id)
		c.mu.Unlock()
		if ok {
			select {
			case ch <- msg:
			default:
			}
		}
	}
}

// Call sends a request and waits for its response.
func (c *Conn) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return nil, err
	}
	c.nextID++
	id := c.nextID
	ch := make(chan Message, 1)
	c.pending[id] = ch
	c.mu.Unlock()

	if err := c.write(map[string]any{"method": method, "id": id, "params": params}); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}
	select {
	case msg := <-ch:
		if msg.Error != nil {
			return nil, msg.Error
		}
		return msg.Result, nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, fmt.Errorf("rpc: %s: %w", method, ctx.Err())
	case <-c.done:
		return nil, c.reason()
	}
}

// Notify sends a notification (no id, no response).
func (c *Conn) Notify(method string, params any) error {
	return c.write(map[string]any{"method": method, "params": params})
}

func (c *Conn) replyRaw(msg Message, result any, rerr *Error) {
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
		c.pending = map[int64]chan Message{}
		handler := c.handler
		c.mu.Unlock()
		close(c.done)
		// Tell the handler the stream is gone so it can end the active turn
		// truthfully instead of leaving the consumer waiting.
		if handler != nil {
			handler.Notify("cwl/closed", json.RawMessage(strconv.Quote(reason.Error())))
		}
		for _, ch := range pending {
			select {
			case ch <- Message{Error: &Error{Code: -32603, Message: reason.Error()}}:
			default:
			}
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

// writeMux serializes concurrent writes so frames never interleave.
type writeMux struct {
	mu sync.Mutex
	w  io.Writer
}

func (m *writeMux) write(b []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.w.Write(b); err != nil {
		return fmt.Errorf("rpc: write: %w", err)
	}
	return nil
}

package events

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// The go-sdk (v1.8.0) has no MCP Events type: its ServerCapabilities has no
// `events` key and its dispatcher rejects an unknown method. So this file adds
// the documented surface without replacing the tool server:
//
//   - `events/list|subscribe|unsubscribe` are answered here, before dispatch;
//   - `server/discover` and `initialize` answer with `capabilities.events`.
//
// Everything else passes through untouched. ponytail: delete this shim when a
// Go SDK release carries Events natively.

const maxRPCBody = 1 << 20

// GrantFrom sets the task handle an event recipient receives. The owner calls
// it once the task layer exists; no request can set it.
// TurnSnapshot is what a waiting task exposes to an event recipient: its
// handle plus the binding the capability is minted for. It carries no secret
// beyond the handle, which is stored hashed.
type TurnSnapshot struct {
	Handle    string
	Workspace string
	Policy    string
}

// SetPrincipal names the authenticated caller of each events request, so a
// subscription is owned by the principal that created it.
func (s *Server) SetPrincipal(fn func(context.Context) string) {
	s.mu.Lock()
	s.principal = fn
	s.mu.Unlock()
}

func (s *Server) GrantFrom(fn func(taskID string) (TurnSnapshot, bool)) {
	s.mu.Lock()
	s.turnOf = fn
	s.mu.Unlock()
}

// Wrap mounts the event methods inside an already authenticated handler. It
// must run *after* the bearer: every events/* call is then a call the machine
// credential already authorized, exactly like tools/call. Calling Wrap outside
// the bearer would let an unauthenticated caller discover and subscribe.
func Wrap(next http.Handler, srv *Server) http.Handler {
	if srv == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxRPCBody+1))
		if err != nil || len(body) > maxRPCBody || len(body) == 0 {
			next.ServeHTTP(w, r)
			return
		}
		var env struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		if json.Unmarshal(body, &env) != nil {
			next.ServeHTTP(w, r)
			return
		}
		srv.note(env.Method)
		switch {
		case strings.HasPrefix(env.Method, "events/"):
			answerRPC(w, r, srv, env.ID, env.Method, env.Params)
		case env.Method == "initialize" || env.Method == "server/discover":
			// The tool server answers; this only adds the one capability key it
			// cannot express, so the host discovers the events surface.
			rec := &capWriter{header: w.Header().Clone(), body: &bytes.Buffer{}, add: true}
			r.Body = io.NopCloser(bytes.NewReader(body))
			next.ServeHTTP(rec, r)
			rec.flush(w)
			status := rec.status
			if status == 0 {
				status = http.StatusOK
			}
			srv.noteResult(env.Method, status, "")
		default:
			r.Body = io.NopCloser(bytes.NewReader(body))
			next.ServeHTTP(w, r)
		}
	})
}

// answerRPC replies with one JSON-RPC result or the documented error shape.
func answerRPC(w http.ResponseWriter, r *http.Request, srv *Server, id json.RawMessage, method string, params json.RawMessage) {
	out, err := srv.ServeMCP(r.Context(), method, params)
	if id == nil {
		id = json.RawMessage("null")
	}
	code := 0
	var payload []byte
	if err != nil {
		var re *RPCError
		if errors.As(err, &re) {
			code = re.Code
			payload, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id,
				"error": map[string]any{"code": re.Code, "message": re.Message, "data": re.Data}})
		} else {
			code = -32603
			payload, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id,
				"error": map[string]any{"code": -32603, "message": err.Error()}})
		}
	} else {
		payload, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": out})
	}
	srv.noteResult(method, code, "")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

// capWriter buffers one response so `capabilities` can gain `"events": {}`.
type capWriter struct {
	header http.Header
	body   *bytes.Buffer
	status int
	add    bool
}

func (c *capWriter) Header() http.Header { return c.header }

func (c *capWriter) WriteHeader(code int) {
	if c.status == 0 {
		c.status = code
	}
}

func (c *capWriter) Write(b []byte) (int, error) { return c.body.Write(b) }

// flush replays the buffered response with the capability injected once.
func (c *capWriter) flush(w http.ResponseWriter) {
	body := c.body.Bytes()
	if c.add {
		body = addEventsCapability(body)
	}
	for k, v := range c.header {
		w.Header()[k] = v
	}
	if c.status == 0 {
		c.status = http.StatusOK
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(c.status)
	_, _ = w.Write(body)
}

// addEventsCapability splices `"events":{}` into the first capabilities object.
// A response with no capabilities (an error) is returned unchanged.
func addEventsCapability(body []byte) []byte {
	key := []byte(`"capabilities":`)
	i := bytes.Index(body, key)
	if i < 0 {
		return body
	}
	rest := body[i+len(key):]
	j := bytes.IndexByte(rest, '{')
	if j < 0 {
		return body
	}
	head := body[:i+len(key)+j+1]
	tail := rest[j+1:]
	out := make([]byte, 0, len(body)+14)
	out = append(out, head...)
	out = append(out, `"events":{},`...)
	out = append(out, tail...)
	return out
}

// Package events implements the server half of MCP Events
// (https://developers.openai.com/plugins/build/mcp-events): the three JSON-RPC
// methods `events/list`, `events/subscribe` and `events/unsubscribe`, a durable
// subscription store, callback verification, signed webhook delivery from a
// durable outbox with bounded retries, and a public-address-only transport.
//
// The provider still performs no inference. A subscription says "tell this chat
// when a Codex task is waiting"; the chat then reads it with `task_context` and
// answers with `task_deliver`, which is the same authenticated MCP surface the
// tools already use.
package events

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
	"github.com/laivannha0202/codex-web-lite/internal/secret"
)

func readFile(path string) ([]byte, error) { return os.ReadFile(path) }

// writeFile replaces the index atomically so a crash never leaves half a JSON
// document behind.
func writeFile(path string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	// A unique temp name: saves overlap (a retry finishing while a subscription
	// is revoked), and a shared name makes one rename lose its file.
	f, err := os.CreateTemp(filepath.Dir(path), ".events-*.json")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err := f.Write(raw); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// Definition is one row of `events/list`.
type Definition struct {
	Name          string          `json:"name"`
	Description   string          `json:"description"`
	Delivery      []string        `json:"delivery"`
	InputSchema   json.RawMessage `json:"inputSchema"`
	PayloadSchema json.RawMessage `json:"payloadSchema"`
}

// Spec is the protocol revision this server answers.
const Spec = "mcp-events/2026-07-28"

// TaskReady is the one event this product publishes.
const TaskReady = "task.ready"

const (
	subscriptionTTL = 12 * time.Hour
	verifyCacheTTL  = 10 * time.Minute
	deliveryTimeout = 10 * time.Second
	maxAttempts     = 5
	maxPayload      = 256 << 10
	maxOutbox       = 512
)

// Delivery is the webhook destination a subscription carries.
type Delivery struct {
	Mode   string `json:"mode"`
	URL    string `json:"url"`
	Secret string `json:"secret"`
}

// SubscribeParams is one `events/subscribe` call.
type SubscribeParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
	Delivery  Delivery        `json:"delivery"`
	Cursor    *string         `json:"cursor,omitempty"`
}

// Result is the `events/subscribe` answer.
type Result struct {
	ID            string  `json:"id"`
	RefreshBefore string  `json:"refreshBefore"`
	Cursor        *string `json:"cursor"`
	Truncated     bool    `json:"truncated"`
}

// Event is one delivered payload.
type Event struct {
	EventID   string          `json:"eventId"`
	Name      string          `json:"name"`
	Timestamp string          `json:"timestamp"`
	Data      json.RawMessage `json:"data"`
	Cursor    *string         `json:"cursor"`
}

// Sub is one stored subscription.
type Sub struct {
	ID         string          `json:"id"`
	Owner      string          `json:"owner"`
	Name       string          `json:"name"`
	Arguments  json.RawMessage `json:"arguments"`
	URL        string          `json:"url"`
	CreatedAt  time.Time       `json:"created_at"`
	ExpiresAt  time.Time       `json:"expires_at"`
	VerifiedAt time.Time       `json:"verified_at,omitempty"`
}

// Server owns subscriptions and the outbox. One per provider process.
type Server struct {
	path  string
	store *secret.Store
	log   func(string)

	mu       sync.Mutex
	subs     map[string]*Sub
	sent     map[string]time.Time
	queue    []queued
	verified map[string]time.Time

	dial   dialFunc
	client *http.Client
	wake   chan struct{}
	saveMu sync.Mutex
	// localCallback relaxes the public-address rule for a labelled local
	// self-test only (CWL_EVENTS_LOCAL_CALLBACK=1). It never changes what a
	// shipped install does: the variable is unset there.
	localCallback bool
	// turnOf resolves the handle of one waiting task, so an event recipient can
	// read and finish it without a paste. nil publishes no handle.
	// turnOf snapshots one waiting task, so an event recipient receives a
	// capability bound to that task, workspace and policy. nil mints none.
	turnOf func(taskID string) (TurnSnapshot, bool)
	// caps are the short-lived, subscriber-bound authorizations minted per
	// delivered event. Only token hashes are stored.
	caps map[string]*Capability
	// diag is the bounded record of what the host actually asked for; `cwl
	// connector` shows it without a live turn.
	diag []diagEntry
	// principal names the authenticated owner of a subscription; nil means the
	// request arrived already authenticated and one local operator owns all.
	principal func(context.Context) string
}

// queued is one outbox entry: an event plus the subscription it targets.
type queued struct {
	SubID  string    `json:"sub_id"`
	Event  Event     `json:"event"`
	Tries  int       `json:"tries"`
	NextAt time.Time `json:"next_at"`
}

type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// New opens the store at dir/events.json. A corrupt index is an error, never a
// silent reset: losing subscriptions must be visible.
func New(dir string, store *secret.Store, log func(string)) (*Server, error) {
	if store == nil {
		return nil, errors.New("events: a secret store is required")
	}
	if log == nil {
		log = func(string) {}
	}
	s := &Server{
		path: filepath.Join(dir, "events.json"), store: store, log: log,
		subs: map[string]*Sub{}, sent: map[string]time.Time{}, caps: map[string]*Capability{},
		verified: map[string]time.Time{}, wake: make(chan struct{}, 1),
	}
	s.localCallback = os.Getenv("CWL_EVENTS_LOCAL_CALLBACK") == "1"
	s.dial, s.client = webhookTransport(s.localCallback)
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// Catalog is what `events/list` returns.
func (s *Server) Catalog() []Definition {
	return []Definition{{
		Name:        TaskReady,
		Description: "A Codex task in an authorized project is waiting for this conversation: read it with task_context and answer with task_deliver.",
		Delivery:    []string{"webhook"},
		InputSchema: json.RawMessage(`{
  "type": "object",
  "properties": {
    "workspace": {"type": "string", "description": "Absolute project directory to monitor. Omit to monitor every authorized project."}
  },
  "additionalProperties": false
}`),
		PayloadSchema: json.RawMessage(`{
  "type": "object",
  "properties": {
    "task_id":    {"type": "string", "description": "Opaque id for task_context/task_deliver."},
    "authorization": {"type": "string", "description": "Short-lived, task-bound capability for THIS subscriber; pass it as the authorization argument to task_context, task_deliver and workspace tools. A task id alone does not authorize. Expires; single delivery; not transferable to another subscriber or workspace."},
    "workspace":  {"type": "string"},
    "state":      {"type": "string"},
    "created_at": {"type": "string"}
  },
  "required": ["task_id", "workspace", "state", "created_at"],
  "additionalProperties": false
}`),
	}}
}

// ServeMCP answers one events/* method. An unknown method returns
// extMethodNotFound so the HTTP layer can pass the request to the tool server.
func (s *Server) ServeMCP(ctx context.Context, method string, params json.RawMessage) (any, error) {
	// The principal comes from the already-applied authentication; ownership
	// checks compare against it, never against anything in params.
	principal := s.principalOf(ctx)
	switch method {
	case "events/list":
		var p struct {
			Cursor string `json:"cursor"`
		}
		_ = json.Unmarshal(params, &p)
		if p.Cursor != "" {
			return nil, rpcErr(-32602, "invalid_argument", "this catalog has one page")
		}
		s.noteResult(method, 0, "")
		return map[string]any{"events": s.Catalog(), "nextCursor": nil}, nil
	case "events/subscribe":
		var p SubscribeParams
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, rpcErr(-32602, "invalid_argument", "malformed events/subscribe params")
		}
		res, err := s.subscribe(ctx, p)
		if err == nil {
			s.noteResult(method, 0, res.ID)
		}
		return res, err
	case "events/unsubscribe":
		// The documented request names the event by identity (name, arguments,
		// callback URL); `id` is this server's own shorthand. Both act on the
		// same stored subscription and both are idempotent.
		var p struct {
			ID        string          `json:"id"`
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
			Delivery  struct {
				URL string `json:"url"`
			} `json:"delivery"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, rpcErr(-32602, "invalid_argument", "malformed events/unsubscribe params")
		}
		id := p.ID
		if id == "" {
			if p.Name == "" || p.Delivery.URL == "" {
				return nil, rpcErr(-32602, "invalid_argument", "events/unsubscribe needs `id`, or the `name`, `arguments` and `delivery.url` it was created with")
			}
			args, err := canonicalArgs(p.Arguments)
			if err != nil {
				return nil, rpcErr(-32602, "invalid_argument", err.Error())
			}
			id = subID(principal, p.Delivery.URL, p.Name, args)
		}
		// Only the owner can cancel; unknown/foreign ids are a no-op success.
		if !s.owns(id, principal) {
			return map[string]any{}, nil
		}
		if err := s.Unsubscribe(id); err != nil {
			return map[string]any{}, nil // idempotent: nothing left to stop
		}
		s.noteResult(method, 0, id)
		return map[string]any{}, nil
	}
	return nil, errUnknownMethod
}

// errUnknownMethod tells the HTTP layer this was not an events call.
var errUnknownMethod = errors.New("events: not an events method")

// IsUnknown reports errUnknownMethod.
func IsUnknown(err error) bool { return errors.Is(err, errUnknownMethod) }

// diagEntry is one protocol request this server saw: method, outcome code and,
// for the events methods, the subscription it acted on. No argument, no
// payload and no secret is kept, so the ring is safe to print.
type diagEntry struct {
	At     time.Time `json:"at"`
	Method string    `json:"method"`
	Code   int       `json:"code,omitempty"`
	ID     string    `json:"id,omitempty"`
	Count  int       `json:"count"`
}

// maxDiag bounds the record: a chatty host must not grow it without limit.
const maxDiag = 64

// note records one method the host sent before it was answered.
func (s *Server) note(method string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.diag {
		if s.diag[i].Method == method {
			s.diag[i].At, s.diag[i].Count = time.Now().UTC(), s.diag[i].Count+1
			return
		}
	}
	s.diag = append(s.diag, diagEntry{At: time.Now().UTC(), Method: method, Count: 1})
	if len(s.diag) > maxDiag {
		s.diag = s.diag[len(s.diag)-maxDiag:]
	}
}

// noteResult records the outcome and, for a subscription, its id.
func (s *Server) noteResult(method string, code int, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.diag {
		if s.diag[i].Method == method {
			s.diag[i].Code, s.diag[i].ID = code, id
			return
		}
	}
	s.diag = append(s.diag, diagEntry{At: time.Now().UTC(), Method: method, Code: code, ID: id, Count: 1})
	if len(s.diag) > maxDiag {
		s.diag = s.diag[len(s.diag)-maxDiag:]
	}
}

// Diagnostic is one protocol method the host sent, with the outcome it got.
// It carries no argument, no payload and no secret.
type Diagnostic struct {
	At     time.Time `json:"at"`
	Method string    `json:"method"`
	Code   int       `json:"code,omitempty"`
	ID     string    `json:"id,omitempty"`
	Count  int       `json:"count"`
}

// Diagnostics is what the host asked this server and when, oldest first.
func (s *Server) Diagnostics() []Diagnostic {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Diagnostic, len(s.diag))
	for i, d := range s.diag {
		out[i] = Diagnostic{At: d.At, Method: d.Method, Code: d.Code, ID: d.ID, Count: d.Count}
	}
	return out
}

// RPCError is a JSON-RPC error the host reads: code, message and `data.reason`.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *RPCError) Error() string { return fmt.Sprintf("%d %s", e.Code, e.Message) }

func rpcErr(code int, reason, msg string) *RPCError {
	return &RPCError{Code: code, Message: msg, Data: map[string]any{"reason": reason}}
}

// CallbackEndpointError is the documented code for a callback that failed
// verification.
const codeCallbackEndpointError = -32015

// subscribe validates, verifies and stores one subscription. Identity is
// derived from the callback URL, the event name and canonical arguments, so a
// repeated request refreshes instead of duplicating.
func (s *Server) subscribe(ctx context.Context, p SubscribeParams) (Result, error) {
	principal := s.principalOf(ctx)
	if p.Name != TaskReady {
		return Result{}, rpcErr(-32602, "unknown_event", fmt.Sprintf("no event %q; this server publishes %q", p.Name, TaskReady))
	}
	if p.Delivery.Mode != "webhook" {
		return Result{}, rpcErr(-32602, "unsupported_delivery", "only webhook delivery is supported")
	}
	args, err := canonicalArgs(p.Arguments)
	if err != nil {
		return Result{}, rpcErr(-32602, "invalid_argument", err.Error())
	}
	if _, err := parseSecret(p.Delivery.Secret); err != nil {
		return Result{}, rpcErr(-32602, "invalid_secret", err.Error())
	}
	u, err := checkURL(p.Delivery.URL)
	if err != nil {
		return Result{}, rpcErr(-32602, "invalid_callback_url", err.Error())
	}
	id := subID(principal, p.Delivery.URL, p.Name, args)

	s.mu.Lock()
	prev := s.subs[id]
	s.mu.Unlock()
	if prev == nil {
		if err := s.verify(ctx, id, p.Delivery.URL, p.Delivery.Secret); err != nil {
			return Result{}, &RPCError{Code: codeCallbackEndpointError, Message: "the callback endpoint did not verify",
				Data: map[string]any{"reason": err.Error()}}
		}
	}
	now := time.Now().UTC()
	sub := &Sub{
		ID: id, Owner: principal, Name: p.Name, Arguments: args, URL: p.Delivery.URL,
		CreatedAt: now, ExpiresAt: now.Add(subscriptionTTL), VerifiedAt: now,
	}
	if prev != nil {
		sub.CreatedAt = prev.CreatedAt
	}
	if err := s.store.Set("eventsub-"+id, p.Delivery.Secret); err != nil {
		return Result{}, rpcErr(-32603, "storage_failed", err.Error())
	}
	s.mu.Lock()
	s.subs[id] = sub
	s.mu.Unlock()
	if err := s.save(); err != nil {
		return Result{}, rpcErr(-32603, "storage_failed", err.Error())
	}
	s.log(fmt.Sprintf("events: subscription %s for %s on %s (expires %s)", id, p.Name, u.Host, sub.ExpiresAt.Format(time.RFC3339)))
	return Result{ID: id, RefreshBefore: sub.ExpiresAt.Format(time.RFC3339)}, nil
}

// Unsubscribe revokes one subscription and drops its secret and pending events.
func (s *Server) Unsubscribe(id string) error {
	s.mu.Lock()
	_, ok := s.subs[id]
	delete(s.subs, id)
	if ok {
		out := s.queue[:0]
		for _, q := range s.queue {
			if q.SubID != id {
				out = append(out, q)
			}
		}
		s.queue = out
	}
	s.mu.Unlock()
	if !ok {
		// Idempotent: the documented request repeats on retry, and a
		// subscription already gone is the state it asked for.
		return nil
	}
	// A capability outlives its subscription only until the next delivery, and
	// the host's retried unsubscribe must not leave it usable.
	s.revokeSubscription(id)
	_ = s.store.Delete("eventsub-" + id)
	if err := s.save(); err != nil {
		return err
	}
	s.log("events: subscription " + id + " revoked")
	return nil
}

// Publish queues one event to every live subscription whose filters match. The
// caller supplies a deterministic event id, so publishing the same state twice
// delivers once.
//
// Each recipient gets its own copy with its own `turn` grant: the task id names
// the task, but only a handle the task layer issued for this subscription
// authorizes reading and finishing it. A copy that has no grant (turnOf is nil,
// or the task ended) carries no `turn`, so it cannot act on the task.
func (s *Server) Publish(eventID, name string, data map[string]any) int {
	if raw, err := json.Marshal(data); err != nil || len(raw) > maxPayload {
		return 0
	}
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, dup := s.sent[eventID]; dup {
		return 0
	}
	ws, _ := data["workspace"].(string)
	taskID, _ := data["task_id"].(string)
	n := 0
	for _, sub := range s.subs {
		if sub.Name != name || now.After(sub.ExpiresAt) {
			continue
		}
		if !filterMatch(sub.Arguments, ws) {
			continue
		}
		if len(s.queue) >= maxOutbox {
			break
		}
		body := data
		// Each recipient gets its own subscriber-bound, short-lived authorization
		// for this task; the task id alone never authorizes, and the raw `turn`
		// handle is never sent. A recipient with no live task gets no grant.
		if s.turnOf != nil && taskID != "" {
			if t, ok := s.turnOf(taskID); ok && t.Handle != "" {
				// The capability carries the policy as a description only: the turn it
				// resolves to still opens its workspace with that turn's own policy, so
				// this never widens consent.
				tok, _ := s.mintCapability(sub.Owner, sub, eventID, taskID, t.Workspace, t.Handle, t.Policy, false, false, false)
				body = make(map[string]any, len(data)+1)
				for k, v := range data {
					body[k] = v
				}
				body[capabilityTokenField] = tok
			}
		}
		raw, err := json.Marshal(body)
		if err != nil || len(raw) > maxPayload {
			continue
		}
		s.queue = append(s.queue, queued{SubID: sub.ID, NextAt: now, Event: Event{
			EventID: eventID, Name: name, Timestamp: now.Format(time.RFC3339), Data: raw,
		}})
		n++
	}
	s.sent[eventID] = now
	if len(s.sent) > 4096 {
		for id, at := range s.sent {
			if now.Sub(at) > time.Hour {
				delete(s.sent, id)
			}
		}
	}
	if n > 0 {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
	return n
}

// Subscriptions lists live subscriptions without their secrets.
func (s *Server) Subscriptions() []Sub {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Sub, 0, len(s.subs))
	for _, sub := range s.subs {
		out = append(out, *sub)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

// Run delivers queued events until ctx ends. Every retry keeps the event id, so
// the receiver can deduplicate.
func (s *Server) Run(ctx context.Context) {
	for {
		entry, ok := s.next(ctx)
		if !ok {
			select {
			case <-ctx.Done():
				return
			case <-s.wake:
			case <-time.After(500 * time.Millisecond):
			}
			continue
		}
		if ctx.Err() != nil {
			return
		}
		s.attempt(ctx, entry)
	}
}

// next returns the earliest due entry and marks it in flight.
func (s *Server) next(ctx context.Context) (queued, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for i := range s.queue {
		if !s.queue[i].NextAt.After(now) {
			return s.queue[i], true
		}
	}
	return queued{}, false
}

// attempt sends one event once. Success removes it; failure schedules the next
// try or drops it after maxAttempts.
func (s *Server) attempt(ctx context.Context, q queued) {
	s.mu.Lock()
	var sub *Sub
	if live := s.subs[q.SubID]; live != nil && time.Now().Before(live.ExpiresAt) {
		copy := *live
		sub = &copy
	}
	s.mu.Unlock()
	if sub == nil {
		s.drop(q)
		return
	}
	secretText, err := s.store.Get("eventsub-" + q.SubID)
	if err != nil {
		s.log("events: subscription " + q.SubID + " lost its signing secret; dropping")
		s.drop(q)
		return
	}
	cctx, cancel := context.WithTimeout(ctx, deliveryTimeout)
	defer cancel()
	status, err := send(cctx, s.client, sub.ID, sub.URL, secretText, q.Event)
	switch {
	case err == nil && status >= 200 && status < 300:
		s.drop(q)
		s.log(fmt.Sprintf("events: %s delivered to %s", q.Event.EventID, hostOf(sub.URL)))
		return
	case status >= 300 && status < 400:
		s.log("events: callback redirected; refusing to follow")
		s.drop(q)
		return
	case err != nil:
		s.log(fmt.Sprintf("events: %s delivery failed: %v", q.Event.EventID, err))
	default:
		s.log(fmt.Sprintf("events: %s rejected with %d", q.Event.EventID, status))
	}
	s.mu.Lock()
	for i := range s.queue {
		if s.queue[i].SubID == q.SubID && s.queue[i].Event.EventID == q.Event.EventID {
			s.queue[i].Tries++
			if s.queue[i].Tries >= maxAttempts {
				s.queue = append(s.queue[:i], s.queue[i+1:]...)
			} else {
				backoff := time.Duration(1<<uint(s.queue[i].Tries)) * 2 * time.Second
				if backoff > 30*time.Second {
					backoff = 30 * time.Second
				}
				s.queue[i].NextAt = time.Now().Add(backoff)
			}
			break
		}
	}
	s.mu.Unlock()
	_ = s.save()
}

func (s *Server) drop(q queued) {
	s.mu.Lock()
	out := s.queue[:0]
	for _, e := range s.queue {
		if e.SubID != q.SubID || e.Event.EventID != q.Event.EventID {
			out = append(out, e)
		}
	}
	s.queue = out
	s.mu.Unlock()
	_ = s.save()
}

// verify sends one signed challenge and requires the same value back.
func (s *Server) verify(ctx context.Context, subID, target, secretText string) error {
	key := subID + "|" + target
	s.mu.Lock()
	at, ok := s.verified[key]
	s.mu.Unlock()
	if ok && time.Since(at) < verifyCacheTTL {
		return nil
	}
	challenge := "cwl_" + randomHex(16)
	body, err := json.Marshal(map[string]string{"type": "verification", "challenge": challenge})
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, deliveryTimeout)
	defer cancel()
	res, err := post(cctx, s.client, target, secretText, subID, "msg_verification_"+randomHex(8), body)
	if err != nil {
		return reasonOf(err)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return reasonOf(fmt.Errorf("challenge_failed: callback answered %d", res.StatusCode))
	}
	var echo struct {
		Challenge string `json:"challenge"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&echo); err != nil {
		return reasonOf(errors.New("challenge_failed: the callback did not echo the challenge"))
	}
	if subtle.ConstantTimeCompare([]byte(echo.Challenge), []byte(challenge)) != 1 {
		return reasonOf(errors.New("challenge_failed: the echoed challenge does not match"))
	}
	s.mu.Lock()
	s.verified[key] = time.Now()
	s.mu.Unlock()
	return nil
}

// reasonOf keeps the documented `data.reason` vocabulary.
func reasonOf(err error) error {
	msg := err.Error()
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("timeout")
	case strings.Contains(msg, "not public"):
		return errors.New("callback_not_public")
	default:
		return err
	}
}

// ---- delivery ----

// send posts one signed event and returns the status code.
func send(ctx context.Context, client *http.Client, subID, target, secretText string, ev Event) (int, error) {
	body, err := json.Marshal(ev)
	if err != nil {
		return 0, err
	}
	if len(body) > maxPayload {
		return 0, errors.New("event payload exceeds 256 KiB")
	}
	res, err := post(ctx, client, target, secretText, subID, ev.EventID, body)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
	return res.StatusCode, nil
}

func post(ctx context.Context, client *http.Client, target, secretText, subID, id string, body []byte) (*http.Response, error) {
	key, err := parseSecret(secretText)
	if err != nil {
		return nil, err
	}
	ts := fmt.Sprintf("%d", time.Now().Unix())
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + ts + "."))
	mac.Write(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("webhook-id", id)
	req.Header.Set("webhook-timestamp", ts)
	req.Header.Set("webhook-signature", "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	req.Header.Set("X-MCP-Subscription-Id", subID)
	return client.Do(req)
}

// webhookTransport resolves a destination once and dials the validated public
// address, so DNS rebinding cannot swap a public host for a local one; TLS
// still verifies the URL's own hostname. No proxy, no redirects.
func webhookTransport(localCallback bool) (dialFunc, *http.Client) {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, errors.New("callback hostname has no addresses")
		}
		var bad error
		for _, ip := range ips {
			if !publicAddress(ip) && !localCallback {
				bad = errors.New("callback destination is not public")
				continue
			}
			c, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
			if err == nil {
				return c, nil
			}
			bad = err
		}
		if bad == nil {
			bad = errors.New("callback destination is not public")
		}
		return nil, bad
	}
	client := &http.Client{
		Timeout:       deliveryTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			Proxy: nil, DialContext: dial,
			TLSHandshakeTimeout: 5 * time.Second, ForceAttemptHTTP2: true,
		},
	}
	if localCallback {
		// Labelled local self-test: the certificate is the test's own, so the
		// signature check (not TLS trust) is what the test verifies.
		client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	return dial, client
}

// publicAddress refuses anything that is not a globally routable unicast
// address, including the documentation and shared ranges.
func publicAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, cidr := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24",
		"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20",
	} {
		if netip.MustParsePrefix(cidr).Contains(ip) {
			return false
		}
	}
	return ip.Is4() || netip.MustParsePrefix("2000::/3").Contains(ip)
}

// checkURL requires an absolute HTTPS URL with no credentials or fragment.
func checkURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, errors.New("callback URL must be absolute")
	}
	if u.Scheme != "https" {
		return nil, errors.New("callback URL must use https")
	}
	if u.User != nil || u.Fragment != "" {
		return nil, errors.New("callback URL must not contain credentials or a fragment")
	}
	return u, nil
}

// parseSecret accepts the documented `whsec_` prefix over 24-64 key bytes.
func parseSecret(text string) ([]byte, error) {
	enc, ok := strings.CutPrefix(strings.TrimSpace(text), "whsec_")
	if !ok {
		return nil, errors.New("signing secret must start with whsec_")
	}
	key, err := base64.StdEncoding.Strict().DecodeString(enc)
	if err != nil {
		return nil, errors.New("signing secret is not base64")
	}
	if len(key) < 24 || len(key) > 64 {
		return nil, errors.New("signing secret must decode to 24-64 bytes")
	}
	return key, nil
}

// canonicalArgs normalizes the filter object so key order never creates a
// second subscription.
func canonicalArgs(raw json.RawMessage) (json.RawMessage, error) {
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return json.RawMessage(`{}`), nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, errors.New("arguments must be a JSON object")
	}
	for k := range m {
		if k != "workspace" {
			return nil, fmt.Errorf("unknown filter %q; task.ready accepts `workspace`", k)
		}
	}
	if ws, ok := m["workspace"].(string); ok && ws != "" {
		clean := filepath.Clean(ws)
		if !filepath.IsAbs(clean) {
			return nil, errors.New("workspace filter must be an absolute path")
		}
		m["workspace"] = clean
	}
	out, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// subID derives a stable identity from the authenticated principal, the
// destination, name and arguments, so two principals that subscribe to the same
// URL are two subscriptions and neither can cancel the other.
func subID(principal, target, name string, args json.RawMessage) string {
	h := sha256.New()
	h.Write([]byte(principal + "\x00" + target + "\x00" + name + "\x00"))
	h.Write(args)
	return "sub_" + hex.EncodeToString(h.Sum(nil))[:24]
}

// filterMatch applies the subscription's own filter before delivery.
func filterMatch(args json.RawMessage, workspace string) bool {
	var m struct {
		Workspace string `json:"workspace"`
	}
	if json.Unmarshal(args, &m) != nil || m.Workspace == "" {
		return true
	}
	return strings.EqualFold(filepath.Clean(m.Workspace), filepath.Clean(workspace))
}

func hostOf(raw string) string {
	if u, err := url.Parse(raw); err == nil {
		return u.Host
	}
	return "callback"
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// ---- persistence ----

type index struct {
	Spec          string               `json:"spec"`
	Subscriptions []*Sub               `json:"subscriptions"`
	Outbox        []queued             `json:"outbox"`
	Sent          map[string]time.Time `json:"sent"`
}

func (s *Server) load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := readFile(s.path)
	if err != nil || len(raw) == 0 {
		return nil
	}
	var idx index
	if err := json.Unmarshal(raw, &idx); err != nil {
		return fmt.Errorf("events: %s is unreadable: %w", s.path, err)
	}
	for _, sub := range idx.Subscriptions {
		if sub.ExpiresAt.After(time.Now()) {
			s.subs[sub.ID] = sub
		}
	}
	s.sent = idx.Sent
	if s.sent == nil {
		s.sent = map[string]time.Time{}
	}
	// Resume the outbox with one immediate retry: a restart must not lose an
	// event that never reached its callback.
	for _, q := range idx.Outbox {
		if _, ok := s.subs[q.SubID]; ok {
			q.NextAt = time.Now()
			if len(s.queue) < maxOutbox {
				s.queue = append(s.queue, q)
			}
		}
	}
	return nil
}

// save serializes the index writes. Two saves overlapping would otherwise
// rename onto the same still-open destination, which Windows refuses.
func (s *Server) save() error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	s.mu.Lock()
	idx := index{Spec: Spec, Outbox: append([]queued(nil), s.queue...), Sent: map[string]time.Time{}}
	for _, sub := range s.subs {
		idx.Subscriptions = append(idx.Subscriptions, sub)
	}
	for k, v := range s.sent {
		idx.Sent[k] = v
	}
	s.mu.Unlock()
	return writeFile(s.path, idx)
}

// principalOf names the authenticated caller that owns a subscription. The
// bearer already authorized the request; this only distinguishes one owner from
// another, so two principals never share or cancel each other's subscription.
func (s *Server) principalOf(ctx context.Context) string {
	if s.principal != nil {
		if id := s.principal(ctx); id != "" {
			return id
		}
	}
	if id := mcpserver.PrincipalFromContext(ctx); id != "" {
		return id
	}
	return "local"
}

// owns reports whether this principal owns the subscription id.
func (s *Server) owns(id, principal string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub, ok := s.subs[id]
	return ok && sub.Owner == principal
}

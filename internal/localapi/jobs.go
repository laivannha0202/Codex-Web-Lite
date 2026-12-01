package localapi

// The task job board: one entry per Codex turn that waits for a ChatGPT Web
// conversation and carries its answer back. It holds no inference; it routes.
//
// Who may act: only a caller holding the provider bearer, which is written 0600
// into the cwl state dir and never leaves this host. That is the single gate —
// no second token to remember. A task that already ended refuses every later
// push or finish, so a stale answer cannot replay into another turn.

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// ClaimTTL bounds how long an unclaimed task waits for the operator.
const ClaimTTL = 10 * time.Minute

// TaskTTL bounds one finished task's record.
const TaskTTL = 40 * time.Minute

// AnswerMaxBytes bounds the assistant text mirrored into one response.
const AnswerMaxBytes = 1 << 20

// WSTool is one native Codex tool call as the ChatGPT side asked for it.
type WSTool struct {
	CallID string          `json:"call_id"`
	Name   string          `json:"name"`
	Args   json.RawMessage `json:"arguments"`
}

// Piece is one increment of a ChatGPT answer handed back to Codex: assistant
// text, or a request to run one native tool.
type Piece struct {
	Kind string
	Text string
	Tool WSTool
}

// ParsePiece accepts one JSON object: `text`, `tool_call`, or the whole
// envelope. An empty object is refused rather than accepted as an empty answer.
func ParsePiece(raw []byte) (Piece, error) {
	var shape struct {
		Kind  string   `json:"kind"`
		Text  *string  `json:"text"`
		Tool  *WSTool  `json:"tool"`
		Tool2 *WSTool  `json:"tool_call"`
		Calls []WSTool `json:"tool_calls"`
	}
	if err := json.Unmarshal(raw, &shape); err != nil {
		// A bare JSON string is the operator pasting plain prose.
		var text string
		if json.Unmarshal(raw, &text) == nil && strings.TrimSpace(text) != "" {
			return Piece{Kind: "text", Text: text}, nil
		}
		return Piece{}, fmt.Errorf("turn is not JSON: %w", err)
	}
	p := Piece{Kind: shape.Kind}
	if shape.Text != nil {
		p.Text = *shape.Text
	}
	switch {
	case shape.Tool != nil:
		p.Tool = *shape.Tool
	case shape.Tool2 != nil:
		p.Tool = *shape.Tool2
	case len(shape.Calls) == 1:
		p.Tool = shape.Calls[0]
	case len(shape.Calls) > 1:
		return Piece{}, errors.New("send one tool_call per turn: cwl runs each call, then waits for the next")
	}
	if p.Kind == "" {
		switch {
		case p.Tool.Name != "":
			p.Kind = "tool_call"
		case p.Text != "":
			p.Kind = "text"
		default:
			return Piece{}, errors.New("turn carries no text or tool_call; nothing was accepted")
		}
	}
	switch p.Kind {
	case "text", "tool_call":
	default:
		return Piece{}, fmt.Errorf("unknown turn kind %q: use text or tool_call", p.Kind)
	}
	if p.Kind == "tool_call" {
		if p.Tool.Name == "" || p.Tool.CallID == "" {
			return Piece{}, errors.New("tool_call needs call_id and name")
		}
		if len(p.Tool.Args) == 0 {
			p.Tool.Args = json.RawMessage(`{}`)
		}
	}
	return p, nil
}

// Task is one turn as the operator's terminal sees it. Prompt is filled only
// for the operator's own claim, never in a listing.
type Task struct {
	ID        string `json:"id"`
	Owner     string `json:"owner"`
	Session   string `json:"session,omitempty"` // Codex session the turn belongs to
	Workspace string `json:"workspace"`         // absolute path, resolved at registration
	State     string `json:"state"`
	Answer    string `json:"answer,omitempty"`
	Excerpt   string `json:"prompt_excerpt"`
	Prompt    string `json:"prompt,omitempty"`
	Step      int    `json:"step"`
	Tools     int    `json:"tool_calls"`
	// TurnHandle and ToolRoot are this turn's own binding: the secret handle the
	// conversation presents as the `turn` argument, and the directory its tools
	// act on. Written once, before the prompt is rendered, and never listed.
	TurnHandle string    `json:"-"`
	ToolRoot   string    `json:"-"`
	CreatedAt  time.Time `json:"created_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	// Dispatched records whether an MCP Events subscription was actually handed
	// this task. False with a live subscription means the delivery is still in
	// the outbox, and the dashboard says so instead of claiming a dispatch.
	Dispatched bool `json:"dispatched,omitempty"`
	// DispatchNote is the one reason a dispatch did not happen, so a failure is
	// reported inside Codex instead of waiting silently for a paste.
	DispatchNote string `json:"dispatch_note,omitempty"`
	// Stage is Phase() as JSON, written by view() so every client shows the
	// same named state without re-deriving it from the storage string.
	Stage string `json:"phase,omitempty"`
}

// Phases are the explicit states one task moves through. They are what the
// dashboard and the CLI show; the internal strings (`new`, `running`, `done`,
// `delivered`, `failed`) are their storage form and stay stable so a restart
// resumes a task it never saw finish.
//
//	CREATED → QUEUED → EVENT_SENT → PROCESSING → DELIVERED → COMPLETED
//
// CANCELLED, FAILED and EXPIRED are terminal and reachable from any live phase.
// PROCESSING is set only by a real read of the task through the connector
// (`task_context`/`task_deliver`), never by a webhook response: a 2xx from the
// callback says "received", not "a model is working on it".
const (
	PhaseCreated    = "CREATED"
	PhaseQueued     = "QUEUED"
	PhaseEventSent  = "EVENT_SENT"
	PhaseProcessing = "PROCESSING"
	PhaseDelivered  = "DELIVERED"
	PhaseCompleted  = "COMPLETED"
	PhaseCancelled  = "CANCELLED"
	PhaseFailed     = "FAILED"
	PhaseExpired    = "EXPIRED"
)

// Phase is the named state of one task.
func (t Task) Phase() string {
	switch t.State {
	case "new":
		if t.Dispatched {
			return PhaseEventSent
		}
		return PhaseQueued
	case "running":
		return PhaseProcessing
	case "done":
		return PhaseCompleted
	case "delivered":
		return PhaseDelivered
	case "cancelled":
		return PhaseCancelled
	case "expired":
		return PhaseExpired
	default:
		return PhaseFailed
	}
}

// Dispatch records the outcome of announcing a task: how many subscriptions it
// reached, and — when none did — the reason the Codex turn must report.
func (b *Board) Dispatch(id string, reached int) {
	t := b.find(id)
	if t == nil {
		return
	}
	t.mu.Lock()
	t.job.Dispatched = reached > 0
	if reached == 0 {
		t.job.DispatchNote = "no live MCP Events subscription"
	} else {
		t.job.DispatchNote = ""
	}
	t.mu.Unlock()
}

// NoteDispatch records a dispatch failure the caller explains.
func (b *Board) NoteDispatch(id, note string) {
	t := b.find(id)
	if t == nil {
		return
	}
	t.mu.Lock()
	t.job.DispatchNote = note
	t.mu.Unlock()
}

// call is one native tool call waiting for Codex to run it.
type call struct {
	id      string
	callID  string
	name    string
	args    json.RawMessage
	emitted bool
}

// webTask is the live record. One task spans several tool rounds; `base` is
// where the text Codex has not seen yet begins.
type webTask struct {
	mu      sync.Mutex
	job     Task
	texts   []string
	pending []*call
	ended   bool
	base    int
}

// Profile is what the board needs from the provider. Tools is the tool list the
// turn declared, kept so the handoff prompt can name the surface honestly.
type Profile struct {
	Log   func(string)
	Tools json.RawMessage
}

// TurnView is one Codex turn distilled into what a Web conversation needs.
type TurnView struct {
	Owner     string // Codex session name or id, for the operator
	Session   string // Codex conversation id, the harness capability's binding
	Workspace string // absolute directory Codex reported for this turn
	Key       string // Codex's own turn id: a retried request reuses this task
	Prompt    string
	// Items is the same conversation the Prompt renders, kept as received so a
	// later turn that names this response as its predecessor is rendered with it.
	// Memory only, never persisted.
	Items []map[string]any
}

// Board is the task registry. One per provider process.
type Board struct {
	mu    sync.Mutex
	tasks map[string]*webTask
	// byKey indexes live turns by the id Codex reported for them, so a request
	// Codex retries (a dropped response, a reconnect) joins the task already
	// waiting for that turn instead of queueing a second paste of the same text.
	byKey map[string]string
	order []string
}

// NewBoard starts an empty registry.
func NewBoard() *Board {
	return &Board{tasks: map[string]*webTask{}, byKey: map[string]string{}}
}

// Register records a Codex turn and returns the claimable task id. A turn Codex
// asks about twice — the response timed out, the stream dropped — returns its
// existing id while it is still open, so one turn never becomes two pastes and
// one answer never lands in the other. created is false in that case.
func (b *Board) Register(p Profile, view TurnView) (id string, created bool, err error) {
	if strings.TrimSpace(view.Prompt) == "" {
		return "", false, errors.New("this turn carries no prompt text to hand over")
	}
	now := time.Now()
	t := &webTask{}
	id = "resp_" + randomID() + randomID()
	t.job = Task{
		ID: id, Owner: view.Owner, Session: view.Session, Workspace: view.Workspace, State: "new",
		Prompt: view.Prompt, Excerpt: excerpt(view.Prompt),
		CreatedAt: now, ExpiresAt: now.Add(ClaimTTL),
	}
	b.mu.Lock()
	if view.Key != "" {
		if old, ok := b.byKey[view.Key]; ok {
			if prev := b.tasks[old]; prev != nil {
				prev.mu.Lock()
				live := !prev.ended
				// A retry of a turn that ended must answer that same turn, or
				// Codex waits on a stream nobody feeds. Two shapes:
				//   - failed: the prompt now carries a fresh `turn` handle, so the
				//     text differs while the Codex turn id does not;
				//   - finished with an answer: same prompt, same answer.
				// A different prompt under a reused id and a recorded answer is a
				// genuinely new turn, so it gets its own task.
				replay := prev.job.State == "failed" ||
					(prev.job.Answer != "" && prev.job.Prompt == view.Prompt)
				prev.mu.Unlock()
				if live || replay {
					b.mu.Unlock()
					if p.Log != nil {
						p.Log(fmt.Sprintf("turn %s is already task %s: Codex retried it, so one paste answers both", view.Key, old))
					}
					return old, false, nil
				}
			}
			delete(b.byKey, view.Key)
		}
		b.byKey[view.Key] = id
	}
	b.tasks[id] = t
	b.order = append(b.order, id)
	if len(b.order) > 200 {
		b.order = append([]string(nil), b.order[len(b.order)-200:]...)
		keep := make(map[string]bool, len(b.order))
		for _, old := range b.order {
			keep[old] = true
		}
		for old := range b.tasks {
			if !keep[old] {
				delete(b.tasks, old)
			}
		}
		for key, old := range b.byKey {
			if !keep[old] {
				delete(b.byKey, key)
			}
		}
	}
	b.mu.Unlock()
	if p.Log != nil {
		p.Log(fmt.Sprintf("task %s waiting for a ChatGPT Web handoff (owner %q, workspace %q)", id, view.Owner, view.Workspace))
	}
	return id, true, nil
}

// Tasks lists tasks, oldest first, without prompt text.
func (b *Board) Tasks() []Task {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Task, 0, len(b.order))
	for _, id := range b.order {
		if t := b.tasks[id]; t != nil {
			out = append(out, t.view(false))
		}
	}
	return out
}

// Task returns one task without prompt text.
func (b *Board) Task(id string) (Task, bool) {
	t := b.find(id)
	if t == nil {
		return Task{}, false
	}
	return t.view(false), true
}

// Claim hands the full prompt to the operator.
func (b *Board) Claim(id string) (Task, error) {
	t := b.find(id)
	if t == nil {
		return Task{}, b.missing(id)
	}
	return t.view(true), nil
}

// Push accepts one piece from the operator's conversation.
func (b *Board) Push(id string, p Piece) (Task, error) {
	t := b.find(id)
	if t == nil {
		return Task{}, b.missing(id)
	}
	if err := t.apply(p); err != nil {
		return Task{}, err
	}
	return t.view(false), nil
}

// Finish ends the turn: it delivers the queued text and completes the
// response, or fails it with the operator's reason.
func (b *Board) Finish(id, reason string) (Task, error) {
	t := b.find(id)
	if t == nil {
		return Task{}, b.missing(id)
	}
	t.finish(reason)
	return t.view(false), nil
}

// Cancel ends a task by id (dashboard emergency stop).
func (b *Board) Cancel(id, reason string) bool {
	t := b.find(id)
	if t == nil {
		return false
	}
	t.finish(reason)
	return true
}

// Texts hands over the text pieces not yet delivered to Codex and marks them
// delivered. One task spans several rounds; a round answered by a tool call
// must not have its prose replayed in the next one.
func (b *Board) Texts(id string) []string {
	t := b.find(id)
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.base > len(t.texts) {
		t.base = len(t.texts)
	}
	out := append([]string(nil), t.texts[t.base:]...)
	t.base = len(t.texts)
	return out
}

// Claimed returns the snapshot plus the tool calls Codex must run now.
func (b *Board) Claimed(id string) (Task, []*call) {
	t := b.find(id)
	if t == nil {
		return Task{}, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []*call
	for _, c := range t.pending {
		if !c.emitted {
			c.emitted = true
			out = append(out, c)
		}
	}
	// This round is answered by the tool calls themselves; the text that came
	// with them belongs to it and must not reopen the next round. With no call
	// there is no round, so unseen prose stays unseen for the next drain.
	if len(out) > 0 {
		t.base = len(t.texts)
	}
	return t.job, out
}

// WorkspaceOf is the directory this turn's session reported, or "".
func (b *Board) WorkspaceOf(id string) string {
	if t := b.find(id); t != nil {
		t.mu.Lock()
		defer t.mu.Unlock()
		return t.job.Workspace
	}
	return ""
}

// Delivered marks that Codex received the answer.
func (b *Board) Delivered(id string) {
	if t := b.find(id); t != nil {
		t.mu.Lock()
		if t.job.State == "done" {
			t.job.State = "delivered"
		}
		t.mu.Unlock()
	}
}

func (b *Board) find(id string) *webTask {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.tasks[id]
}

// OpenFor returns the live turn belonging to one Codex session: the oldest one
// that has not ended. It is how the harness binds a capability to the session
// that asked, instead of to whichever task happened to be first on the board.
func (b *Board) OpenFor(session string) (Task, bool) {
	if session == "" {
		return Task{}, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, id := range b.order {
		t := b.tasks[id]
		if t == nil {
			continue
		}
		t.mu.Lock()
		job, ended := t.job, t.ended
		t.mu.Unlock()
		if !ended && job.Session == session {
			job.Prompt = ""
			return job, true
		}
	}
	return Task{}, false
}

func (b *Board) missing(id string) error {
	return fmt.Errorf("no task %q is open: it may have finished or expired; run `cwl web tasks`", id)
}

// apply folds one Web piece into the Codex turn.
func (t *webTask) apply(p Piece) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ended {
		return errors.New("this task has already finished; Codex asks again for a new one")
	}
	if p.Text != "" {
		t.texts = append(t.texts, p.Text)
		t.job.Answer = appendCapped(t.job.Answer, p.Text, AnswerMaxBytes)
	}
	if p.Tool.Name != "" {
		for _, old := range t.pending {
			if old.callID == p.Tool.CallID {
				return fmt.Errorf("call_id %q was already queued; each call runs once", p.Tool.CallID)
			}
		}
		t.pending = append(t.pending, &call{
			id: "fc_" + randomID(), callID: p.Tool.CallID, name: p.Tool.Name, args: p.Tool.Args,
		})
		t.job.Step++
	}
	t.job.Tools = len(t.pending)
	t.job.State = "running"
	t.job.ExpiresAt = time.Now().Add(ClaimTTL)
	return nil
}

// finish closes the turn exactly once.
func (t *webTask) finish(reason string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ended {
		return
	}
	t.ended = true
	t.job.ExpiresAt = time.Now().Add(TaskTTL)
	if strings.TrimSpace(t.job.Answer) == "" {
		t.job.State = "failed"
		if reason == "" {
			reason = "the ChatGPT Web turn ended without an answer"
		}
		t.job.Answer = reason
		return
	}
	t.job.State = "done"
}

func (t *webTask) view(replay bool) Task {
	t.mu.Lock()
	defer t.mu.Unlock()
	v := t.job
	v.Stage = v.Phase()
	if !replay {
		v.Prompt = ""
	}
	return v
}

func excerpt(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

func appendCapped(s, add string, n int) string {
	if len(s) >= n {
		return s
	}
	s += add
	if len(s) > n {
		s = s[:n]
	}
	return s
}

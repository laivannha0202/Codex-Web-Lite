package mcpserver

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/approval"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// syncBuffer is a bytes.Buffer that the engine writes while the test reads.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// console is a test double for the operator terminal: prompts are captured and
// answers are written by the test.
type console struct {
	eng  *approval.Engine
	w    *io.PipeWriter
	out  *syncBuffer
	last string // id of the prompt already handed out
}

func newConsole(t *testing.T) *console {
	t.Helper()
	pr, pw := io.Pipe()
	out := &syncBuffer{}
	c := &console{eng: approval.New(pr, out), w: pw, out: out}
	t.Cleanup(func() { c.eng.Close(); pw.Close() })
	return c
}

// awaitID returns the id of a prompt block the test has not seen yet, so a
// second call waits for its own prompt instead of re-reading the first.
func (c *console) awaitID(t *testing.T) string {
	t.Helper()
	const marker = "cwl approval required   ["
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		text := c.out.String()
		if i := strings.LastIndex(text, marker); i >= 0 {
			rest := text[i+len(marker):]
			if j := strings.IndexByte(rest, ']'); j == len(approval.NewID()) {
				if id := rest[:j]; id != c.last {
					c.last = id
					return id
				}
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("no new approval prompt appeared")
	return ""
}

func (c *console) answer(t *testing.T, line string) {
	t.Helper()
	if _, err := c.w.Write([]byte(line + "\n")); err != nil {
		t.Fatal(err)
	}
}

// callAsync runs one tool call in the background, so the test can answer its
// approval prompt while it waits.
func callAsync(cs *mcp.ClientSession, name string, args map[string]any) <-chan *mcp.CallToolResult {
	ch := make(chan *mcp.CallToolResult, 1)
	go func() {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			ch <- &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}
			return
		}
		ch <- res
	}()
	return ch
}

func waitResult(t *testing.T, ch <-chan *mcp.CallToolResult) *mcp.CallToolResult {
	t.Helper()
	select {
	case res := <-ch:
		return res
	case <-time.After(8 * time.Second):
		t.Fatal("call never returned")
		return nil
	}
}

// TestLocalOperatorApprovesWrite is the ChatGPT Web path: the client cannot
// elicit, a human types the answer on the console, the write happens.
func TestLocalOperatorApprovesWrite(t *testing.T) {
	w := testWorkspace(t, workspace.Policy{Write: true})
	c := newConsole(t)
	cs := connect(t, w, nil, c.eng)

	ch := callAsync(cs, "write_file", map[string]any{"path": "ok.txt", "content": "MCP WRITE OK"})
	id := c.awaitID(t)
	c.answer(t, "y "+id)
	res := waitResult(t, ch)
	if res.IsError {
		t.Fatalf("approved write refused: %s", text(res))
	}
	b, err := os.ReadFile(filepath.Join(w.Root, "ok.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "MCP WRITE OK" {
		t.Fatalf("file content: %q", b)
	}
}

// TestLocalOperatorDeniesWrite proves a refusal never reaches the filesystem.
func TestLocalOperatorDeniesWrite(t *testing.T) {
	w := testWorkspace(t, workspace.Policy{Write: true})
	c := newConsole(t)
	cs := connect(t, w, nil, c.eng)

	ch := callAsync(cs, "write_file", map[string]any{"path": "no.txt", "content": "x"})
	c.answer(t, "n "+c.awaitID(t))
	res := waitResult(t, ch)
	if !res.IsError || !strings.Contains(text(res), "declined") {
		t.Fatalf("deny: %v %s", res.IsError, text(res))
	}
	if _, err := os.Stat(filepath.Join(w.Root, "no.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("denied write created the file")
	}
}

// TestLocalApprovalTimesOut covers the tunnel-deadline guard: the call ends
// refused, well before the transport gives up.
func TestLocalApprovalTimesOut(t *testing.T) {
	old := approvalWindow
	approvalWindow = 300 * time.Millisecond
	t.Cleanup(func() { approvalWindow = old })

	w := testWorkspace(t, workspace.Policy{Write: true})
	c := newConsole(t)
	cs := connect(t, w, nil, c.eng)

	res := waitResult(t, callAsync(cs, "write_file", map[string]any{"path": "late.txt", "content": "x"}))
	if !res.IsError || !strings.Contains(text(res), "not approved") {
		t.Fatalf("timeout: %v %s", res.IsError, text(res))
	}
	if _, err := os.Stat(filepath.Join(w.Root, "late.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("timed-out write created the file")
	}
	if n := len(c.eng.List()); n != 0 {
		t.Fatalf("%d approvals left pending after timeout", n)
	}
}

// TestLocalApprovalReplayIsRefused covers a second "y" for the same id.
func TestLocalApprovalReplayIsRefused(t *testing.T) {
	w := testWorkspace(t, workspace.Policy{Write: true})
	c := newConsole(t)
	cs := connect(t, w, nil, c.eng)

	ch := callAsync(cs, "write_file", map[string]any{"path": "once.txt", "content": "1"})
	id := c.awaitID(t)
	c.answer(t, "y "+id)
	if res := waitResult(t, ch); res.IsError {
		t.Fatalf("first write: %s", text(res))
	}
	// The id is retired: replaying it approves nothing.
	c.answer(t, "y "+id)
	time.Sleep(50 * time.Millisecond)
	if n := len(c.eng.List()); n != 0 {
		t.Fatalf("%d requests revived by replay", n)
	}
}

// TestLocalApprovalIsBoundToArguments covers a second call with different
// content: it must queue its own request, never inherit the first decision.
func TestLocalApprovalIsBoundToArguments(t *testing.T) {
	w := testWorkspace(t, workspace.Policy{Write: true})
	c := newConsole(t)
	cs := connect(t, w, nil, c.eng)

	ch := callAsync(cs, "write_file", map[string]any{"path": "bound.txt", "content": "one"})
	id := c.awaitID(t)
	c.answer(t, "y "+id)
	if res := waitResult(t, ch); res.IsError {
		t.Fatalf("first write: %s", text(res))
	}

	ch = callAsync(cs, "write_file", map[string]any{"path": "bound.txt", "content": "two"})
	second := c.awaitID(t)
	if second == id {
		t.Fatal("second identical-looking request reused the answered id")
	}
	c.answer(t, "n "+second)
	if res := waitResult(t, ch); !res.IsError {
		t.Fatal("denied second write ran")
	}
	if b, err := os.ReadFile(filepath.Join(w.Root, "bound.txt")); err != nil || string(b) != "one" {
		t.Fatalf("file after denial: %q %v", b, err)
	}
}

// TestConcurrentApprovalsStaySeparate proves two waiting calls need their own
// answers and that answering one does not release the other.
func TestConcurrentApprovalsStaySeparate(t *testing.T) {
	w := testWorkspace(t, workspace.Policy{Write: true})
	c := newConsole(t)
	cs := connect(t, w, nil, c.eng)

	a := callAsync(cs, "write_file", map[string]any{"path": "a.txt", "content": "a"})
	b := callAsync(cs, "write_file", map[string]any{"path": "b.txt", "content": "b"})
	deadline := time.Now().Add(5 * time.Second)
	for len(c.eng.List()) != 2 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	list := c.eng.List()
	if len(list) != 2 {
		t.Fatalf("pending approvals: %d, want 2", len(list))
	}
	for _, r := range list {
		if r.Detail == "a.txt" {
			c.answer(t, "y "+r.ID)
		}
	}
	if res := waitResult(t, a); res.IsError {
		t.Fatalf("approved write a: %s", text(res))
	}
	time.Sleep(150 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(w.Root, "b.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unapproved write b ran")
	}
	for _, r := range c.eng.List() {
		c.answer(t, "n "+r.ID)
	}
	if res := waitResult(t, b); !res.IsError {
		t.Fatal("denied write b ran")
	}
}

// TestNonInteractiveRuntimeFailsClosed is the headless case: writes and exec
// enabled, no console, so every side effect is refused and named as such.
func TestNonInteractiveRuntimeFailsClosed(t *testing.T) {
	w := testWorkspace(t, workspace.Policy{Write: true, Exec: true})
	cs := connect(t, w, nil, nil)
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"write_file", map[string]any{"path": "z.txt", "content": "x"}},
		{"run_command", map[string]any{"command": "echo SHOULD_NOT_RUN"}},
	} {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tc.tool, Arguments: tc.args})
		if err != nil {
			continue // a protocol-level refusal is also a refusal
		}
		if !res.IsError || !strings.Contains(text(res), "approval") {
			t.Fatalf("%s: %v %s", tc.tool, res.IsError, text(res))
		}
	}
	if _, err := os.Stat(filepath.Join(w.Root, "z.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("write ran with no approver")
	}
}

// TestElicitationCapableClientIsStillAsked proves the native path did not
// become an auto-approve: a capable client that declines blocks the write.
func TestElicitationCapableClientIsStillAsked(t *testing.T) {
	w := testWorkspace(t, workspace.Policy{Write: true})
	c := newConsole(t)
	deny := false
	cs := connectServer(t, New(w, Version, c.eng), &deny)
	res := call(t, cs, "write_file", map[string]any{"path": "p.txt", "content": "x"})
	if !res.IsError || !strings.Contains(text(res), "declined") {
		t.Fatalf("elicitation decline: %v %s", res.IsError, text(res))
	}
	if len(c.eng.List()) != 0 {
		t.Fatal("a capable client's request also reached the local console")
	}
}

// TestStaleAnswerStateIsRefused covers the replay guard in the elicitation
// path: an answer whose requestState does not match this operation is refused.
func TestStaleAnswerStateIsRefused(t *testing.T) {
	e := sideEffect{tool: "write_file", action: "write this file", target: "a.txt", bind: []any{"write_file", "a.txt", "one"}}
	state := approval.Digest(e.bind...)
	if !stateMatches(state, state) {
		t.Fatal("matching state rejected")
	}
	if stateMatches(state, approval.Digest("write_file", "a.txt", "two")) {
		t.Fatal("answer for different content accepted")
	}
	if stateMatches(state, "") {
		t.Fatal("answer with no state accepted")
	}
}

// TestCancelWhilePendingWithdraws is the cancellation path: the call ends and
// the request it left behind cannot be approved later.
func TestCancelWhilePendingWithdraws(t *testing.T) {
	old := approvalWindow
	approvalWindow = 10 * time.Second
	t.Cleanup(func() { approvalWindow = old })

	w := testWorkspace(t, workspace.Policy{Write: true})
	c := newConsole(t)
	cs := connect(t, w, nil, c.eng)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan *mcp.CallToolResult, 1)
	go func() {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "write_file", Arguments: map[string]any{"path": "c.txt", "content": "x"}})
		if err != nil {
			res = &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}
		}
		done <- res
	}()
	id := c.awaitID(t)
	cancel()
	res := waitResult(t, done)
	if !res.IsError {
		t.Fatalf("cancelled call ran: %s", text(res))
	}
	deadline := time.Now().Add(3 * time.Second)
	for len(c.eng.List()) != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	c.answer(t, "y "+id) // too late either way
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(w.Root, "c.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cancelled call wrote the file")
	}
}

// TestTrustedCommandNeedsContainment is the consent rule: a trusted root's
// commands run unattended only inside real OS containment. Without it a command
// has the operator's whole rights, so it fails closed when nobody can answer.
func TestTrustedCommandNeedsContainment(t *testing.T) {
	ctx := context.Background()
	req := &mcp.CallToolRequest{}
	cmd := sideEffect{tool: "run_command", action: "run this command", target: "echo hi"}

	// No containment, no console: the call is refused, never run.
	b := &bindings{trust: Trust{Trusted: true, Contained: false}}
	if _, ok := confirm(ctx, req, b, cmd); ok {
		t.Fatal("an uncontained command ran on trust alone")
	}

	// Contained: the standing consent covers it, no human needed.
	b = &bindings{trust: Trust{Trusted: true, Contained: true}}
	if _, ok := confirm(ctx, req, b, cmd); !ok {
		t.Fatal("a contained command was refused on a trusted root")
	}

	// A write is not a command and keeps the plain trusted rule.
	b = &bindings{trust: Trust{Trusted: true}}
	if _, ok := confirm(ctx, req, b, sideEffect{tool: "write_file", action: "write this file"}); !ok {
		t.Fatal("a trusted write was refused")
	}
}

// TestManualApprovalIsAskedOncePerToolKind: with the harness's manual policy a
// 40-file refactor is one answer, not forty. The first write asks, the operator
// says yes, and the next writes of that kind run without a second question.
func TestManualApprovalIsAskedOncePerToolKind(t *testing.T) {
	remembered := map[string]bool{}
	var mu sync.Mutex
	has := func(tool string) bool { mu.Lock(); defer mu.Unlock(); return remembered[tool] }
	remember := func(tool string) { mu.Lock(); remembered[tool] = true; mu.Unlock() }

	w := testWorkspace(t, workspace.Policy{Write: true})
	c := newConsole(t)
	srv := NewTaskServer(w, Version, c.eng, Trust{Remembered: has, Remember: remember})
	cs := connectServer(t, srv, nil)

	first := callAsync(cs, "write_file", map[string]any{"path": "a.txt", "content": "one"})
	c.answer(t, "y "+c.awaitID(t))
	if res := waitResult(t, first); res.IsError {
		t.Fatalf("the approved write was refused: %s", text(res))
	}
	// No prompt may appear for these: the answer above already covers the kind.
	for _, name := range []string{"b.txt", "c.txt"} {
		res := waitResult(t, callAsync(cs, "write_file", map[string]any{"path": name, "content": "more"}))
		if res.IsError {
			t.Fatalf("%s was refused after one approval: %s", name, text(res))
		}
	}
	if got := c.out.String(); strings.Count(got, "cwl approval required") != 1 {
		t.Fatalf("the operator was asked %d times for one kind of side effect:\n%s",
			strings.Count(got, "cwl approval required"), got)
	}
	if !has("write_file") {
		t.Fatal("the standing answer was not recorded")
	}
}

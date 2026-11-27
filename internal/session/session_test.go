package session_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/codex"
	"github.com/laivannha0202/codex-web-lite/internal/session"
)

// fakeServer builds the deterministic stand-in app-server once per test binary.
var fakePath string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "cwl-fake-")
	if err != nil {
		panic(err)
	}
	fakePath = filepath.Join(dir, "fake-app-server")
	if runtime.GOOS == "windows" {
		fakePath += ".exe"
	}
	build := exec.Command("go", "build", "-o", fakePath, "../testdata/fakeapp")
	build.Env = os.Environ()
	if out, err := build.CombinedOutput(); err != nil {
		panic("build fake app-server: " + err.Error() + "\n" + string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// fakeEnv is a child environment carrying FAKE_MODE plus a scrubbed parent env.
func fakeEnv(mode string) []string {
	env := []string{"FAKE_MODE=" + mode, codex.EnvAccessToken + "=test-token"}
	for _, k := range []string{"PATH", "SYSTEMROOT", "TEMP", "TMP", "HOME", "USERPROFILE", "GOCACHE", "GOMODCACHE", "GOPATH"} {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func openFake(t *testing.T, mode string, ap session.Approver, tr session.TokenRefresher) *session.Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	c, err := session.OpenWith(ctx, fakePath, []string{"app-server"}, fakeEnv(mode), t.TempDir(), ap, tr)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

type collector struct {
	mu     sync.Mutex
	events []session.Event
}

func drain(t *testing.T, turn *session.Turn) *collector {
	t.Helper()
	col := &collector{}
	done := make(chan struct{})
	go func() {
		for ev := range turn.Events {
			col.mu.Lock()
			col.events = append(col.events, ev)
			col.mu.Unlock()
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("turn events did not terminate")
	}
	return col
}

func (c *collector) text() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b strings.Builder
	for _, e := range c.events {
		if e.Kind == session.EventText {
			b.WriteString(e.Text)
		}
	}
	return b.String()
}

func (c *collector) terminal() session.Event {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := len(c.events) - 1; i >= 0; i-- {
		if c.events[i].Kind == session.EventTurnDone {
			return c.events[i]
		}
	}
	return session.Event{}
}

// TestTurnStreamsTextAndCompletes covers the happy path: initialize, thread,
// turn, deltas in order, authoritative completed status.
func TestTurnStreamsTextAndCompletes(t *testing.T) {
	c := openFake(t, "", nil, nil)
	ctx := context.Background()
	thread, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake", Cwd: t.TempDir(), ApprovalPolicy: "never", Sandbox: "read-only"})
	if err != nil {
		t.Fatalf("thread: %v", err)
	}
	if thread != "thr_fake" {
		t.Fatalf("thread id = %s", thread)
	}
	turn, err := c.StartTurn(ctx, "hi", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	col := drain(t, turn)
	if got := col.text(); got != "Hello world" {
		t.Fatalf("streamed text = %q", got)
	}
	if st := col.terminal().Status; st != "completed" {
		t.Fatalf("terminal status = %q", st)
	}
	// Reasoning summaries are surfaced; raw reasoning text is never requested.
	var sawReasoning bool
	for _, e := range col.events {
		if e.Kind == session.EventReasoning && strings.Contains(e.Text, "thinking") {
			sawReasoning = true
		}
	}
	if !sawReasoning {
		t.Fatal("reasoning summary delta not surfaced")
	}
}

// TestFailedTurnIsNotSuccess covers turn/completed with status failed.
func TestFailedTurnIsNotSuccess(t *testing.T) {
	c := openFake(t, "fail", nil, nil)
	ctx := context.Background()
	if _, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake"}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	turn, err := c.StartTurn(ctx, "hi", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	col := drain(t, turn)
	term := col.terminal()
	if term.Status != "failed" {
		t.Fatalf("status = %q", term.Status)
	}
	if !strings.Contains(term.TurnErr, "usage_limit") {
		t.Fatalf("error not preserved: %q", term.TurnErr)
	}
}

// TestApprovalDecisionReachesServer covers the round trip of a command approval
// answer into the child process.
func TestApprovalDecisionReachesServer(t *testing.T) {
	ap := &fakeApprover{command: "decline"}
	c := openFake(t, "approval", ap, nil)
	ctx := context.Background()
	if _, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake"}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	turn, err := c.StartTurn(ctx, "clean up", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	col := drain(t, turn)
	if ap.calls() == 0 {
		t.Fatal("approval was never requested from the client")
	}
	if col.terminal().Status != "completed" {
		t.Fatalf("status = %q (a declined command still completes the turn)", col.terminal().Status)
	}
	ap.mu.Lock()
	got := ap.lastCommand
	ap.mu.Unlock()
	if got.Command != "rm -rf build" || got.Cwd != "/tmp/proj" {
		t.Fatalf("approval payload = %+v (destructive command must be shown verbatim)", got)
	}
}

// TestUnknownServerRequestRefusedByClient verifies the client answers an
// unsupported server request with an error instead of granting anything.
func TestUnknownServerRequestRefusedByClient(t *testing.T) {
	c := openFake(t, "unknown-request", nil, nil)
	ctx := context.Background()
	if _, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake"}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	turn, err := c.StartTurn(ctx, "hi", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	col := drain(t, turn)
	var sawWarning bool
	for _, e := range col.events {
		if e.Kind == session.EventWarning && strings.Contains(e.Text, "refused server request: totally/newMethod") {
			sawWarning = true
		}
	}
	if !sawWarning {
		t.Fatalf("unsupported server request not surfaced: %+v", col.events)
	}
	if col.terminal().Status != "completed" {
		t.Fatalf("status = %q", col.terminal().Status)
	}
}

// TestTokenRefreshRoundTrip covers the external-token refresh server request.
func TestTokenRefreshRoundTrip(t *testing.T) {
	tr := &fakeTokens{token: "new-token"}
	c := openFake(t, "refresh", nil, tr)
	ctx := context.Background()
	if _, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake"}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	turn, err := c.StartTurn(ctx, "hi", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	col := drain(t, turn)
	if tr.count() != 1 {
		t.Fatalf("refresh calls = %d", tr.count())
	}
	if !strings.Contains(col.text(), "refreshed") {
		t.Fatalf("text after refresh = %q", col.text())
	}
}

// TestModelList covers model/list decoding.
func TestModelList(t *testing.T) {
	c := openFake(t, "", nil, nil)
	models, err := c.Models(context.Background())
	if err != nil {
		t.Fatalf("models: %v", err)
	}
	if len(models) != 1 || models[0].ID != "gpt-fake" {
		t.Fatalf("models = %+v", models)
	}
}

// TestInterrupt covers turn/interrupt producing an interrupted terminal status.
func TestInterrupt(t *testing.T) {
	c := openFake(t, "slow", nil, nil)
	ctx := context.Background()
	if _, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake"}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	turn, err := c.StartTurn(ctx, "hi", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	if err := c.Interrupt(ctx, turn.ID); err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	col := drain(t, turn)
	if st := col.terminal().Status; st != "interrupted" {
		t.Fatalf("status = %q", st)
	}
}

// TestChildDeathIsNotSuccess covers the process exiting mid-turn.
func TestChildDeathIsNotSuccess(t *testing.T) {
	c := openFake(t, "eof", nil, nil)
	ctx := context.Background()
	if _, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake"}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	turn, err := c.StartTurn(ctx, "hi", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	var last session.Event
	var sawTerminal bool
	for ev := range turn.Events {
		if ev.Kind == session.EventTurnDone {
			last, sawTerminal = ev, true
		}
	}
	select {
	case <-turn.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("turn did not close after child exit")
	}
	if sawTerminal && last.Status == "completed" {
		t.Fatalf("child death reported as completed: %+v", last)
	}
}

type fakeApprover struct {
	mu          sync.Mutex
	decision    string
	command     string
	n           int
	lastCommand session.CommandApproval
}

func (f *fakeApprover) ApproveCommand(ctx context.Context, req session.CommandApproval) string {
	f.mu.Lock()
	f.n++
	f.lastCommand = req
	d := f.decision
	f.mu.Unlock()
	if req.Command == "" {
		return "decline"
	}
	return d
}

func (f *fakeApprover) ApproveFileChange(ctx context.Context, req session.FileChangeApproval) string {
	return "decline"
}

func (f *fakeApprover) RequestUserInput(ctx context.Context, req session.UserInputRequest) (map[string][]string, error) {
	return nil, nil
}

func (f *fakeApprover) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}

type fakeTokens struct {
	mu    sync.Mutex
	token string
	n     int
}

func (f *fakeTokens) RefreshTokens(ctx context.Context, prev string) (string, string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	return f.token, "acct-x", "plus", nil
}

func (f *fakeTokens) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}

// TestRawJSONPreserved ensures the CLI-facing item decode keeps the command as
// the server sent it, with no re-quoting.
func TestRawJSONPreserved(t *testing.T) {
	raw := json.RawMessage(`{"id":"c1","type":"commandExecution","command":"echo \"a b\" && ls","cwd":"/x","status":"completed","exitCode":0}`)
	var item struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal(raw, &item); err != nil {
		t.Fatal(err)
	}
	if item.Command != `echo "a b" && ls` {
		t.Fatalf("command = %q", item.Command)
	}
}

// TestDeltaBeforeStartResponseIsBound is the regression for notifications that
// arrive before the turn/start response: they belong to this turn and must not
// be dropped as stale.
func TestDeltaBeforeStartResponseIsBound(t *testing.T) {
	c := openFake(t, "early", nil, nil)
	ctx := context.Background()
	if _, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake"}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	turn, err := c.StartTurn(ctx, "hi", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	col := drain(t, turn)
	if got := col.text(); got != "early after" {
		t.Fatalf("streamed text = %q (a pre-response delta was lost)", got)
	}
}

// TestStaleNotificationsAreDropped is the regression for a foreign thread or an
// already-finished turn leaking into a new turn's transcript.
func TestStaleNotificationsAreDropped(t *testing.T) {
	c := openFake(t, "stale", nil, nil)
	ctx := context.Background()
	if _, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake"}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	turn, err := c.StartTurn(ctx, "hi", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	col := drain(t, turn)
	text := col.text()
	if strings.Contains(text, "STALE-THREAD") {
		t.Fatalf("a foreign thread's delta reached this turn: %q", text)
	}
	if !strings.Contains(text, "fresh") {
		t.Fatalf("text = %q", text)
	}
	if st := col.terminal().Status; st != "completed" {
		t.Fatalf("terminal status = %q (a foreign turn/completed ended this turn)", st)
	}
}

// TestStaleTurnAfterStartIsDropped covers the same-thread stale turn once the
// start response is known: unknown ids and their terminal events are refused.
// A delta that arrives *before* the response cannot be told apart from the real
// one, so it is bound by its own id; see docs/AUDIT.md.
func TestStaleTurnAfterStartIsDropped(t *testing.T) {
	c := openFake(t, "stale-late", nil, nil)
	ctx := context.Background()
	if _, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake"}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	turn, err := c.StartTurn(ctx, "hi", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	col := drain(t, turn)
	text := col.text()
	if strings.Contains(text, "STALE-TURN") {
		t.Fatalf("a stale turn's delta reached this turn: %q", text)
	}
	if text != "fresh" {
		t.Fatalf("text = %q", text)
	}
	if st := col.terminal().Status; st != "completed" {
		t.Fatalf("terminal status = %q", st)
	}
}

// TestSlowConsumerKeepsEveryCriticalEvent is the regression for silent drops:
// assistant text and command output must all arrive even when the consumer lags.
func TestSlowConsumerKeepsEveryCriticalEvent(t *testing.T) {
	c := openFake(t, "burst", nil, nil)
	ctx := context.Background()
	if _, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake"}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	turn, err := c.StartTurn(ctx, "hi", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	text, out, n, status := 0, 0, 0, ""
	for ev := range turn.Events {
		n++
		switch ev.Kind {
		case session.EventText:
			text += len(ev.Text)
		case session.EventOutput:
			out += len(ev.Text)
		case session.EventTurnDone:
			status = ev.Status
		}
		if n%500 == 0 {
			time.Sleep(5 * time.Millisecond) // a lagging terminal
		}
	}
	if text != 4000 {
		t.Fatalf("assistant text bytes = %d, want 4000 (deltas were dropped)", text)
	}
	if out != 500 {
		t.Fatalf("command output bytes = %d, want 500 (output was dropped)", out)
	}
	if status != "completed" {
		t.Fatalf("terminal status = %q", status)
	}
}

// TestOptionalEventsShedUnderBackpressure keeps progress events (reasoning
// summaries) optional while the turn still completes correctly.
func TestOptionalEventsShedUnderBackpressure(t *testing.T) {
	c := openFake(t, "reasoning-burst", nil, nil)
	ctx := context.Background()
	if _, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake"}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	turn, err := c.StartTurn(ctx, "hi", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	var (
		n          int
		warned     bool
		status     string
		reasonings int
	)
	for ev := range turn.Events {
		n++
		switch ev.Kind {
		case session.EventReasoning:
			reasonings++
		case session.EventWarning:
			if strings.Contains(ev.Text, "dropped") {
				warned = true
			}
		case session.EventTurnDone:
			status = ev.Status
		}
		if n == 50 {
			time.Sleep(300 * time.Millisecond) // stall long enough to overflow the queue
		}
	}
	if status != "completed" {
		t.Fatalf("terminal status = %q", status)
	}
	if reasonings >= 2000 {
		t.Skipf("consumer kept up (%d reasoning events); the drop path was not exercised", reasonings)
	}
	if !warned {
		t.Fatalf("optional events were dropped (%d retained) without telling the operator", reasonings)
	}
}

// TestTerminalEventExactlyOnce covers a duplicated turn/completed and deltas
// after the terminal event.
func TestTerminalEventExactlyOnce(t *testing.T) {
	c := openFake(t, "double", nil, nil)
	ctx := context.Background()
	if _, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake"}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	turn, err := c.StartTurn(ctx, "hi", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	col := drain(t, turn)
	terms := 0
	for _, ev := range col.events {
		if ev.Kind == session.EventTurnDone {
			terms++
			if ev.Status != "completed" {
				t.Fatalf("second terminal overwrote the first: %q", ev.Status)
			}
		}
	}
	if terms != 1 {
		t.Fatalf("terminal events = %d, want 1", terms)
	}
	if strings.Contains(col.text(), "LATE") {
		t.Fatal("text after the terminal event reached the transcript")
	}
}

// TestConcurrentStartTurnRefused covers a second StartTurn overwriting the
// active turn.
func TestConcurrentStartTurnRefused(t *testing.T) {
	c := openFake(t, "slow", nil, nil)
	ctx := context.Background()
	if _, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake"}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	first, err := c.StartTurn(ctx, "one", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	if _, err := c.StartTurn(ctx, "two", session.Options{}); err == nil {
		t.Fatal("a second concurrent turn was accepted")
	}
	if err := c.Interrupt(ctx, first.ID); err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	drain(t, first)
}

// TestConcurrentCloseIsSafe covers double Close while a turn is live: no panic,
// no send-on-closed-channel, and the turn still ends.
func TestConcurrentCloseIsSafe(t *testing.T) {
	c := openFake(t, "slow", nil, nil)
	ctx := context.Background()
	if _, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake"}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	turn, err := c.StartTurn(ctx, "hi", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = c.Close()
		}()
	}
	wg.Wait()
	select {
	case <-turn.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("turn did not end after Close")
	}
	if st := turn.Status(); st == "completed" {
		t.Fatalf("a closed client reported %q", st)
	}
}

// TestForceEndWhenServerIgnoresInterrupt covers the bounded fallback: the client
// ends the turn itself when no authoritative status ever arrives.
func TestForceEndWhenServerIgnoresInterrupt(t *testing.T) {
	c := openFake(t, "interrupt-ignored", nil, nil)
	ctx := context.Background()
	if _, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake"}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	turn, err := c.StartTurn(ctx, "hi", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	if err := c.Interrupt(ctx, turn.ID); err != nil {
		t.Fatalf("interrupt: %v", err)
	}
	select {
	case <-turn.Done():
		t.Fatal("turn ended without an authoritative status")
	case <-time.After(200 * time.Millisecond):
	}
	if !c.ForceEnd(turn, "interrupted", "forced shutdown") {
		t.Fatal("ForceEnd did not end the turn")
	}
	col := drain(t, turn)
	if st := col.terminal().Status; st != "interrupted" {
		t.Fatalf("status = %q", st)
	}
}

// blockingApprover waits for its context, standing in for a terminal prompt that
// must unblock when the client closes or the turn is cancelled.
type blockingApprover struct {
	mu       sync.Mutex
	entered  bool
	returned bool
}

func (b *blockingApprover) ApproveCommand(ctx context.Context, _ session.CommandApproval) string {
	b.mu.Lock()
	b.entered = true
	b.mu.Unlock()
	<-ctx.Done()
	b.mu.Lock()
	b.returned = true
	b.mu.Unlock()
	return "decline"
}

func (b *blockingApprover) ApproveFileChange(ctx context.Context, _ session.FileChangeApproval) string {
	<-ctx.Done()
	return "decline"
}

func (b *blockingApprover) RequestUserInput(ctx context.Context, _ session.UserInputRequest) (map[string][]string, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// TestApprovalCtxCancelUnblocksPrompt is the regression for a cancelled run
// leaving the approver (and its reader/worker) blocked forever.
func TestApprovalCtxCancelUnblocksPrompt(t *testing.T) {
	ap := &blockingApprover{}
	c := openFake(t, "approval", ap, nil)
	ctx := context.Background()
	if _, err := c.StartThread(ctx, session.ThreadStart{Model: "gpt-fake"}); err != nil {
		t.Fatalf("thread: %v", err)
	}
	turn, err := c.StartTurn(ctx, "hi", session.Options{})
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		ap.mu.Lock()
		entered := ap.entered
		ap.mu.Unlock()
		if entered {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("approval was never requested")
		}
		time.Sleep(5 * time.Millisecond)
	}
	_ = c.Close()
	deadline = time.Now().Add(10 * time.Second)
	for {
		ap.mu.Lock()
		returned := ap.returned
		ap.mu.Unlock()
		if returned {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("approver still blocked after the client closed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	select {
	case <-turn.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("turn did not end after the client closed")
	}
}

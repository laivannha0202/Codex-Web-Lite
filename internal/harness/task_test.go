package harness

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
)

// fakeTurns is the provider stand-in: one prompt per task, one delivery ledger,
// and the set of turns that still wait.
type fakeTurns struct {
	mu        sync.Mutex
	prompts   map[string]string
	delivered map[string][]string
	live      map[string]bool
}

func newFakeTurns(pairs ...string) *fakeTurns {
	f := &fakeTurns{prompts: map[string]string{}, delivered: map[string][]string{}, live: map[string]bool{}}
	for i := 0; i+1 < len(pairs); i += 2 {
		f.prompts[pairs[i]] = pairs[i+1]
		f.live[pairs[i]] = true
	}
	return f
}

func (f *fakeTurns) TaskPrompt(task string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.prompts[task], nil
}

func (f *fakeTurns) Deliver(task, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.delivered[task] = append(f.delivered[task], text)
	f.live[task] = false
	return nil
}

func (f *fakeTurns) Live(task string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.live[task]
}

// testToken is the shared connector bearer: the read-only tool server, never a
// turn's capability.
const testToken = "0123456789abcdef0123456789abcdef"

// connect opens one MCP session on the endpoint with that bearer, exactly as the
// connector does: a bare stateless POST per call.
func connect(t *testing.T, url, token string) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	sess, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   url,
		HTTPClient: &http.Client{Transport: bearerRoundTripper{token: token}},
	}, nil)
	if err != nil {
		t.Fatalf("connect with %s…: %v", token[:6], err)
	}
	t.Cleanup(func() { sess.Close() })
	return sess
}

func toolNames(t *testing.T, sess *mcp.ClientSession) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var names []string
	for tool, err := range sess.Tools(ctx, nil) {
		if err != nil {
			t.Fatalf("tools: %v", err)
		}
		names = append(names, tool.Name)
	}
	return strings.Join(names, ",")
}

func callTool(t *testing.T, sess *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if res.IsError {
		t.Fatalf("%s failed: %s", name, textOf(res))
	}
	return textOf(res)
}

// connHandler serves the ChatGPT connector surface for these tests: one fixed
// bearer, one fixed catalog, turn identity carried by the `turn` argument.
func connHandler(t *testing.T, b *Broker) *httptest.Server {
	t.Helper()
	srv := mcpserver.NewConnServer(b, nil, "test", mcpserver.Trust{})
	h, err := mcpserver.Handler(nil, "test", mcpserver.HTTPOptions{Token: testToken, Server: func() *mcp.Server { return srv }})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return ts
}

// TestTurnHandleAnswersOnlyItsOwnTurn is the automatic loop's contract: the
// handle minted for a turn reaches that turn and nothing else, the catalog is
// the same for every turn, and once the answer lands the handle reaches nothing.
func TestTurnHandleAnswersOnlyItsOwnTurn(t *testing.T) {
	dir := t.TempDir()
	turns := newFakeTurns("resp_a", "TURN A: add a line to notes.txt")
	b, err := New(Options{Root: dir, Version: "test", Turns: turns})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(b.Close)
	srv := connHandler(t, b)

	tok, root, err := b.MintTurn("resp_a", dir)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if len(tok) < 32 || root == "" {
		t.Fatalf("handle = %q in %q", tok, root)
	}

	// The connector bearer is the operator's, unchanged for every turn.
	sess := connect(t, srv.URL, testToken)
	names := toolNames(t, sess)
	if !strings.Contains(names, "task_context") || !strings.Contains(names, "task_deliver") {
		t.Fatalf("tools = %s", names)
	}
	turn := map[string]any{"turn": tok}
	if got := callTool(t, sess, "task_context", turn); !strings.Contains(got, "TURN A") {
		t.Errorf("task_context = %q", got)
	}
	callTool(t, sess, "task_deliver", map[string]any{"turn": tok, "text": "line added"})
	turns.mu.Lock()
	got := append([]string(nil), turns.delivered["resp_a"]...)
	other := len(turns.delivered["resp_b"])
	turns.mu.Unlock()
	if len(got) != 1 || got[0] != "line added" || other != 0 {
		t.Fatalf("delivered = %v, other task = %d", got, other)
	}

	// The turn ended with that answer, so the handle is dead: a late call cannot
	// read it or deliver into it a second time.
	if _, ok := b.Bind(context.Background(), tok); ok {
		t.Error("handle still binds after delivery")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "task_deliver", Arguments: map[string]any{"turn": tok, "text": "again"}})
	if err == nil && !res.IsError {
		t.Error("a delivered turn accepted a second answer")
	}
}

// TestTwoTurnsNeverCross is the isolation guarantee: two Codex sessions in two
// projects, both waiting, each with its own capability. Neither can read the
// other's turn, write in the other's project, or finish the other's task.
func TestTwoTurnsNeverCross(t *testing.T) {
	rootA, rootB := t.TempDir(), t.TempDir()
	turns := newFakeTurns("resp_a", "TURN A", "resp_b", "TURN B")
	b, err := New(Options{Root: rootA, Version: "test", Turns: turns, AllowWrite: true, Trusted: true, Roots: []string{rootA, rootB}})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(b.Close)
	srv := connHandler(t, b)

	tokA, _, err := b.MintTurn("resp_a", rootA)
	// A whole turn is authorized either by its handle or by an event capability
	// minted for a live task; the workspace opens for this call only.

	if err != nil {
		t.Fatalf("mint a: %v", err)
	}
	tokB, _, err := b.MintTurn("resp_b", rootB)
	if err != nil {
		t.Fatalf("mint b: %v", err)
	}
	if tokA == tokB {
		t.Fatal("two turns share one handle")
	}
	sessA, sessB := connect(t, srv.URL, testToken), connect(t, srv.URL, testToken)
	inA, inB := map[string]any{"turn": tokA}, map[string]any{"turn": tokB}

	if got := callTool(t, sessA, "task_context", inA); got != "TURN A" {
		t.Errorf("A read %q", got)
	}
	if got := callTool(t, sessB, "task_context", inB); got != "TURN B" {
		t.Errorf("B read %q", got)
	}
	callTool(t, sessA, "write_file", map[string]any{"turn": tokA, "path": "a.txt", "content": "from A"})
	callTool(t, sessB, "write_file", map[string]any{"turn": tokB, "path": "b.txt", "content": "from B"})

	for _, c := range []struct{ root, want, foreign string }{
		{rootA, "a.txt", "b.txt"},
		{rootB, "b.txt", "a.txt"},
	} {
		if b, err := os.ReadFile(filepath.Join(c.root, c.want)); err != nil {
			t.Errorf("%s missing: %v", c.want, err)
		} else if !strings.Contains(string(b), "from") {
			t.Errorf("%s = %q", c.want, b)
		}
		if _, err := os.Stat(filepath.Join(c.root, c.foreign)); err == nil {
			t.Errorf("%s wrote into %s", c.foreign, c.root)
		}
	}

	callTool(t, sessA, "task_deliver", map[string]any{"turn": tokA, "text": "A done"})
	turns.mu.Lock()
	aDelivered, bDelivered := len(turns.delivered["resp_a"]), len(turns.delivered["resp_b"])
	turns.mu.Unlock()
	if aDelivered != 1 || bDelivered != 0 {
		t.Fatalf("A delivered %d, B delivered %d", aDelivered, bDelivered)
	}
	// B still waits and can still answer: A's answer never ended it.
	if got := callTool(t, sessB, "task_deliver", map[string]any{"turn": tokB, "text": "B done"}); got == "" && turns.Live("resp_b") {
		t.Error("B could not deliver after A finished")
	}
	if turns.Live("resp_b") {
		t.Error("B still waiting after its own answer")
	}
}

func textOf(res *mcp.CallToolResult) string {
	var sb strings.Builder
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			sb.WriteString(t.Text)
		}
	}
	return sb.String()
}

type bearerRoundTripper struct{ token string }

func (b bearerRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

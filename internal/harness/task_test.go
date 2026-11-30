package harness

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/mcpserver"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// fakeTurns is the provider stand-in: one turn text, one delivery record.
type fakeTurns struct {
	mu        sync.Mutex
	prompt    string
	delivered []string
}

func (f *fakeTurns) TaskPrompt(string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.prompt, nil
}

func (f *fakeTurns) Deliver(_, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.delivered = append(f.delivered, text)
	return nil
}

const testToken = "0123456789abcdef0123456789abcdef"

// TestTaskToolsAnswerTheArmedTurn is the automatic loop's contract: once a turn
// is armed, the conversation's own tool list carries task_context and
// task_deliver, reading the turn and delivering the answer need no operator
// step, and nothing is offered while no turn waits.
func TestTaskToolsAnswerTheArmedTurn(t *testing.T) {
	dir := t.TempDir()
	turns := &fakeTurns{prompt: "TURN: add a line to notes.txt"}
	b, err := New(Options{Root: dir, Version: "test", Turns: turns})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	t.Cleanup(b.Close)

	if b.Bridge() != nil {
		t.Fatal("task tools existed before any turn was armed")
	}
	b.Arm("resp_test")

	w, err := workspace.Open(dir, workspace.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	h, err := mcpserver.Handler(w, "test", mcpserver.HTTPOptions{
		Token: testToken,
		Server: func(*workspace.Workspace) *mcp.Server {
			return mcpserver.NewTaskServer(w, "test", nil, mcpserver.Trust{}, b.Bridge())
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	sess, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   srv.URL,
		HTTPClient: &http.Client{Transport: bearerRoundTripper{token: testToken}},
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer sess.Close()

	var names []string
	for tool, err := range sess.Tools(ctx, nil) {
		if err != nil {
			t.Fatalf("tools: %v", err)
		}
		names = append(names, tool.Name)
	}
	joined := strings.Join(names, ",")
	if !strings.Contains(joined, "task_context") || !strings.Contains(joined, "task_deliver") {
		t.Fatalf("tools = %s", joined)
	}

	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "task_context"})
	if err != nil {
		t.Fatalf("task_context: %v", err)
	}
	if text := textOf(res); !strings.Contains(text, "TURN: add a line") {
		t.Errorf("task_context = %q", text)
	}

	res, err = sess.CallTool(ctx, &mcp.CallToolParams{Name: "task_deliver", Arguments: map[string]any{"text": "line added"}})
	if err != nil || res.IsError {
		t.Fatalf("task_deliver: %v %v", err, res)
	}
	turns.mu.Lock()
	defer turns.mu.Unlock()
	if len(turns.delivered) != 1 || turns.delivered[0] != "line added" {
		t.Fatalf("delivered = %v", turns.delivered)
	}

	b.Disarm()
	if b.Bridge() != nil {
		t.Error("task tools still offered after the turn ended")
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
	current := http.DefaultTransport
	return current.RoundTrip(r)
}

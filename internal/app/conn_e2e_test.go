package app

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestConnectorTurnHandleEndToEnd drives the real wiring the ChatGPT connector
// uses: one fixed bearer, one fixed catalog, and turn identity carried by the
// `turn` argument. Nothing here reaches a model: the answer is delivered by the
// test, exactly as the conversation would.
func TestConnectorTurnHandleEndToEnd(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("CWL_HOME", home)
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("keep me\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := New(Options{Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	p := m.SettingsQuiet().Provider
	p.Addr = freePair(t)
	p.Harness, p.Policy, p.Roots = true, "autonomous", []string{root}
	if err := m.SaveProvider(p); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := m.StartProvider(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Cleanup(func() { _ = m.StopProvider() })

	tok, err := m.ProviderToken()
	if err != nil {
		t.Fatal(err)
	}
	var (
		wg   sync.WaitGroup
		body strings.Builder
		code int
		done = make(chan struct{})
	)
	wg.Add(1)
	go func() {
		defer close(done)
		defer wg.Done()
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+m.ProviderAddr()+"/v1/responses",
			strings.NewReader(`{"model":"cwl-web","input":"add a line to notes.txt","stream":false}`))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Errorf("responses: %v", err)
			return
		}
		defer res.Body.Close()
		code = res.StatusCode
		_, _ = io.Copy(&body, res.Body)
	}()

	// The prompt the operator pastes carries the handle and no credential.
	var prompt string
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if tasks := m.prov.Board().Tasks(); len(tasks) == 1 {
			prompt, _ = m.prov.TaskPrompt(tasks[0].ID)
			if strings.Contains(prompt, "Handle: ") {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(prompt, "Handle: ") {
		t.Fatalf("the turn's prompt carries no handle:\n%s", prompt)
	}
	if strings.Contains(prompt, "Bearer: ") || strings.Contains(prompt, "Authorization: Bearer ") {
		t.Fatalf("the prompt still carries a credential:\n%s", prompt)
	}
	handle := strings.TrimSpace(strings.SplitN(prompt[strings.Index(prompt, "Handle: ")+len("Handle: "):], "\n", 2)[0])

	// The connector's bearer is the operator's saved one, not the turn's.
	shared, err := m.MCPToken()
	if err != nil {
		t.Fatal(err)
	}
	args := func(extra map[string]any) map[string]any {
		out := map[string]any{"turn": handle}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}

	// Without the handle, the shared bearer reaches nothing: the catalog is
	// listed, but every call is refused.
	if names := toolsWith(t, m.MCPURL(), shared); !strings.Contains(names, "task_deliver") {
		t.Fatalf("the connector catalog = %s", names)
	}
	if err := callErr(t, m.MCPURL(), shared, "read_file", map[string]any{"path": "notes.txt"}); err == nil {
		t.Error("a call with no handle was served")
	}

	callWith(t, m.MCPURL(), shared, "write_file", args(map[string]any{"path": "notes.txt", "content": "keep me\none line\n"}))
	if b, err := os.ReadFile(filepath.Join(root, "notes.txt")); err != nil || !strings.Contains(string(b), "one line") {
		t.Fatalf("the turn's write did not land in its own project: %v %q", err, b)
	}
	t.Run("native containment", func(t *testing.T) {
		// Native containment is optional on this host. In its absence,
		// verify the command is refused before any workspace side effect.
		const name = "containment-proof.txt"
		const fixtureCommand = "echo verified-sandbox > " + name
		command := args(map[string]any{"command": fixtureCommand})
		out, err := callText(t, m.MCPURL(), shared, "run_command", command)
		if err != nil {
			if !strings.Contains(err.Error(), "needs a sandbox") && !strings.Contains(err.Error(), "needs your approval") {
				t.Fatal(err)
			}
			if strings.Contains(err.Error(), "needs your approval") {
				checkApprovedFixtureCommand(t, m.MCPURL(), shared, fixtureCommand, command)
			}
			if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
				t.Fatalf("uncontained command wrote a file or the fixture could not check it: %v", err)
			}
			t.Log("native read isolation unavailable; fail-closed behavior verified")
			return
		}
		data, readErr := os.ReadFile(filepath.Join(root, name))
		if readErr != nil || !strings.Contains(string(data), "verified-sandbox") || !strings.Contains(out, `"sandboxed": true`) {
			t.Fatalf("the command did not run inside containment: %s", out)
		}
		outside := filepath.Join(filepath.Dir(root), "cwl-outside-"+filepath.Base(root)+".txt")
		callWith(t, m.MCPURL(), shared, "run_command", args(map[string]any{
			"command": `cmd /c "echo x> ` + outside + `"`}))
		if _, err := os.Stat(outside); err == nil {
			os.Remove(outside)
			t.Fatalf("the sandbox wrote outside its root")
		}
		token := filepath.Join(home, "secrets", "provider-token.key")
		out = callWith(t, m.MCPURL(), shared, "run_command", args(map[string]any{
			"command": `powershell -NoProfile -Command "try{(Get-Content '` + token + `' -Raw).Length}catch{'CWL_READ_BLOCKED'}"`}))
		if !strings.Contains(out, "CWL_READ_BLOCKED") {
			t.Fatalf("the sandbox read this install's state: %s", out)
		}
	})
	callWith(t, m.MCPURL(), shared, "task_deliver", args(map[string]any{"text": "appended one line; file is two lines"}))

	// The response must end because task_deliver completed it, not because this
	// test's own context ran out under a loaded machine.
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("the turn never completed after task_deliver")
	}
	wg.Wait()
	if code != http.StatusOK {
		t.Fatalf("responses: %d %s", code, body.String())
	}
	if !strings.Contains(body.String(), "appended one line; file is two lines") {
		t.Fatalf("Codex received %q", body.String())
	}
	if got := m.prov.Board().Tasks(); len(got) != 1 || got[0].State != "delivered" {
		t.Fatalf("task = %+v", got)
	}
}

func checkApprovedFixtureCommand(t *testing.T, endpoint, token, command string, args map[string]any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var approved atomic.Int32
	client := mcp.NewClient(&mcp.Implementation{Name: "approval-fixture", Version: "1"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			if !strings.Contains(req.Params.Message, command) || approved.Add(1) != 1 {
				return &mcp.ElicitResult{Action: "decline"}, nil
			}
			return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"approve": true}}, nil
		},
	})
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: endpoint, HTTPClient: &http.Client{Transport: bearerRT{token}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "run_command", Arguments: args})
	if err != nil || approved.Load() != 1 || !res.IsError {
		t.Fatalf("expected one fixture approval and refusal by the containment policy: %v", err)
	}
	for _, content := range res.Content {
		if text, ok := content.(*mcp.TextContent); ok && strings.Contains(text.Text, "needs a sandbox") {
			return
		}
	}
	t.Fatal("the approved fixture command was refused for a reason other than missing containment")
}

// freePair is a loopback port whose successor is also free, so the provider and
// its tool endpoint can both bind.
func freePair(t *testing.T) string {
	t.Helper()
	for range 40 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			continue
		}
		port := ln.Addr().(*net.TCPAddr).Port
		ln.Close()
		next, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port+1))
		if err != nil {
			continue
		}
		next.Close()
		return fmt.Sprintf("127.0.0.1:%d", port)
	}
	t.Fatal("no free loopback pair")
	return ""
}

func toolsWith(t *testing.T, url, token string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	sess, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: url,
		HTTPClient: &http.Client{Transport: bearerRT{token}}}, nil)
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
	return strings.Join(names, ",")
}

func callWith(t *testing.T, url, token, name string, args map[string]any) string {
	t.Helper()
	out, err := callText(t, url, token, name, args)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return out
}

// callText runs one tool call and returns its text, with a tool-level error as
// an error.
func callText(t *testing.T, url, token, name string, args map[string]any) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	sess, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: url,
		HTTPClient: &http.Client{Transport: bearerRT{token}}}, nil)
	if err != nil {
		return "", err
	}
	defer sess.Close()
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	if res.IsError {
		return sb.String(), fmt.Errorf("%s", sb.String())
	}
	return sb.String(), nil
}

// callErr runs one tool call and reports a tool-level error as an error.
func callErr(t *testing.T, url, token, name string, args map[string]any) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil)
	sess, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: url,
		HTTPClient: &http.Client{Transport: bearerRT{token}}}, nil)
	if err != nil {
		return err
	}
	defer sess.Close()
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return err
	}
	if res.IsError {
		var sb strings.Builder
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				sb.WriteString(tc.Text)
			}
		}
		return fmt.Errorf("%s", sb.String())
	}
	return nil
}

type bearerRT struct{ token string }

func (b bearerRT) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

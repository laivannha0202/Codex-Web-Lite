package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

func TestLoopbackAddrRefusesPublic(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:8765", "10.0.0.5:8765", ":8765"} {
		if _, err := LoopbackAddr(addr); err == nil {
			t.Errorf("LoopbackAddr(%q) accepted a non-loopback bind", addr)
		}
	}
	for _, addr := range []string{"127.0.0.1:8765", "localhost:8765", "[::1]:8765"} {
		if _, err := LoopbackAddr(addr); err != nil {
			t.Errorf("LoopbackAddr(%q): %v", addr, err)
		}
	}
}

// TestHTTPListenerRequiresTokenAndAnswersHealth is the live transport check:
// a real listener, a real 401, a real MCP initialize with the token.
func TestHTTPListenerRequiresTokenAndAnswersHealth(t *testing.T) {
	const tok = "0123456789abcdef0123456789abcdef"
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	w, err := workspace.Open(t.TempDir(), workspace.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	health := NewHealth()
	errCh := make(chan error, 1)
	go func() {
		errCh <- ServeHTTP(ctx, w, Version, HTTPOptions{Addr: addr, Token: tok, Ready: health})
	}()
	base := "http://" + addr
	waitUp(t, base+"/healthz")

	res, err := http.Get(base + "/mcp")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized || res.Header.Get("WWW-Authenticate") == "" {
		t.Fatalf("unauthenticated /mcp: %d %q", res.StatusCode, res.Header.Get("WWW-Authenticate"))
	}

	res, err = http.Get(base + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
		Health  struct {
			Listen string `json:"listen"`
			Tunnel string `json:"tunnel"`
		} `json:"health"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if !body.OK || body.Version != Version || body.Health.Tunnel != "off" || body.Health.Listen != addr {
		t.Fatalf("health body: %+v", body)
	}
	if strings.Contains(string(mustRead(t, base+"/healthz")), tok) {
		t.Fatal("health leaked the bearer token")
	}

	// The real client path over Streamable HTTP.
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "smoke", Version: "0"}, nil).Connect(ctx,
		&mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: authClient(tok)}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer cs.Close()
	n := 0
	for tool, err := range cs.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		if tool.Name == "read_file" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("read_file not advertised over http")
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("serve: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("server did not stop")
	}
}

// TestStatelessTunnelDiscoverySequence reproduces the live ChatGPT failure:
// tunnel-client forwards every command as its own POST and never replays the
// session created by initialize, so discovery must succeed from one
// self-contained request. Against a stateful listener the same sequence
// answered -32022 "protocol version 2026-07-28 is not supported".
func TestStatelessTunnelDiscoverySequence(t *testing.T) {
	const tok = "0123456789abcdef0123456789abcdef"
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	w, err := workspace.Open(t.TempDir(), workspace.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- ServeHTTP(ctx, w, Version, HTTPOptions{Addr: addr, Token: tok}) }()
	base := "http://" + addr
	waitUp(t, base+"/healthz")

	post := func(body string, hdr map[string]string) (int, http.Header, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, base+"/mcp", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		payload := ""
		for _, line := range strings.Split(strings.ReplaceAll(string(b), "\r", ""), "\n") {
			if data, ok := strings.CutPrefix(line, "data: "); ok {
				payload += data
			}
		}
		return res.StatusCode, res.Header, payload
	}
	// SEP-2575 headers: a 2026-07-28 request must name its method (and its
	// tool, for tools/call) in HTTP headers as well as in the body.
	modern := func(method, name string) map[string]string {
		h := map[string]string{"Mcp-Protocol-Version": "2026-07-28", "Mcp-Method": method}
		if name != "" {
			h["Mcp-Name"] = name
		}
		return h
	}

	meta := `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"probe","version":"0"},"io.modelcontextprotocol/clientCapabilities":{}}`
	status, hdr, body := post(`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{`+meta+`}}`, modern("server/discover", ""))
	if status != http.StatusOK {
		t.Fatalf("server/discover: %d %s", status, body)
	}
	if hdr.Get("Mcp-Session-Id") != "" {
		t.Fatalf("stateless listener issued a session id")
	}
	var discover struct {
		Result struct {
			Capabilities map[string]json.RawMessage `json:"capabilities"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(body), &discover); err != nil {
		t.Fatalf("discover body %q: %v", body, err)
	}
	if _, ok := discover.Result.Capabilities["tools"]; !ok {
		t.Fatalf("discover did not advertise tools: %s", body)
	}

	status, hdr, body = post(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{`+meta+`}}`, modern("tools/list", ""))
	if status != http.StatusOK || hdr.Get("Mcp-Session-Id") != "" {
		t.Fatalf("tools/list: %d %q %s", status, hdr.Get("Mcp-Session-Id"), body)
	}
	var listed struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(body), &listed); err != nil {
		t.Fatalf("tools/list body %q: %v", body, err)
	}
	if len(listed.Result.Tools) != 19 {
		t.Fatalf("tools/list returned %d tools", len(listed.Result.Tools))
	}
	for _, tool := range listed.Result.Tools {
		if tool.InputSchema["type"] != "object" {
			t.Fatalf("%s has no object input schema", tool.Name)
		}
	}

	// Stateless mode serves the legacy shape too: no session id is issued and a
	// sessionless tools/list still answers the full catalog. The stateful
	// listener answered code 0 "method \"tools/list\" is invalid during session
	// initialization", which is the second half of the live discovery failure.
	status, hdr, body = post(`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`, nil)
	if status != http.StatusOK || hdr.Get("Mcp-Session-Id") != "" || !strings.Contains(body, `"read_file"`) {
		t.Fatalf("sessionless legacy tools/list: %d %q %s", status, hdr.Get("Mcp-Session-Id"), body)
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("serve: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("server did not stop")
	}
}

func authClient(token string) *http.Client {
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.Header.Set("Authorization", "Bearer "+token)
		return http.DefaultTransport.RoundTrip(r)
	})}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func waitUp(t *testing.T, url string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if res, err := http.Get(url); err == nil {
			res.Body.Close()
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("%s never came up", url)
}

func mustRead(t *testing.T, url string) []byte {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b := make([]byte, 4096)
	n, _ := res.Body.Read(b)
	return b[:n]
}

// TestTunnelShapedClientWithoutElicitation covers the live ChatGPT shape: a
// sessionless Streamable HTTP caller that declares no elicitation capability.
// tools/call must not answer with inputRequests (the live failure); it queues
// the operation on the local console instead, and a human answer decides it.
func TestTunnelShapedClientWithoutElicitation(t *testing.T) {
	const tok = "0123456789abcdef0123456789abcdef"
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	w, err := workspace.Open(t.TempDir(), workspace.Policy{Write: true})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	c := newConsole(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- ServeHTTP(ctx, w, Version, HTTPOptions{Addr: addr, Token: tok, Approvals: c.eng}) }()
	base := "http://" + addr
	waitUp(t, base+"/healthz")

	post := func(body string, hdr map[string]string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, base+"/mcp", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		payload := ""
		for _, line := range strings.Split(strings.ReplaceAll(string(b), "\r", ""), "\n") {
			if data, ok := strings.CutPrefix(line, "data: "); ok {
				payload += data
			}
		}
		return res.StatusCode, payload
	}
	// The live caller advertises no elicitation: an empty capability set.
	meta := `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"chatgpt","version":"0"},"io.modelcontextprotocol/clientCapabilities":{}}`
	hdr := map[string]string{"Mcp-Protocol-Version": "2026-07-28", "Mcp-Method": "tools/call", "Mcp-Name": "write_file"}

	type reply struct {
		status int
		body   string
	}
	call := func(id int, path, content string) <-chan reply {
		ch := make(chan reply, 1)
		go func() {
			s, b := post(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"write_file","arguments":{"path":%q,"content":%q},%s}}`, id, path, content, meta), hdr)
			ch <- reply{s, b}
		}()
		return ch
	}
	finish := func(ch <-chan reply) reply {
		t.Helper()
		select {
		case r := <-ch:
			return r
		case <-time.After(10 * time.Second):
			t.Fatal("call never returned")
			return reply{}
		}
	}

	approved := call(9, "mcp-test.txt", "MCP WRITE OK")
	id := c.awaitID(t)
	c.answer(t, "y "+id)
	r := finish(approved)
	if r.status != http.StatusOK || !strings.Contains(r.body, "mcp-test.txt") {
		t.Fatalf("approved write: %d %s", r.status, r.body)
	}
	if strings.Contains(r.body, "inputRequests") {
		t.Fatalf("call answered with an elicitation request: %s", r.body)
	}
	b, err := os.ReadFile(filepath.Join(w.Root, "mcp-test.txt"))
	if err != nil || string(b) != "MCP WRITE OK" {
		t.Fatalf("written file: %q %v", b, err)
	}

	denied := call(10, "denied.txt", "x")
	c.answer(t, "n "+c.awaitID(t))
	if r := finish(denied); !strings.Contains(r.body, "declined") {
		t.Fatalf("denial result: %s", r.body)
	}
	if _, err := os.Stat(filepath.Join(w.Root, "denied.txt")); !os.IsNotExist(err) {
		t.Fatal("denied write created the file")
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("serve: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("server did not stop")
	}
}
func TestLoadOrCreateTokenIsPrivateAndStable(t *testing.T) {
	t.Setenv("CWL_HOME", t.TempDir())
	tok, err := LoadOrCreateToken()
	if err != nil {
		t.Fatal(err)
	}
	if len(tok) < 32 {
		t.Fatalf("token too short: %q", tok)
	}
	again, err := LoadOrCreateToken()
	if err != nil || again != tok {
		t.Fatalf("token not stable: %v", err)
	}
	p, err := TokenPath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
	// The token lives in the private state dir, which carries a per-user ACL;
	// POSIX mode bits say nothing on Windows.
	if err := config.CheckPrivateDir(filepath.Dir(p)); err != nil {
		t.Fatalf("token directory is not private: %v", err)
	}
}

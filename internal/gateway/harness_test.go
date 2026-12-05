package gateway

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fixtureBearer string

func (b fixtureBearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

func TestGatewayReadHarnessBindsToolsAndDeliveryToTurn(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "fixture.txt"), []byte("workspace read fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	addr, base := listener.Addr().String(), "http://"+listener.Addr().String()
	s, err := New(addr, fixturePassword, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	credential := token()
	closeRoot, err := s.EnableReadHarness(root, credential)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = closeRoot() })
	cookie := form(t, s, "/admin/login", nil, url.Values{"password": {fixturePassword}}, base).Result().Cookies()[0]
	issued := form(t, s, "/admin/keys", cookie, url.Values{"action": {"create"}}, base)
	key := regexp.MustCompile(`gw_[a-f0-9]{64}`).FindString(issued.Body.String())
	if key == "" {
		t.Fatal("Gateway API key fixture could not be issued")
	}
	server := &http.Server{Handler: s.Handler()}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	unauthorized := request(t.Context(), http.MethodPost, base+"/mcp", "", "{}")
	unauthorized.Header.Set("Authorization", "Bearer "+key)
	out := httptest.NewRecorder()
	s.Handler().ServeHTTP(out, unauthorized)
	if out.Code != 401 {
		t.Fatal("inference API key unexpectedly authorizes the MCP harness")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "gateway-harness-fixture", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: base + "/mcp", DisableStandaloneSSE: true, HTTPClient: &http.Client{Transport: fixtureBearer(credential)},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	var tools []string
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		tools = append(tools, tool.Name)
	}
	slices.Sort(tools)
	if !slices.Equal(tools, []string{"read_file", "task_context", "task_deliver"}) {
		t.Fatalf("unexpected tool catalog %v", tools)
	}

	start := func(ctx context.Context, marker string) <-chan *httptest.ResponseRecorder {
		resp := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, request(ctx, "POST", base+"/v1/messages", key, `{"model":"chatgpt-web-manual","max_tokens":20,"messages":[{"role":"user","content":"`+marker+`"}],"tools":[{"name":"Read","input_schema":{}}]}`))
			resp <- w
		}()
		return resp
	}
	turnCtx, cancelTurn := context.WithCancel(ctx)
	defer cancelTurn()
	response := start(turnCtx, "fixture one")
	first := pending(t, s, "fixture one")
	if first.capability == "" || len(first.request.Tools) != 0 || first.request.hasTool("Read") {
		t.Fatal("Gateway harness did not disable the client tool surface for this turn")
	}
	secondResponse := start(ctx, "fixture two")
	second := pending(t, s, "fixture two")
	call := func(name string, args map[string]string, wantError bool) *mcp.CallToolResult {
		t.Helper()
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || res.IsError != wantError {
			t.Fatalf("MCP %s: error flag mismatch, transport error %v", name, err)
		}
		return res
	}
	read := call("read_file", map[string]string{"turn": first.capability, "path": "fixture.txt"}, false)
	if !strings.Contains(read.Content[0].(*mcp.TextContent).Text, "workspace read fixture") {
		t.Fatal("Gateway harness read did not return the workspace file")
	}
	call("read_file", map[string]string{"turn": first.capability, "path": "../private.txt"}, true)
	call("task_context", map[string]string{"turn": first.ID}, true)
	taskContext := call("task_context", map[string]string{"turn": first.capability}, false).Content[0].(*mcp.TextContent).Text
	if !strings.Contains(taskContext, "fixture one") || strings.Contains(taskContext, "fixture two") || strings.Contains(taskContext, first.capability) {
		t.Fatal("tool context did not stay bound to its turn")
	}
	call("task_deliver", map[string]string{"turn": second.capability, "text": "second delivered"}, false)
	if out := <-secondResponse; out.Code != 200 || !strings.Contains(out.Body.String(), "second delivered") {
		t.Fatal("delivery did not complete the second inference request")
	}
	call("task_deliver", map[string]string{"turn": second.capability, "text": "stale"}, true)
	cancelTurn()
	<-response
	call("task_context", map[string]string{"turn": first.capability}, true)
}

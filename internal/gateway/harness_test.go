package gateway

import (
	"context"
	"errors"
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

func TestManualTurnCloseWakesIndependentWaiter(t *testing.T) {
	p := &manualProvider{tasks: make(map[string]*task), readHarness: true}
	turn, err := p.Open(t.Context(), InferenceRequest{Model: Route})
	if err != nil {
		t.Fatal(err)
	}
	task := p.tasks[turn.ID()]
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- turn.Run(ctx, func(InferenceEvent) error { return nil }) }()
	turn.Close()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("closed turn did not wake the waiter: %v", err)
	}
	if err := p.deliver(ctx, task.capability, "late answer"); err == nil {
		t.Fatal("closed turn accepted a late MCP final answer")
	}
}

type fixtureBearer string

func (b fixtureBearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

func TestWorkspaceHarnessRequiresDashboardApprovalForEachWrite(t *testing.T) {
	root := t.TempDir()
	listener := httptest.NewUnstartedServer(nil)
	s, err := New(listener.Listener.Addr().String(), fixtureBootstrapKey, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	credential := token()
	closeHarness, err := s.EnableWorkspaceHarness(root, credential, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = closeHarness() })
	listener.Config.Handler = s.Handler()
	listener.Start()
	t.Cleanup(listener.Close)

	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "workspace-harness-fixture", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: listener.URL + "/mcp", DisableStandaloneSSE: true, HTTPClient: &http.Client{Transport: fixtureBearer(credential)},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	listed := map[string]bool{}
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		listed[tool.Name] = true
	}
	for _, name := range []string{"workspace_status", "list_files", "read_file", "search_files", "git_status", "git_diff", "apply_patch", "write_file", "create_file", "task_context", "task_deliver"} {
		if !listed[name] {
			t.Errorf("missing tool %s", name)
		}
	}
	for _, name := range []string{"run_command", "run_build", "run_tests"} {
		if listed[name] {
			t.Errorf("unexpected command tool %s", name)
		}
	}
	turn, err := s.manual.Open(ctx, InferenceRequest{Model: Route})
	if err != nil {
		t.Fatal(err)
	}
	defer turn.Close()
	task := s.manual.tasks[turn.ID()]
	cookie := fixtureAdminCookie(t, s)
	attempt := func(tool, path, content string) <-chan error {
		result := make(chan error, 1)
		go func() {
			res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: map[string]any{
				"turn": task.capability, "path": path, "content": content, "parent_dirs": true,
			}})
			if err == nil && res.IsError {
				err = os.ErrPermission
			}
			result <- err
		}()
		return result
	}
	awaitApproval := func() string {
		t.Helper()
		for ctx.Err() == nil {
			if pending := s.harnessApprovals.List(); len(pending) == 1 {
				return pending[0].ID
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("the mutation did not ask the operator")
		return ""
	}
	decision := func(id, action string, cookie *http.Cookie) int {
		return form(t, s, "/admin/harness/approval", cookie, url.Values{"id": {id}, "action": {action}}, s.origin).Code
	}
	const target = "new/file.txt"
	reply := attempt("write_file", target, "approved text")
	id := awaitApproval()
	if got := decision(id, "allow", nil); got != http.StatusUnauthorized {
		t.Fatalf("unauthenticated decision returned %d", got)
	}
	if err := <-attempt("write_file", target, "approved text"); err != os.ErrPermission || len(s.harnessApprovals.List()) != 1 {
		t.Fatal("an identical in-flight write created a second approval")
	}
	if got := decision(id, "deny", cookie); got != http.StatusSeeOther || <-reply == nil {
		t.Fatal("denied mutation did not fail")
	}
	if _, err := os.Stat(filepath.Join(root, "new")); !os.IsNotExist(err) {
		t.Fatal("denied mutation created a directory")
	}
	reply = attempt("write_file", target, "approved text")
	if got := decision(awaitApproval(), "allow", cookie); got != http.StatusSeeOther {
		t.Fatalf("allow returned %d", got)
	}
	if err := <-reply; err != nil {
		t.Fatal(err)
	}
	if contents, err := os.ReadFile(filepath.Join(root, target)); err != nil || string(contents) != "approved text" {
		t.Fatal("approved mutation did not write the expected file")
	}
	if err := <-attempt("write_file", target, "approved text"); err != os.ErrPermission || len(s.harnessApprovals.List()) != 0 {
		t.Fatal("identical mutation replay was accepted or asked for approval again")
	}
	reply = attempt("create_file", target, "replacement")
	if got := decision(awaitApproval(), "allow", cookie); got != http.StatusSeeOther || <-reply == nil {
		t.Fatal("create_file accepted replacement of an existing file")
	}
	if contents, err := os.ReadFile(filepath.Join(root, target)); err != nil || string(contents) != "approved text" {
		t.Fatal("create_file replaced a file")
	}
	reply = attempt("create_file", "new/created.txt", "created text")
	if got := decision(awaitApproval(), "allow", cookie); got != http.StatusSeeOther || <-reply != nil {
		t.Fatal("approved create_file did not create a file")
	}
	reply = attempt("write_file", "after/closed.txt", "stale text")
	id = awaitApproval()
	delivery := &mcp.CallToolParams{Name: "task_deliver", Arguments: map[string]string{
		"turn": task.capability, "text": "finished",
	}}
	if res, err := session.CallTool(ctx, delivery); err != nil || !res.IsError ||
		!strings.Contains(res.Content[0].(*mcp.TextContent).Text, "workspace calls are still running") {
		t.Fatalf("task delivery did not wait for the tool result: %v, %v", res, err)
	}
	if got := decision(id, "deny", cookie); got != http.StatusSeeOther || <-reply == nil {
		t.Fatal("the operator could not resolve the outstanding write after early delivery")
	}
	if res, err := session.CallTool(ctx, delivery); err != nil || res.IsError {
		t.Fatalf("task delivery after the tool returned failed: %v, %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(root, "after")); !os.IsNotExist(err) {
		t.Fatal("closed turn created a directory")
	}
}

func TestNamedHarnessPinsWorkspaceToClientKeyAndTurn(t *testing.T) {
	defaultRoot, financeRoot, replacementRoot := t.TempDir(), t.TempDir(), t.TempDir()
	for path, value := range map[string]string{defaultRoot: "default fixture", financeRoot: "finance fixture", replacementRoot: "replacement fixture"} {
		if err := os.WriteFile(filepath.Join(path, "fixture.txt"), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(t.TempDir(), "data")
	peer := httptest.NewUnstartedServer(nil)
	newServer := func(host string) *Server {
		t.Helper()
		s, err := New(host, fixtureBootstrapKey, 10*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.OpenState(dir); err != nil {
			t.Fatal(err)
		}
		return s
	}
	credential := token()
	s := newServer(peer.Listener.Addr().String())
	if _, err := s.EnableNamedWorkspaceHarness(defaultRoot, credential, false, map[string]HarnessRoot{"overlap": {Path: defaultRoot}}); err == nil {
		t.Fatal("duplicate workspace directory was admitted")
	}
	closeHarness, err := s.EnableNamedWorkspaceHarness(defaultRoot, credential, false, map[string]HarnessRoot{"finance": {Path: financeRoot, Write: true}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = closeHarness() })
	peer.Config.Handler = s.Handler()
	peer.Start()
	t.Cleanup(peer.Close)
	admin := fixtureAdminCookie(t, s)
	issue := func(name string) string {
		t.Helper()
		out := form(t, s, "/admin/keys", admin, url.Values{"action": {"create"}, "workspace": {name}}, s.origin)
		key := regexp.MustCompile(`gw_[a-f0-9]{64}`).FindString(out.Body.String())
		if out.Code != 201 || key == "" {
			t.Fatalf("issuing a scoped key returned HTTP %d", out.Code)
		}
		return key
	}
	defaultKey, financeKey := issue("default"), issue("finance")
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "named-harness-fixture", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: peer.URL + "/mcp", DisableStandaloneSSE: true, HTTPClient: &http.Client{Transport: fixtureBearer(credential)},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	start := func(key, marker string) <-chan *httptest.ResponseRecorder {
		out := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, request(ctx, "POST", peer.URL+"/v1/messages", key, `{"model":"chatgpt-web-manual","max_tokens":18,"messages":[{"role":"user","content":"`+marker+`"}]}`))
			out <- w
		}()
		return out
	}
	first, second := start(defaultKey, "default turn"), start(financeKey, "finance turn")
	for _, test := range []struct {
		marker, want string
		result       <-chan *httptest.ResponseRecorder
	}{{"default turn", "default fixture", first}, {"finance turn", "finance fixture", second}} {
		turn := pending(t, s, test.marker)
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "read_file", Arguments: map[string]string{"turn": turn.capability, "path": "fixture.txt"}})
		if err != nil || res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, test.want) {
			t.Fatalf("turn did not read its own workspace: %v", err)
		}
		if test.marker == "default turn" {
			res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "create_file", Arguments: map[string]string{
				"turn": turn.capability, "path": "cross-root.txt", "content": "not allowed",
			}})
			if err != nil || !res.IsError || len(s.harnessApprovals.List()) != 0 {
				t.Fatalf("write permission from named workspace leaked to default: %v", err)
			}
		}
		res, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "task_deliver", Arguments: map[string]string{"turn": turn.capability, "text": test.marker + " completed"}})
		if err != nil || res.IsError {
			t.Fatalf("task delivery: %v", err)
		}
		if out := <-test.result; out.Code != 200 || !strings.Contains(out.Body.String(), test.marker+" completed") {
			t.Fatalf("turn did not receive its own delivery: HTTP %d", out.Code)
		}
	}
	for _, path := range []string{financeRoot, replacementRoot} {
		other := newServer(s.host)
		closeRoot, err := other.EnableNamedWorkspaceHarness(defaultRoot, credential, false, map[string]HarnessRoot{"finance": {Path: path}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = closeRoot() })
		out := httptest.NewRecorder()
		other.Handler().ServeHTTP(out, request(ctx, "GET", other.origin+"/v1/models", financeKey, ""))
		if path == financeRoot && out.Code != 200 {
			t.Fatal("scope did not persist across a restart")
		}
		if path == replacementRoot && (out.Code != 403 || !strings.Contains(out.Body.String(), "KEY_WORKSPACE_MISMATCH")) {
			t.Fatal("key authorized a different directory with the same alias")
		}
	}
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
	s, err := New(addr, fixtureBootstrapKey, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	credential := token()
	closeRoot, err := s.EnableReadHarness(root, credential)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = closeRoot() })
	cookie := fixtureAdminCookie(t, s)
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

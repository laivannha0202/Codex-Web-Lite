package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/approval"
	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/proc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestOpenProjectsKeepIndependentKeysTurnsAndRecentState(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	projectA := filepath.Join(t.TempDir(), "Dự án A")
	projectB := filepath.Join(t.TempDir(), "Project B")
	for _, path := range []string{projectA, projectB} {
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	projectA, err := filepath.EvalSymlinks(projectA)
	if err != nil {
		t.Fatal(err)
	}
	projectB, err = filepath.EvalSymlinks(projectB)
	if err != nil {
		t.Fatal(err)
	}
	start := func() *Server {
		t.Helper()
		s, err := NewWeb("127.0.0.1:8787", fixtureBootstrapKey, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.OpenState(dir); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := start()
	type launch struct{ Root, Key string }
	launched := make(chan launch, 2)
	client := ProjectClient{
		Prepare: func(context.Context, bool) (string, error) { return "fixture", nil },
		Start: func(ctx context.Context, root, _, key string) error {
			launched <- launch{root, key}
			<-ctx.Done()
			return ctx.Err()
		},
		Pick: func(context.Context) (string, error) { return projectA, nil },
	}
	stop := s.EnableProjects(t.Context(), client)
	defer stop()
	s.projects.ready = func(context.Context) error { return nil }
	cookie := fixtureAdminCookie(t, s)
	if res := form(t, s, "/admin/project", cookie, url.Values{"action": {"pick"}, "path": {projectB}}, s.origin); res.Code != http.StatusSeeOther {
		t.Fatalf("Open Project returned %d", res.Code)
	}
	nativeReq := func(key, origin string, want int) {
		t.Helper()
		payload, _ := json.Marshal(struct{ Path string }{projectB})
		req := httptest.NewRequest(http.MethodPost, s.origin+"/native/project", strings.NewReader(string(payload)))
		req.Header.Set("Authorization", "Bearer "+key)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		res := httptest.NewRecorder()
		s.Handler().ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("native open returned %d, want %d", res.Code, want)
		}
	}
	nativeReq("wrong", "", http.StatusUnauthorized)
	nativeReq(s.bootstrapKey, s.origin, http.StatusUnauthorized)
	nativeReq(s.bootstrapKey, "", http.StatusAccepted)
	keys := make(map[string]string)
	for range 2 {
		select {
		case started := <-launched:
			keys[started.Root] = started.Key
		case <-time.After(5 * time.Second):
			t.Fatal("project client did not launch")
		}
	}
	if keys[projectA] == "" || keys[projectB] == "" || keys[projectA] == keys[projectB] {
		t.Fatal("project keys and terminal working directories were not isolated")
	}
	if err := s.OpenProject(projectA); err == nil {
		t.Fatal("duplicate project started another client")
	}
	overlap := url.Values{"action": {"save"}, "workspace": {"default"}, "path": {filepath.Dir(projectA)}, "mode": {config.PolicyAutonomous}}
	if res := form(t, s, "/admin/execution", cookie, overlap, s.origin); res.Code != http.StatusConflict {
		t.Fatal("Diagnostics admitted a workspace overlapping an active project")
	}
	handle := s.Handler()
	ready := httptest.NewRecorder()
	handle.ServeHTTP(ready, httptest.NewRequest(http.MethodGet, s.origin+"/ready", nil))
	var state map[string]string
	if ready.Code != http.StatusOK || json.Unmarshal(ready.Body.Bytes(), &state) != nil ||
		state["status"] != "ready" || state["provider"] != "manual_handoff" || state["web_automation"] != automaticWebBlocked {
		t.Fatal("project readiness must identify manual handoff and keep Web automation blocked")
	}
	startTurn := func(key, marker string) <-chan *httptest.ResponseRecorder {
		result := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			body, _ := json.Marshal(map[string]any{
				"model": Route, "max_tokens": 20, "stream": true,
				"messages": []map[string]string{{"role": "user", "content": marker}},
			})
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, s.origin+"/v1/messages?beta=true", strings.NewReader(string(body)))
			req.Header.Set("Authorization", "Bearer "+key)
			req.Header.Set("Anthropic-Version", "2023-06-01")
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("User-Agent", "claude-cli/2.1.337 (fixture)")
			reply := httptest.NewRecorder()
			handle.ServeHTTP(reply, req)
			result <- reply
		}()
		return result
	}
	responses := make(map[string]<-chan *httptest.ResponseRecorder)
	for root, key := range keys {
		responses[root] = startTurn(key, filepath.Base(root))
	}
	broker := &readHarness{provider: s.manual}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	run := &secureTunnelRun{ctx: ctx}
	ts := httptest.NewUnstartedServer(nil)
	remote := token()
	prompts := approval.NewSilent()
	defer prompts.Close()
	secure := &secureTunnel{server: s, approvals: prompts}
	ts.Config.Handler = secure.secureMCPHandler(run, nil, ts.Listener.Addr().String(), token(), remote)
	ts.Start()
	defer ts.Close()
	peer := mcp.NewClient(&mcp.Implementation{Name: "project-test", Version: "1"}, nil)
	mcpSession, err := peer.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp",
		HTTPClient: &http.Client{Transport: fixtureBearer(remote)}, DisableStandaloneSSE: true},
		&mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
	if err != nil {
		t.Fatal(err)
	}
	defer mcpSession.Close()
	handles := make(map[string]string)
	callTool := func(name string, args map[string]string, wantError bool) *mcp.CallToolResult {
		t.Helper()
		reply, err := mcpSession.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || reply == nil || reply.IsError != wantError {
			t.Fatalf("%s (want tool error %v): %v, %v", name, wantError, reply, err)
		}
		return reply
	}
	for root := range keys {
		turn := pending(t, s, filepath.Base(root))
		capability := turn.capability
		bound, ok := broker.Bind(t.Context(), capability)
		if !ok || bound.Root != root || !bound.Trusted || !bound.Policy.Write || bound.Policy.Exec {
			t.Fatal("turn lost the operator's project scope or policy")
		}
		if !strings.Contains(turn.Prompt, capability) || strings.Contains(turn.Prompt, filepath.Base(root)) {
			t.Fatal("full harness prompt must carry only the bootstrap instructions and capability")
		}
		reply := callTool("task_context", map[string]string{"turn": capability}, false)
		var input InferenceRequest
		if err := json.Unmarshal([]byte(reply.Content[0].(*mcp.TextContent).Text), &input); err != nil ||
			len(input.Messages) != 1 || input.Messages[0].Content[0].Text != filepath.Base(root) {
			t.Fatal("task_context did not return the owning Claude request")
		}
		call := &mcp.CallToolParams{Name: "create_file", Arguments: map[string]string{
			"turn": capability, "path": "fixture.txt", "content": filepath.Base(root),
		}}
		if result, err := mcpSession.CallTool(ctx, call); err != nil || result.IsError {
			t.Fatalf("default autonomous project must create over MCP without Gateway approval: %v, %v", result, err)
		}
		for _, path := range []string{"fixture.txt", "../outside.txt"} {
			call.Arguments = map[string]string{"turn": capability, "path": path, "content": filepath.Base(root)}
			if result, err := mcpSession.CallTool(ctx, call); err != nil || !result.IsError {
				t.Fatalf("replay or traversal not refused: %v, %v", result, err)
			}
		}
		read := callTool("read_file", map[string]string{"turn": capability, "path": "fixture.txt"}, false)
		if !strings.Contains(read.Content[0].(*mcp.TextContent).Text, filepath.Base(root)) {
			t.Fatal("the tool result did not reach the connector")
		}
		handles[root] = capability
	}
	if len(prompts.List()) != 0 {
		t.Fatal("autonomous project created a Dashboard approval")
	}
	args := map[string]string{"turn": handles[projectB], "text": "DELIVERY_FIXTURE_OK"}
	callTool("task_deliver", args, false)
	select {
	case reply := <-responses[projectB]:
		if reply.Code != http.StatusOK || reply.Header().Get("X-Gateway-Handoff") != "manual" ||
			!strings.Contains(reply.Body.String(), "DELIVERY_FIXTURE_OK") ||
			!strings.Contains(reply.Body.String(), "event: message_stop") || !s.claudeSeen.Load() {
			t.Fatal("the authenticated Claude Messages stream did not finish the manual handoff")
		}
	case <-ctx.Done():
		t.Fatal("project delivery did not finish the Messages request")
	}
	callTool("task_deliver", args, false)
	callTool("task_context", map[string]string{"turn": handles[projectB]}, true)
	args["text"] = "A different answer"
	callTool("task_deliver", args, true)
	select {
	case <-responses[projectA]:
		t.Fatal("delivery finished the other Claude session")
	default:
	}
	responses[projectB] = startTurn(keys[projectB], "subsequent turn from Project B")
	handles[projectB] = pending(t, s, "subsequent turn from Project B").capability
	s.mu.Lock()
	var idA string
	for _, entry := range s.settings.RecentProjects {
		if entry.Path == projectA {
			idA = entry.ID
		}
	}
	s.mu.Unlock()
	stopA := url.Values{"action": {"stop"}, "project": {idA}}
	if res := form(t, s, "/admin/project", cookie, stopA, "https://foreign.example"); res.Code != http.StatusForbidden {
		t.Fatal("unauthorized origin stopped a project")
	}
	if res := form(t, s, "/admin/project", cookie, stopA, s.origin); res.Code != http.StatusSeeOther {
		t.Fatalf("Stop Project returned %d", res.Code)
	}
	if _, ok := broker.Bind(t.Context(), handles[projectA]); ok {
		t.Fatal("stopped project's turn is still available")
	}
	if _, ok := broker.Bind(t.Context(), handles[projectB]); !ok {
		t.Fatal("stopping one project retired another project's turn")
	}
	if res := form(t, s, "/admin/execution", cookie, url.Values{"action": {"stop-all"}}, s.origin); res.Code != http.StatusSeeOther {
		t.Fatalf("Stop All Tasks returned %d", res.Code)
	}
	for root, capability := range handles {
		if _, ok := broker.Bind(t.Context(), capability); ok {
			t.Fatal("retired turn is still usable")
		}
		select {
		case <-responses[root]:
		case <-time.After(5 * time.Second):
			t.Fatal("project request did not cancel")
		}
	}
	stop()
	for root, key := range keys {
		body, err := os.ReadFile(filepath.Join(root, "fixture.txt"))
		if err != nil || string(body) != filepath.Base(root) {
			t.Fatal("project writes became mixed")
		}
		req := httptest.NewRequest(http.MethodGet, s.origin+"/v1/models", nil)
		req.Header.Set("X-API-Key", key)
		res := httptest.NewRecorder()
		s.Handler().ServeHTTP(res, req)
		if res.Code != http.StatusUnauthorized {
			t.Fatal("closed project key is still usable")
		}
	}
	restored := start()
	if restored.settings.ProjectMode != "" || restored.projectModeLocked() != config.PolicyAutonomous ||
		len(restored.settings.RecentProjects) != 2 || len(restored.keys) != 0 {
		t.Fatal("restart did not retain recent project metadata and discard the keys")
	}
	stopRestored := restored.EnableProjects(t.Context(), client)
	defer stopRestored()
	restored.projects.ready = func(context.Context) error { return nil }
	recent := restored.settings.RecentProjects[0]
	if err := restored.openRecentProject(recent.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case opened := <-launched:
		if opened.Root != recent.Path || opened.Key == keys[recent.Path] {
			t.Fatal("recent project did not get a fresh key for its recorded directory")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("recent project did not reopen")
	}
}

func TestOpenProjectPreservesExplicitRestrictions(t *testing.T) {
	for _, tc := range []struct {
		name, global, saved, wantMode                           string
		matching, notRestored, write, exec, wantWrite, wantExec bool
	}{
		{name: "new", wantMode: config.PolicyAutonomous, wantWrite: true, wantExec: true},
		{name: "global read only", global: config.PolicyReadOnly, wantMode: config.PolicyReadOnly},
		{name: "global manual", global: config.PolicyManual, wantMode: config.PolicyManual, wantWrite: true, wantExec: true},
		{name: "exact read only", saved: config.PolicyReadOnly, matching: true, wantMode: config.PolicyReadOnly},
		{name: "saved exact path not restored", saved: config.PolicyReadOnly, matching: true, notRestored: true, wantMode: config.PolicyReadOnly},
		{name: "exact manual", saved: config.PolicyManual, matching: true, write: true, wantMode: config.PolicyManual, wantWrite: true},
		{name: "exact autonomous without writes", saved: config.PolicyAutonomous, matching: true, exec: true, wantMode: config.PolicyAutonomous, wantExec: true},
		{name: "global read only caps exact manual", global: config.PolicyReadOnly, saved: config.PolicyManual, matching: true, exec: true, write: true, wantMode: config.PolicyReadOnly},
		{name: "global manual caps exact autonomous", global: config.PolicyManual, saved: config.PolicyAutonomous, matching: true, exec: true, write: true, wantMode: config.PolicyManual, wantWrite: true, wantExec: true},
		{name: "exact launch root without saved policy", matching: true, wantMode: config.PolicyManual},
		{name: "unrelated read only", saved: config.PolicyReadOnly, wantMode: config.PolicyAutonomous, wantWrite: true, wantExec: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "data")
			s, err := NewWeb("127.0.0.1:8787", fixtureBootstrapKey, time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.OpenState(dir); err != nil {
				t.Fatal(err)
			}
			root, err := s.openDashboardWorkspace(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer root.root.Close()
			root.runner = new(proc.AppContainer)
			s.settings.ProjectMode = tc.global
			if tc.saved != "" || tc.matching {
				existing := root
				if !tc.matching {
					existing, err = s.openDashboardWorkspace(t.TempDir())
					if err != nil {
						t.Fatal(err)
					}
					defer existing.root.Close()
				}
				if tc.saved == "" {
					existing.write, existing.runner = false, nil
				}
				if !tc.notRestored {
					s.harnessRoots = map[string]harnessWorkspace{defaultHarnessWorkspace: existing}
				}
				if tc.saved != "" {
					s.settings.Execution = map[string]executionGrant{defaultHarnessWorkspace: {
						Mode: tc.saved, Scope: existing.scope, Path: existing.root.Root, Write: tc.write, Exec: tc.exec,
					}}
				}
			}
			got := s.projectWorkspaceLocked(root, false)
			if got.mode != tc.wantMode || got.write != tc.wantWrite || (got.runner != nil) != tc.wantExec {
				t.Fatalf("policy=%s write=%t exec=%t, want %s, %t, %t", got.mode, got.write, got.runner != nil, tc.wantMode, tc.wantWrite, tc.wantExec)
			}
			if got.scope == root.scope || got.root != root.root {
				t.Fatal("project did not retain the exact directory with an independent scope")
			}
		})
	}
}

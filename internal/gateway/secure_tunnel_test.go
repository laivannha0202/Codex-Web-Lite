package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/tunnel"
)

func TestSecureTunnelFixtureRequiresTunnelAndChatGPTProof(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "gateway")
	s, err := NewWeb("127.0.0.1:8787", fixtureBootstrapKey, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.OpenState(dir); err != nil {
		t.Fatal(err)
	}
	closeTunnel, err := s.ConfigureSecureTunnel(t.Context(), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer closeTunnel()
	c := s.secure
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	run := &secureTunnelRun{ctx: t.Context(), worker: new(tunnel.Supervisor),
		health: tunnel.Status{HealthOK: true, ReadyOK: true, Polled: true}}
	c.run = run
	defer func() {
		if run.probeDone != nil {
			<-run.probeDone
		}
		if run.fixture != nil {
			run.fixture.close()
		}
		c.run = nil
	}()
	ts := httptest.NewUnstartedServer(nil)
	local, remote := token(), token()
	ts.Config.Handler = c.secureMCPHandler(run, nil, ts.Listener.Addr().String(), local, remote)
	ts.Start()
	defer ts.Close()
	manager, err := NewMCPManager(ts.URL + "/mcp")
	if err != nil {
		t.Fatal(err)
	}
	manager.bearer, run.inspection = local, manager
	verify := func(mode string) *tunnelFixture {
		t.Helper()
		if err := c.verify(mode); err != nil {
			t.Fatal(err)
		}
		select {
		case <-run.probeDone:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if run.fixture == nil || !c.view().FixtureActive {
			t.Fatal("Verify Runtime did not create an active fixture")
		}
		return run.fixture
	}
	fixture := verify(config.PolicyManual)
	if deadline, ok := fixture.turn.task.context.Deadline(); !ok || time.Until(deadline) > fixtureTTL || time.Until(deadline) < 29*time.Minute {
		t.Fatal("fixture does not have a thirty-minute expiry")
	}
	if view := c.view(); !view.Connected || !view.MCPReady || view.PluginDiscovery || view.FullHarness || view.Live {
		t.Fatal("loopback inventory and polling were not kept separate from forwarded evidence")
	}
	if err := s.waitProjectTunnel(ctx); err != nil {
		t.Fatalf("healthy tunnel and authenticated MCP should admit a project: %v", err)
	}
	manager.bearer = "stale-discovery-credential"
	if c.checkProjectMCP(ctx) {
		t.Fatal("cached inventory concealed a failed fresh MCP discovery")
	}
	manager.bearer = local
	if verify(config.PolicyManual) != fixture {
		t.Fatal("Verify Runtime replaced an active fixture")
	}
	connect := func(bearer string) *mcp.ClientSession {
		t.Helper()
		peer := mcp.NewClient(&mcp.Implementation{Name: "synthetic-tunnel-test", Version: "1"}, nil)
		session, err := peer.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp",
			HTTPClient: &http.Client{Transport: fixtureBearer(bearer)}, DisableStandaloneSSE: true},
			&mcp.ClientSessionOptions{ProtocolVersion: "2026-07-28"})
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	localSession := connect(local)
	defer localSession.Close()
	reading := &mcp.CallToolParams{Name: "read_file", Arguments: map[string]string{
		"turn": fixture.turn.task.capability, "path": fixtureFile,
	}}
	if _, err := localSession.ListTools(ctx, nil); err != nil || c.view().PluginDiscovery {
		t.Fatalf("local discovery was attributed to the tunnel: %v", err)
	}
	if res, err := localSession.CallTool(ctx, reading); err != nil || !res.IsError {
		t.Fatalf("discovery credential invoked a tool: %v", err)
	}
	if err := c.confirm(fixture.turn.ID(), fixture.challenge, true, true, []string{"run_tests"}); err == nil {
		t.Fatal("accepted the challenge without a forwarded read")
	}
	remoteSession := connect(remote)
	defer remoteSession.Close()
	if c.view().PluginDiscovery {
		t.Fatal("server/discover capability handshake was reported as a catalog response")
	}
	if _, err := remoteSession.ListTools(ctx, nil); err != nil || !c.view().PluginDiscovery || c.view().FullHarness || c.view().Live {
		t.Fatalf("forwarded discovery was counted as a tool invocation: %v", err)
	}
	// A client using a cached catalog can invoke before a fresh tools/list.
	c.mu.Lock()
	run.discovery = time.Time{}
	c.mu.Unlock()
	if res, err := remoteSession.CallTool(ctx, reading); err != nil || res.IsError {
		t.Fatalf("forwarded read failed: %v", err)
	}
	if res, err := remoteSession.CallTool(ctx, &mcp.CallToolParams{Name: "task_deliver", Arguments: map[string]string{
		"turn": fixture.turn.task.capability, "text": "fixture receipt",
	}}); err != nil || !res.IsError {
		t.Fatalf("an isolated tunnel check cannot acknowledge delivery to Claude Code: %v, %v", res, err)
	}
	if view := c.view(); view.PluginDiscovery || !view.FullHarness || view.Live {
		t.Fatal("forwarded read must prove the harness independently of discovery and operator confirmation")
	}
	if err := c.confirm(fixture.turn.ID(), "incorrect", true, true, nil); err == nil {
		t.Fatal("accepted a mismatched challenge")
	}
	if err := c.confirm(fixture.turn.ID(), fixture.challenge, true, true, []string{"run_tests"}); err != nil {
		t.Fatal(err)
	}
	view := c.view()
	if !view.Live || !view.PluginMatch || slices.ContainsFunc(view.Tools, func(v secureToolStatus) bool {
		return v.Confirmed && v.Name != "read_file"
	}) {
		t.Fatal("operator confirmation did not require a receipt for each tool")
	}

	response := make(chan error, 1)
	go func() {
		res, err := remoteSession.CallTool(ctx, &mcp.CallToolParams{Name: "write_file", Arguments: map[string]string{
			"turn": fixture.turn.task.capability, "path": "live-note.txt", "content": "synthetic fixture",
		}})
		if err == nil && res.IsError {
			err = os.ErrPermission
		}
		response <- err
	}()
	waitForApproval := func() string {
		t.Helper()
		for ctx.Err() == nil {
			if pending := c.approvals.List(); len(pending) == 1 {
				return pending[0].ID
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("forwarded write did not request approval")
		return ""
	}
	approvalID := waitForApproval()
	if _, err := os.Stat(filepath.Join(fixture.path, "live-note.txt")); !os.IsNotExist(err) {
		t.Fatal("forwarded write executed before approval")
	}
	decision := form(t, s, "/admin/harness/approval", fixtureAdminCookie(t, s),
		url.Values{"action": {"allow"}, "id": {approvalID}}, s.origin)
	if decision.Code != http.StatusSeeOther || <-response != nil {
		t.Fatal("Dashboard did not approve the forward-mutation fixture")
	}
	if err := c.confirm(fixture.turn.ID(), "", true, false, []string{"write_file"}); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(c.view().Tools, func(v secureToolStatus) bool { return v.Name == "write_file" && v.Confirmed }) {
		t.Fatal("the confirmed write receipt was not retained")
	}

	if fixture.git {
		patch := &mcp.CallToolParams{Name: "apply_patch", Arguments: map[string]any{
			"turn": fixture.turn.task.capability, "apply": false,
			"patch": "diff --git a/patch-target.txt b/patch-target.txt\n--- a/patch-target.txt\n+++ b/patch-target.txt\n@@ -1 +1 @@\n-before\n+after\n",
		}}
		if res, err := remoteSession.CallTool(ctx, patch); err != nil || res.IsError {
			t.Fatalf("patch check failed: %v", err)
		}
		if slices.ContainsFunc(c.view().Tools, func(v secureToolStatus) bool { return v.Name == "apply_patch" && v.Observed }) {
			t.Fatal("patch check was recorded as a mutation")
		}
	}

	// Trigger the same context cancellation that the expiry timer delivers,
	// with an approval still pending for the retiring workspace.
	pendingWrite := make(chan bool, 1)
	go func() {
		res, err := remoteSession.CallTool(ctx, &mcp.CallToolParams{Name: "write_file", Arguments: map[string]string{
			"turn": fixture.turn.task.capability, "path": "pending.txt", "content": "must not be written",
		}})
		pendingWrite <- err == nil && res.IsError
	}()
	staleApproval := waitForApproval()
	fixture.cancel()
	if expired := c.view(); expired.FixtureActive || expired.Prompt != "" {
		t.Fatal("the expired capability is still shown")
	}
	if err := c.confirm(fixture.turn.ID(), "", true, false, nil); err == nil {
		t.Fatal("accepted a confirmation after expiry")
	}
	replacement := verify(config.PolicyManual)
	if replacement.path == fixture.path || replacement.turn.task.capability == fixture.turn.task.capability || replacement.challenge == fixture.challenge {
		t.Fatal("replacement reused the fixture workspace, challenge or capability")
	}
	if _, err := os.Stat(fixture.path); !os.IsNotExist(err) {
		t.Fatal("retired workspace was not removed")
	}
	select {
	case refused := <-pendingWrite:
		if !refused {
			t.Fatal("expiry did not refuse the pending write")
		}
	case <-ctx.Done():
		t.Fatal("pending write did not end at expiry")
	}
	decision = form(t, s, "/admin/harness/approval", fixtureAdminCookie(t, s),
		url.Values{"action": {"allow"}, "id": {staleApproval}}, s.origin)
	if decision.Code != http.StatusConflict {
		t.Fatal("expired approval could still be accepted")
	}
	if res, err := remoteSession.CallTool(ctx, reading); err != nil || !res.IsError {
		t.Fatalf("retired capability was not rejected: %v", err)
	}
	reading.Arguments = map[string]string{"turn": replacement.turn.task.capability, "path": fixtureFile}
	if res, err := remoteSession.CallTool(ctx, reading); err != nil || res.IsError {
		t.Fatalf("replacement capability could not read the new fixture: %v", err)
	}
	if err := c.confirm(fixture.turn.ID(), replacement.challenge, true, false, nil); err == nil || c.view().Live {
		t.Fatal("stale confirmation was attributed to the replacement fixture")
	}
	autonomous := verify(config.PolicyAutonomous)
	if autonomous == replacement || replacement.active() {
		t.Fatal("mode change retained a stale fixture capability")
	}
	autoCtx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	call := func(name string, args map[string]any, refused bool) {
		t.Helper()
		args["turn"] = autonomous.turn.task.capability
		result, err := remoteSession.CallTool(autoCtx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || result.IsError != refused || len(c.approvals.List()) != 0 {
			t.Fatalf("%s did not follow autonomous policy (refused=%t): %v", name, refused, err)
		}
	}
	call("write_file", map[string]any{"path": "live-note.txt", "content": "mcp ok"}, false)
	call("write_file", map[string]any{"path": "live-note.txt", "content": "mcp ok"}, true)
	call("create_file", map[string]any{"path": "live-create.txt", "content": "mcp created"}, false)
	call("create_file", map[string]any{"path": "../outside.txt", "content": "outside"}, true)
	if autonomous.git {
		call("apply_patch", map[string]any{"apply": true, "patch": "diff --git a/patch-target.txt b/patch-target.txt\n--- a/patch-target.txt\n+++ b/patch-target.txt\n@@ -1 +1 @@\n-before\n+after\n"}, false)
		if data, err := os.ReadFile(filepath.Join(autonomous.path, "patch-target.txt")); err != nil || strings.ReplaceAll(string(data), "\r\n", "\n") != "after\n" {
			t.Fatalf("autonomous patch was not written: %q, %v", data, err)
		}
	}
	if data, err := os.ReadFile(filepath.Join(autonomous.path, "live-create.txt")); err != nil || string(data) != "mcp created" {
		t.Fatalf("autonomous create was not written: %v", err)
	}
}

func TestSecureTunnelDashboardKeepsRuntimeKeyOutOfStateAndHTML(t *testing.T) {
	dir := t.TempDir()
	s, err := NewWeb("127.0.0.1:8787", fixtureBootstrapKey, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.OpenState(dir); err != nil {
		t.Fatal(err)
	}
	closeTunnel, err := s.ConfigureSecureTunnel(t.Context(), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	defer closeTunnel()
	// Refuse to execute the deliberately invalid managed file even when a
	// tunnel-client binary is available on PATH.
	binary := filepath.Join(dir, "tunnel-client-v0.0.22", "tunnel-client.exe")
	if err := os.MkdirAll(filepath.Dir(binary), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binary, []byte("not the official binary"), 0o600); err != nil {
		t.Fatal(err)
	}
	values := url.Values{
		"action": {"connect"}, "tunnel_id": {"tunnel_0123456789abcdef0123456789abcdef"},
		"plugin": {"Fixture Plugin"}, "runtime_key": {"synthetic-runtime-key-for-test-only"},
	}
	if got := form(t, s, "/admin/secure-tunnel", nil, values, s.origin); got.Code != http.StatusUnauthorized {
		t.Fatal("unauthenticated configuration was accepted")
	}
	got := form(t, s, "/admin/secure-tunnel", fixtureAdminCookie(t, s), values, s.origin)
	if got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), "integrity verification") ||
		strings.Contains(got.Body.String(), values.Get("runtime_key")) {
		t.Fatal("tampered binary was accepted or the submitted runtime key was rendered")
	}
	metadata, err := os.ReadFile(filepath.Join(dir, "gateway-state.json"))
	if err != nil || strings.Contains(string(metadata), values.Get("runtime_key")) {
		t.Fatal("runtime key appeared in metadata or could not verify state")
	}
}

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
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	run := &secureTunnelRun{ctx: ctx}
	fixture, err := c.newFixture(run, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer fixture.close()
	run.fixture = fixture
	c.run = run
	defer func() { c.run = nil }()
	ts := httptest.NewUnstartedServer(nil)
	local, remote := token(), token()
	ts.Config.Handler = c.secureMCPHandler(run, nil, ts.Listener.Addr().String(), local, remote)
	ts.Start()
	defer ts.Close()
	connect := func(bearer string) *mcp.ClientSession {
		t.Helper()
		peer := mcp.NewClient(&mcp.Implementation{Name: "synthetic-tunnel-test", Version: "1"}, nil)
		session, err := peer.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp",
			HTTPClient: &http.Client{Transport: fixtureBearer(bearer)}, DisableStandaloneSSE: true}, nil)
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
	if err := c.confirm(fixture.challenge, true, true, []string{"run_tests"}); err == nil {
		t.Fatal("accepted the challenge without a forwarded read")
	}
	remoteSession := connect(remote)
	defer remoteSession.Close()
	if _, err := remoteSession.ListTools(ctx, nil); err != nil || !c.view().PluginDiscovery || c.view().Live {
		t.Fatalf("forwarded discovery did not remain distinct from live verification: %v", err)
	}
	if res, err := remoteSession.CallTool(ctx, reading); err != nil || res.IsError || c.view().Live {
		t.Fatalf("forwarded read did not require operator corroboration: %v", err)
	}
	if err := c.confirm("incorrect", true, true, nil); err == nil {
		t.Fatal("accepted a mismatched challenge")
	}
	if err := c.confirm(fixture.challenge, true, true, []string{"run_tests"}); err != nil {
		t.Fatal(err)
	}
	view := c.view()
	if !view.Live || !view.Association || slices.ContainsFunc(view.Tools, func(v secureToolStatus) bool {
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
	var approvalID string
	for ctx.Err() == nil {
		if pending := c.approvals.List(); len(pending) == 1 {
			approvalID = pending[0].ID
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if approvalID == "" {
		t.Fatal("forwarded write did not request approval")
	}
	if _, err := os.Stat(filepath.Join(fixture.path, "live-note.txt")); !os.IsNotExist(err) {
		t.Fatal("forwarded write executed before approval")
	}
	decision := form(t, s, "/admin/harness/approval", fixtureAdminCookie(t, s),
		url.Values{"action": {"allow"}, "id": {approvalID}}, s.origin)
	if decision.Code != http.StatusSeeOther || <-response != nil {
		t.Fatal("Dashboard did not approve the forward-mutation fixture")
	}
	if err := c.confirm("", true, false, []string{"write_file"}); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(c.view().Tools, func(v secureToolStatus) bool { return v.Name == "write_file" && v.Confirmed }) {
		t.Fatal("the confirmed write receipt was not retained")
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

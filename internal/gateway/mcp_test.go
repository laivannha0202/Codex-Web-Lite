package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPManagerDiscoversStandaloneCatalog(t *testing.T) {
	s := mcp.NewServer(&mcp.Implementation{Name: "discovery-fixture", Version: "1"}, nil)
	mcp.AddTool(s, &mcp.Tool{Name: "fixture_read", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			t.Error("discovery executed a tool")
			return nil, nil, nil
		})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil)
	test := httptest.NewServer(h)
	t.Cleanup(test.Close)
	manager, err := NewMCPManager(test.URL + "/mcp")
	if err != nil {
		t.Fatal(err)
	}
	list, err := manager.List(t.Context())
	if err != nil || len(list) != 1 || list[0].Name != "fixture_read" || !list[0].ReadOnlyHint ||
		!strings.Contains(list[0].Schema, `"type": "object"`) {
		t.Fatalf("catalog: %v, %v", list, err)
	}
	for _, endpoint := range []string{"http://localhost:9000/mcp", "http://192.0.2.1:9000/mcp", test.URL + "/mcp?token=fixture", test.URL + "/other"} {
		if _, err := NewMCPManager(endpoint); err == nil {
			t.Errorf("accepted unsupported endpoint %q", endpoint)
		}
	}
}

func TestMCPServersPreserveLegacyEndpointAndIndependentState(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gateway-state.json"), []byte(`{"version":1,"settings":{"mcp_url":"http://127.0.0.1:8900/mcp"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	start := func() *Server {
		t.Helper()
		s, err := New("127.0.0.1:8787", fixtureBootstrapKey, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.OpenState(dir); err != nil {
			t.Fatal(err)
		}
		return s
	}
	first := start()
	cookie := fixtureAdminCookie(t, first)
	for _, values := range []url.Values{
		{"name": {"secondary"}, "action": {"save"}, "endpoint": {"http://127.0.0.1:8901/mcp"}},
		{"name": {"secondary"}, "action": {"disable"}},
	} {
		if got := form(t, first, "/admin/mcp", cookie, values, first.origin); got.Code != 303 {
			t.Fatalf("MCP settings returned HTTP %d", got.Code)
		}
	}
	s := start()
	if s.settings.MCPURL != "" || s.mcp[defaultMCPServer] == nil || s.mcp["secondary"] != nil ||
		s.settings.MCPServers["secondary"].URL != "http://127.0.0.1:8901/mcp" {
		t.Fatal("migration and disabled endpoint did not survive restart independently")
	}
	cookie = fixtureAdminCookie(t, s)
	if got := form(t, s, "/admin/mcp", cookie, url.Values{"name": {"secondary"}, "action": {"inspect"}}, s.origin); got.Code != 404 {
		t.Fatalf("disabled MCP inspection returned HTTP %d", got.Code)
	}
	if err := s.changeMCP("enable", "secondary", ""); err != nil || s.mcp["secondary"] == nil {
		t.Fatalf("enable server: %v", err)
	}
	if err := s.ConfigureMCP(""); err != nil || s.mcp[defaultMCPServer] != nil || s.mcp["secondary"] == nil {
		t.Fatalf("clearing CLI endpoint affected another server: %v", err)
	}
}

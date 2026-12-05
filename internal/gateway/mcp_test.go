package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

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
	if err != nil || len(list) != 1 || list[0].Name != "fixture_read" || !list[0].ReadOnlyHint {
		t.Fatalf("catalog: %v, %v", list, err)
	}
	for _, endpoint := range []string{"http://localhost:9000/mcp", "http://192.0.2.1:9000/mcp", test.URL + "/mcp?token=fixture", test.URL + "/other"} {
		if _, err := NewMCPManager(endpoint); err == nil {
			t.Errorf("accepted unsupported endpoint %q", endpoint)
		}
	}
}

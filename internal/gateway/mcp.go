package gateway

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MCPManager discovers tools on one operator-configured loopback MCP server.
// It holds no provider or workspace privileges.
type MCPManager struct {
	endpoint string
	http     *http.Client
	inspect  chan struct{}
}

type MCPTool struct {
	Name         string
	ReadOnlyHint bool
}

func NewMCPManager(endpoint string) (*MCPManager, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" || !net.ParseIP(u.Hostname()).IsLoopback() ||
		u.User != nil || u.Path != "/mcp" || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("MCP endpoint must be an HTTP numeric loopback URL with path /mcp")
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil || port == 0 {
		return nil, errors.New("MCP endpoint requires an explicit port")
	}
	return &MCPManager{
		endpoint: u.String(),
		http: &http.Client{
			Transport:     boundedMCPResponse{&http.Transport{MaxResponseHeaderBytes: 32 << 10}},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		inspect: make(chan struct{}, 1),
	}, nil
}

type boundedMCPResponse struct{ *http.Transport }

func (b boundedMCPResponse) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := b.Transport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	res.Body = struct {
		io.Reader
		io.Closer
	}{io.LimitReader(res.Body, maxBody), res.Body}
	return res, nil
}

func (m *MCPManager) List(ctx context.Context) ([]MCPTool, error) {
	select {
	case m.inspect <- struct{}{}:
		defer func() { <-m.inspect }()
	default:
		return nil, errors.New("MCP discovery already running")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "gpt-web-gateway", Version: "2"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: m.endpoint, HTTPClient: m.http, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	var tools []MCPTool
	for t, err := range session.Tools(ctx, nil) {
		if err != nil {
			return nil, err
		}
		if len(tools) == 128 || len(t.Name) > 128 {
			return nil, errors.New("MCP tool catalog exceeds the display limit")
		}
		tools = append(tools, MCPTool{Name: t.Name, ReadOnlyHint: t.Annotations != nil && t.Annotations.ReadOnlyHint})
	}
	return tools, nil
}

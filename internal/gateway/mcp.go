package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

const (
	defaultMCPServer = "default"
	maxMCPServers    = 8
)

type mcpEndpoint struct {
	URL     string `json:"url"`
	Enabled bool   `json:"enabled"`
}

// MCPManager discovers tools on one operator-configured loopback MCP server.
// It holds no provider or workspace privileges.
type MCPManager struct {
	endpoint string
	http     *http.Client
	inspect  chan struct{}
	bearer   string
}

type MCPTool struct {
	Name         string
	ReadOnlyHint bool
	Schema       string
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
	transport := m.http.Transport
	if m.bearer != "" {
		transport = mcpBearer{transport, m.bearer}
	}
	httpClient := &http.Client{Transport: transport, CheckRedirect: m.http.CheckRedirect}
	client := mcp.NewClient(&mcp.Implementation{Name: "gpt-web-gateway", Version: "2"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: m.endpoint, HTTPClient: httpClient, DisableStandaloneSSE: true,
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
		schema, err := json.MarshalIndent(t.InputSchema, "", "  ")
		if err != nil || len(schema) > 8192 {
			schema = []byte("Schema vượt giới hạn hiển thị.")
		}
		tools = append(tools, MCPTool{Name: t.Name, ReadOnlyHint: t.Annotations != nil && t.Annotations.ReadOnlyHint, Schema: string(schema)})
	}
	return tools, nil
}

type mcpBearer struct {
	http.RoundTripper
	value string
}

func (b mcpBearer) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+b.value)
	return b.RoundTripper.RoundTrip(req)
}

// ConfigureMCP preserves the CLI's default endpoint slot, including `off`.
func (s *Server) ConfigureMCP(endpoint string) error {
	if endpoint == "" {
		return s.changeMCP("remove", defaultMCPServer, "")
	}
	return s.changeMCP("save", defaultMCPServer, endpoint)
}

func (s *Server) changeMCP(action, name, endpoint string) error {
	if !config.ValidName(name) {
		return errors.New("invalid MCP server name")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.settings
	next.MCPServers = maps.Clone(next.MCPServers)
	if next.MCPServers == nil {
		next.MCPServers = make(map[string]mcpEndpoint)
	}
	entry, exists := next.MCPServers[name]
	switch action {
	case "save":
		if !exists && len(next.MCPServers) == maxMCPServers {
			return errors.New("MCP server limit reached")
		}
		entry = mcpEndpoint{URL: endpoint, Enabled: !exists || entry.Enabled}
	case "enable", "disable":
		if !exists {
			return errors.New("unknown MCP server")
		}
		entry.Enabled = action == "enable"
	case "remove":
		delete(next.MCPServers, name)
	default:
		return errors.New("unknown MCP server action")
	}
	var active *MCPManager
	if action != "remove" {
		manager, err := NewMCPManager(entry.URL)
		if err != nil {
			return err
		}
		if entry.Enabled {
			active = manager
		}
		next.MCPServers[name] = entry
	}
	if err := s.changeSettings(next); err != nil {
		return err
	}
	if previous := s.mcp[name]; previous != nil {
		previous.http.CloseIdleConnections()
	}
	if active == nil {
		delete(s.mcp, name)
	} else {
		s.mcp[name] = active
	}
	return nil
}

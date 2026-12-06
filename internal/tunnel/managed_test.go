package tunnel

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestOfficialManagedClientPollsFixture(t *testing.T) {
	bin := os.Getenv("CWL_TEST_OFFICIAL_TUNNEL")
	if bin == "" {
		t.Skip("set CWL_TEST_OFFICIAL_TUNNEL to the verified Windows x64 tunnel-client")
	}
	const id = "tunnel_0123456789abcdef0123456789abcdef"
	const key = "fixture-control-plane-key-value"
	const localToken = "fixture-mcp-discovery-credential"
	const remoteToken = "fixture-forwarding-credential"
	peer := mcp.NewServer(&mcp.Implementation{Name: "test-fixture", Version: "1"}, nil)
	mcp.AddTool(peer, &mcp.Tool{Name: "fixture_read"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "mock tool receipt"}}}, nil, nil
	})
	mcpTarget := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return peer },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	initialized := make(chan struct{}, 1)
	forwarded := make(chan string, 2)
	listAuth := make(chan string, 2)
	mcpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if r.URL.Path != "/mcp" || (auth != "Bearer "+localToken && auth != "Bearer "+remoteToken) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if auth == "Bearer "+localToken {
			select {
			case initialized <- struct{}{}:
			default:
			}
		}
		payload, _ := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		_ = r.Body.Close()
		r.Body = io.NopCloser(bytes.NewReader(payload))
		var rpc struct{ Method string }
		if json.Unmarshal(payload, &rpc) == nil && rpc.Method == "tools/list" {
			select {
			case listAuth <- auth:
			default:
			}
		}
		mcpTarget.ServeHTTP(w, r)
	}))
	defer mcpServer.Close()
	polled := make(chan struct{}, 1)
	var dispatched atomic.Bool
	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/tunnels/" + id:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		case "/v1/tunnels/" + id + "/poll":
			if r.URL.Query().Get("channel") != "main" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			select {
			case polled <- struct{}{}:
			default:
			}
			if !dispatched.Swap(true) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"commands":[{"request_id":"req_fixture_01","shard_token":"fixture-shard",
					"command_type":"jsonrpc","channel":"main","response_timeout":"10s",
					"jsonrpc":{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}}]}`))
				return
			}
			select {
			case <-time.After(200 * time.Millisecond):
			case <-r.Context().Done():
			}
			w.WriteHeader(http.StatusNoContent)
		case "/v1/tunnels/" + id + "/response":
			payload, _ := io.ReadAll(io.LimitReader(r.Body, 64<<10))
			var result struct {
				RequestID string `json:"request_id"`
			}
			_ = json.Unmarshal(payload, &result)
			if result.RequestID == "req_fixture_01" && r.Header.Get("X-Tunnel-Shard-Token") == "fixture-shard" {
				select {
				case forwarded <- string(payload):
				default:
				}
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer control.Close()
	supervisor, err := NewSupervisor(Config{Bin: bin, TunnelID: id, APIKey: key, LocalURL: mcpServer.URL + "/mcp",
		Token: remoteToken, Managed: &ManagedConfig{HealthFile: filepath.Join(t.TempDir(), "health.url"),
			DiscoveryToken: localToken}})
	if err != nil {
		t.Fatal(err)
	}
	for i, arg := range supervisor.cmd.Args {
		if strings.HasPrefix(arg, "--control-plane.base-url=") {
			supervisor.cmd.Args[i] = "--control-plane.base-url=" + control.URL
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if err := supervisor.CheckHelp(ctx); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	ready := make(chan Status, 1)
	go func() {
		done <- supervisor.Run(ctx, func(state Status) {
			if state.State == "ready" {
				select {
				case ready <- state:
				default:
				}
			}
		})
	}()
	select {
	case state := <-ready:
		if len(initialized) == 0 || len(polled) == 0 || state.PID == 0 {
			t.Fatal("reported readiness without observed startup probe and main polling")
		}
	case <-ctx.Done():
		t.Errorf("real client did not reach fixture readiness: %+v", supervisor.Status())
	}
	select {
	case payload := <-forwarded:
		if !strings.Contains(payload, "fixture_read") {
			t.Fatalf("queued tools/list did not return the fixture catalog: %s", payload)
		}
	case <-ctx.Done():
		t.Error("real client did not return the queued MCP discovery result")
	}
	select {
	case auth := <-listAuth:
		if auth != "Bearer "+remoteToken {
			t.Error("forwarded tools/list did not use the forwarding bearer")
		}
	default:
		t.Error("the queued tools/list did not arrive at the local MCP endpoint")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestInstallOfficialWindowsClient(t *testing.T) {
	if os.Getenv("CWL_DOWNLOAD_TUNNEL_TEST") != "1" {
		t.Skip("set CWL_DOWNLOAD_TUNNEL_TEST=1 to download the pinned public Windows archive")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	dir := t.TempDir()
	bin, err := InstallWindowsClient(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if discovered, err := WindowsClient(dir); err != nil || discovered != bin {
		t.Fatalf("could not reuse the verified installation: %v", err)
	}
	version, err := publicCommand(ctx, bin, "--version")
	if err != nil || !strings.Contains(version, "0.0.22+") {
		t.Fatalf("could not verify the installed binary version: %v", err)
	}
}

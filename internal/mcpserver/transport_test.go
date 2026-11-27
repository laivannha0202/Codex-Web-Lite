package mcpserver

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

func TestLoopbackAddrRefusesPublic(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:8765", "10.0.0.5:8765", ":8765"} {
		if _, err := LoopbackAddr(addr); err == nil {
			t.Errorf("LoopbackAddr(%q) accepted a non-loopback bind", addr)
		}
	}
	for _, addr := range []string{"127.0.0.1:8765", "localhost:8765", "[::1]:8765"} {
		if _, err := LoopbackAddr(addr); err != nil {
			t.Errorf("LoopbackAddr(%q): %v", addr, err)
		}
	}
}

// TestHTTPListenerRequiresTokenAndAnswersHealth is the live transport check:
// a real listener, a real 401, a real MCP initialize with the token.
func TestHTTPListenerRequiresTokenAndAnswersHealth(t *testing.T) {
	const tok = "0123456789abcdef0123456789abcdef"
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()

	w, err := workspace.Open(t.TempDir(), workspace.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	health := NewHealth()
	errCh := make(chan error, 1)
	go func() {
		errCh <- ServeHTTP(ctx, w, Version, HTTPOptions{Addr: addr, Token: tok, Ready: health})
	}()
	base := "http://" + addr
	waitUp(t, base+"/healthz")

	res, err := http.Get(base + "/mcp")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized || res.Header.Get("WWW-Authenticate") == "" {
		t.Fatalf("unauthenticated /mcp: %d %q", res.StatusCode, res.Header.Get("WWW-Authenticate"))
	}

	res, err = http.Get(base + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
		Health  struct {
			Listen string `json:"listen"`
			Tunnel string `json:"tunnel"`
		} `json:"health"`
	}
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if !body.OK || body.Version != Version || body.Health.Tunnel != "off" || body.Health.Listen != addr {
		t.Fatalf("health body: %+v", body)
	}
	if strings.Contains(string(mustRead(t, base+"/healthz")), tok) {
		t.Fatal("health leaked the bearer token")
	}

	// The real client path over Streamable HTTP.
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "smoke", Version: "0"}, nil).Connect(ctx,
		&mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: authClient(tok)}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer cs.Close()
	n := 0
	for tool, err := range cs.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		if tool.Name == "read_file" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("read_file not advertised over http")
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("serve: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("server did not stop")
	}
}

func authClient(token string) *http.Client {
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.Header.Set("Authorization", "Bearer "+token)
		return http.DefaultTransport.RoundTrip(r)
	})}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func waitUp(t *testing.T, url string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if res, err := http.Get(url); err == nil {
			res.Body.Close()
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("%s never came up", url)
}

func mustRead(t *testing.T, url string) []byte {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b := make([]byte, 4096)
	n, _ := res.Body.Read(b)
	return b[:n]
}

func TestLoadOrCreateTokenIsPrivateAndStable(t *testing.T) {
	t.Setenv("CWL_HOME", t.TempDir())
	tok, err := LoadOrCreateToken()
	if err != nil {
		t.Fatal(err)
	}
	if len(tok) < 32 {
		t.Fatalf("token too short: %q", tok)
	}
	again, err := LoadOrCreateToken()
	if err != nil || again != tok {
		t.Fatalf("token not stable: %v", err)
	}
	p, err := TokenPath()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal(err)
	}
	// The token lives in the private state dir, which carries a per-user ACL;
	// POSIX mode bits say nothing on Windows.
	if err := config.CheckPrivateDir(filepath.Dir(p)); err != nil {
		t.Fatalf("token directory is not private: %v", err)
	}
}

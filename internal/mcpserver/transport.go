package mcpserver

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// HTTPOptions describe the Streamable HTTP listener. Loopback only: the model
// reaches it through a tunnel or a reverse proxy the operator controls.
type HTTPOptions struct {
	Addr  string
	Token string // empty means no bearer auth; only allowed on loopback
	Path  string // URL path, default /mcp
}

// TokenPath is where the persisted bearer token lives in the private state dir.
func TokenPath() (string, error) {
	p, err := config.Resolve()
	if err != nil {
		return "", err
	}
	return filepath.Join(p.Root, "mcp-token"), nil
}

// LoadOrCreateToken returns the persisted bearer token, creating it 0600 the
// first time. A token is never printed by the server itself.
func LoadOrCreateToken() (string, error) {
	path, err := TokenPath()
	if err != nil {
		return "", err
	}
	if b, err := os.ReadFile(path); err == nil {
		if t := strings.TrimSpace(string(b)); t != "" {
			return t, nil
		}
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("mcp: token: %w", err)
	}
	tok := hex.EncodeToString(buf)
	if err := config.WriteFileAtomic(path, []byte(tok+"\n")); err != nil {
		return "", err
	}
	return tok, nil
}

// observable is the bounded set of state the transport probe reads. It is
// derived from the workspace and options only, never from credentials.
var errNotLoopback = errors.New("mcp: --addr must be a loopback address; expose the server with a tunnel or proxy, never directly")

// ServeHTTP runs the Streamable HTTP transport until ctx ends.
func ServeHTTP(ctx context.Context, w *workspace.Workspace, version string, opts HTTPOptions) error {
	addr := opts.Addr
	if addr == "" {
		addr = "127.0.0.1:8765"
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("mcp: bad --addr %q: %w", addr, err)
	}
	if opts.Token == "" {
		ip := net.ParseIP(host)
		if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return errNotLoopback
		}
	}
	path := opts.Path
	if path == "" {
		path = "/mcp"
	}

	srv := New(w, version)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{SessionTimeout: 30 * time.Minute})

	mux := http.NewServeMux()
	root := "/"
	if opts.Token != "" {
		mux.Handle(path, bearer(opts.Token, handler))
		mux.Handle(path+"/", bearer(opts.Token, handler))
	} else {
		mux.Handle(path, handler)
		mux.Handle(path+"/", handler)
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"ok":true,"server":"codex-web-lite","version":%q}`+"\n", version)
	})
	if path != root {
		mux.HandleFunc(root, func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		})
	}

	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = httpSrv.Shutdown(sctx)
			cancel()
		case <-done:
		}
	}()
	err = httpSrv.Serve(ln)
	close(done)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// bearer rejects any request without the exact token, comparing in constant
// time. It answers 401 with a static scheme so no OAuth metadata is implied.
func bearer(token string, next http.Handler) http.Handler {
	want := []byte(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(got), want) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="cwl"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

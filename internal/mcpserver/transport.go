package mcpserver

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/laivannha0202/codex-web-lite/internal/approval"
	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// HTTPOptions describe the Streamable HTTP listener.
type HTTPOptions struct {
	Addr      string           // must be loopback; empty means 127.0.0.1:8765
	Token     string           // required: every /mcp request must carry it
	Path      string           // URL path, default /mcp
	Ready     *Health          // liveness, optional
	Approvals *approval.Engine // local operator gate; nil refuses every side effect
	// Server builds the MCP server for one request. Nil is the plain tool
	// engine; the provider passes a factory so the same stateless endpoint also
	// carries the task tools of the turn being answered.
	Server func(w *workspace.Workspace) *mcp.Server
	// Endpoint resolves that server from the caller's own bearer instead: a
	// capability minted for a waiting turn gets that turn's tools and that
	// turn's workspace, so two conversations never share either. It wins over
	// Server.
	Endpoint *Endpoint
}

// Health is the liveness state /healthz reports. It carries no secret and no
// workspace path.
type Health struct {
	mu     sync.RWMutex
	start  time.Time
	listen string
	tunnel string // "off", "starting", "ready", "degraded", "stopped"
	detail string
}

// NewHealth starts a liveness record.
func NewHealth() *Health { return &Health{start: time.Now(), tunnel: "off"} }

// SetTunnel records the tunnel state for /healthz. detail must be secret-free.
func (h *Health) SetTunnel(state, detail string) {
	h.mu.Lock()
	h.tunnel, h.detail = state, detail
	h.mu.Unlock()
}

func (h *Health) setListen(addr string) {
	h.mu.Lock()
	h.listen = addr
	h.mu.Unlock()
}

// State is the current tunnel state and its secret-free detail.
func (h *Health) State() (string, string) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.tunnel, h.detail
}

func (h *Health) snapshotJSON() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	b, _ := json.Marshal(map[string]any{
		"listen":   h.listen,
		"tunnel":   h.tunnel,
		"detail":   h.detail,
		"uptime_s": int64(time.Since(h.start).Seconds()),
	})
	return `"health":` + string(b)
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
// first time. The server never prints it; only the operator can read it back.
func LoadOrCreateToken() (string, error) {
	path, err := TokenPath()
	if err != nil {
		return "", err
	}
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			return "", fmt.Errorf("mcp: %s is not a regular file; refusing to use it", path)
		}
		if b, err := os.ReadFile(path); err == nil {
			if t := strings.TrimSpace(string(b)); len(t) >= 32 {
				return t, nil
			}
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

// errNotLoopback refuses any listener that would be reachable from off-host.
var errNotLoopback = errors.New("mcp: --addr must be a loopback address; expose the server through the Secure MCP Tunnel or a proxy you control, never by binding a public interface")

// LoopbackAddr validates addr and returns the host part.
func LoopbackAddr(addr string) (string, error) {
	if addr == "" {
		addr = "127.0.0.1:8765"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("mcp: bad --addr %q: %w", addr, err)
	}
	if port == "" {
		return "", fmt.Errorf("mcp: --addr %q has no port", addr)
	}
	if host == "" {
		return "", errNotLoopback
	}
	if strings.EqualFold(host, "localhost") {
		return host, nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return "", errNotLoopback
	}
	return host, nil
}

// LoopbackListenAddr validates a listener address the same way and returns the
// full host:port, for a caller that binds its own socket.
func LoopbackListenAddr(addr string) (string, error) {
	host, err := LoopbackAddr(addr)
	if err != nil {
		return "", err
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", err
	}
	return net.JoinHostPort(host, port), nil
}

// ServeHTTP runs the Streamable HTTP transport until ctx ends. Sessions are
// per-connection MCP state held by the SDK; nothing of one session reaches
// another except the read-only workspace itself.
func ServeHTTP(ctx context.Context, w *workspace.Workspace, version string, opts HTTPOptions) error {
	addr := opts.Addr
	if addr == "" {
		addr = "127.0.0.1:8765"
	}
	host, err := LoopbackAddr(addr)
	if err != nil {
		return err
	}
	guarded, err := Handler(w, version, opts)
	if err != nil {
		return err
	}
	health := opts.Ready
	if health == nil {
		health = NewHealth()
	}

	path := opts.Path
	if path == "" {
		path = "/mcp"
	}
	mux := http.NewServeMux()
	mux.Handle(path, guarded)
	mux.Handle(path+"/", guarded)
	mux.HandleFunc("GET /healthz", func(rw http.ResponseWriter, r *http.Request) {
		// Health is a liveness signal only: no workspace path, no tunnel key.
		rw.Header().Set("Content-Type", "application/json")
		rw.Header().Set("Cache-Control", "no-store")
		fmt.Fprintf(rw, `{"ok":true,"server":"codex-web-lite","version":%q,%s}`+"\n",
			version, health.snapshotJSON())
	})
	mux.HandleFunc("/", func(rw http.ResponseWriter, r *http.Request) {
		http.NotFound(rw, r)
	})

	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           http.MaxBytesHandler(mux, 16<<20),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, mustPort(addr)))
	if err != nil {
		return err
	}
	health.setListen(ln.Addr().String())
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

func mustPort(addr string) string {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "8765"
	}
	return port
}

// bearer rejects any request without the exact token, comparing in constant
// time. It answers 401 with a static scheme so no OAuth metadata is implied.
func bearer(token string, next http.Handler) http.Handler {
	want := []byte(token)
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(got), want) != 1 {
			rw.Header().Set("WWW-Authenticate", `Bearer realm="cwl"`)
			http.Error(rw, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(rw, r)
	})
}

// Handler is the guarded MCP endpoint alone, for a caller that mounts it in
// its own listener (the provider serves the turn's tools beside its Responses
// port). Stateless on purpose: every tunnel command is its own POST carrying no
// session id, and the 2026-07-28 discovery probe sends a bare
// `server/discover` with no session at all. Stateless serves both shapes.
//
// With Endpoint set, the caller's bearer decides which session answers: a
// capability minted for a waiting turn gets that turn's tools and that turn's
// workspace, every other accepted bearer gets the shared one.
func Handler(w *workspace.Workspace, version string, opts HTTPOptions) (http.Handler, error) {
	if len(opts.Token) < 32 {
		return nil, errors.New("mcp: a bearer token of at least 32 characters is required")
	}
	ep := opts.Endpoint
	if ep == nil {
		if path := opts.Path; path != "" && !strings.HasPrefix(path, "/") {
			return nil, fmt.Errorf("mcp: --path %q must start with /", path)
		}
		srv := New(w, version, opts.Approvals)
		ep = NewEndpoint(func() *workspace.Workspace { return w }, nil)
		ep.sess = srv
	}
	guard := bearerE(opts.Token, ep)
	h := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		srv, _ := ep.Server(r.Context(), tokenOf(r))
		return srv
	}, &mcp.StreamableHTTPOptions{Stateless: true})
	return guard(h), nil
}

// bearerE is bearer plus the capability check: the shared bearer is always
// accepted, and so is any token the endpoint can bind to a waiting turn. A
// well-formed token that names no turn is refused with the same static 401, so
// a stale connector learns nothing about the board.
func bearerE(shared string, ep *Endpoint) func(http.Handler) http.Handler {
	want := []byte(shared)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			ok := subtle.ConstantTimeCompare([]byte(got), want) == 1
			if !ok && len(got) >= 32 {
				_, ok = ep.src.Bind(r.Context(), got)
			}
			if !ok {
				rw.Header().Set("WWW-Authenticate", `Bearer realm="cwl"`)
				http.Error(rw, "unauthorized", http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(rw, r)
		})
	}
}

// tokenOf is the bearer this request presented, already validated.
func tokenOf(r *http.Request) string {
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}

// Package dashboard is the local, loopback-only web UI. It is the everyday
// surface: saved connections, workspaces, approvals, logs, diagnostics.
//
// Security here is not decorative. The listener refuses anything but a loopback
// address, every request must carry the session cookie obtained from the
// one-time bootstrap link printed on the console, the Host header must name this
// listener (so a rebinding DNS trick cannot pose as us), mutations need a CSRF
// header and a matching Origin, and responses forbid framing and caching. The
// dashboard is never part of the MCP tunnel: that forwards only the MCP port.
package dashboard

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/app"
	"github.com/laivannha0202/codex-web-lite/internal/loopnet"
	"github.com/laivannha0202/codex-web-lite/internal/security"
)

//go:embed web
var webFS embed.FS

// Options configure one dashboard listener.
type Options struct {
	Addr    string // loopback, e.g. 127.0.0.1:8788
	Version string
	// OpenURL is called with the bootstrap URL so the caller can open a
	// browser. Nil disables it.
	OpenURL func(string)
	// FirstRun opens the wizard even when a connection is saved.
	FirstRun bool
	// Page is the tab the page starts on: overview, settings or logs.
	Page string
}

// Server owns the listener, the session and the bootstrap token.
type Server struct {
	mgr     *app.Manager
	opt     Options
	addr    string
	boot    string // one-time link token, memory only
	session string // cookie value, memory only
	csrf    string
	mu      sync.Mutex
	used    bool
	picking atomic.Bool // one native folder dialog at a time
	page    *fs.FS
	started time.Time
}

// New prepares the dashboard without listening.
func New(mgr *app.Manager, opt Options) (*Server, error) {
	host, port, err := net.SplitHostPort(opt.Addr)
	if err != nil {
		return nil, fmt.Errorf("dashboard: %q: %w", opt.Addr, err)
	}
	ip := net.ParseIP(host)
	if !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
		return nil, errors.New("dashboard: the listener must be a loopback address; the dashboard is never exposed off-host")
	}
	if p, err := strconvPort(port); err != nil || p == 0 {
		return nil, fmt.Errorf("dashboard: port %q is not usable", port)
	}
	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		return nil, err
	}
	s := &Server{
		mgr:     mgr,
		opt:     opt,
		addr:    opt.Addr,
		boot:    randHex(32),
		session: randHex(32),
		csrf:    randHex(32),
		page:    &sub,
		started: time.Now(),
	}
	return s, nil
}

// BootstrapURL is the one-time link that installs the session cookie.
func (s *Server) BootstrapURL() string {
	return "http://" + s.addr + "/?t=" + s.boot
}

// Serve runs until ctx ends.
func (s *Server) Serve(ctx context.Context) error {
	if ctx.Err() != nil {
		return nil
	}
	ln, err := loopnet.Listen(s.addr)
	if err != nil {
		return fmt.Errorf("dashboard: listen: %w", err)
	}
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	done := make(chan error, 1)
	go func() { done <- srv.Serve(ln) }()
	if s.opt.OpenURL != nil {
		s.opt.OpenURL(s.BootstrapURL())
	}
	select {
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(sctx)
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// Handler is the whole routing surface, for tests.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.root)
	mux.HandleFunc("/app.js", s.static("app.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("/style.css", s.static("style.css", "text/css; charset=utf-8"))
	mux.HandleFunc("/api/session", s.api(s.sessionInfo))
	mux.HandleFunc("/api/status", s.api(s.status))
	mux.HandleFunc("/api/stream", s.stream)
	mux.HandleFunc("/api/connections", s.mutate(s.saveConnection))
	mux.HandleFunc("/api/connections/delete", s.mutate(s.deleteConnection))
	mux.HandleFunc("/api/connections/key", s.mutate(s.saveKey))
	mux.HandleFunc("/api/workspaces", s.mutate(s.saveWorkspace))
	mux.HandleFunc("/api/workspaces/delete", s.mutate(s.deleteWorkspace))
	mux.HandleFunc("/api/workspaces/pick", s.mutate(s.pickFolder))
	mux.HandleFunc("/api/start", s.mutate(s.start))
	mux.HandleFunc("/api/stop", s.mutate(s.stop))
	mux.HandleFunc("/api/restart", s.mutate(s.restart))
	mux.HandleFunc("/api/reconnect", s.mutate(s.reconnect))
	mux.HandleFunc("/api/approvals", s.api(s.approvals))
	mux.HandleFunc("/api/approvals/decide", s.mutate(s.decide))
	mux.HandleFunc("/api/tools", s.api(s.tools))
	mux.HandleFunc("/api/logs", s.api(s.logs))
	mux.HandleFunc("/api/settings", s.api(s.settings))
	mux.HandleFunc("/api/settings/save", s.mutate(s.saveSettings))
	mux.HandleFunc("/api/diagnostics", s.api(s.diagnostics))
	mux.HandleFunc("/api/provider", s.api(s.providerState))
	mux.HandleFunc("/api/provider/save", s.mutate(s.saveProvider))
	mux.HandleFunc("/api/provider/start", s.mutate(s.providerStart))
	mux.HandleFunc("/api/provider/stop", s.mutate(s.providerStop))
	mux.HandleFunc("/api/provider/test", s.mutate(s.providerTest))
	mux.HandleFunc("/api/provider/catalog", s.mutate(s.catalogRefresh))
	mux.HandleFunc("/api/provider/token", s.mutate(s.tokenRotate))
	mux.HandleFunc("/api/codex", s.api(s.codexInfo))
	mux.HandleFunc("/api/provider/task/claim", s.mutate(s.providerTaskClaim))
	mux.HandleFunc("/api/provider/task/cancel", s.mutate(s.providerTaskCancel))
	mux.HandleFunc("/api/codex/install", s.mutate(s.codexInstall))
	mux.HandleFunc("/api/codex/remove", s.mutate(s.codexRemove))
	mux.HandleFunc("/api/codex/launch", s.mutate(s.codexLaunch))
	mux.HandleFunc("/api/install", s.mutate(s.install))
	mux.HandleFunc("/api/codex/diagnose", s.api(s.codexDiagnose))
	mux.HandleFunc("/api/roots/add", s.mutate(s.rootsAdd))
	mux.HandleFunc("/api/roots/remove", s.mutate(s.rootsRemove))
	mux.HandleFunc("/api/policy", s.mutate(s.policySave))
	return s.guard(mux)
}

// guard applies the transport-level rules before any handler runs.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		// DNS rebinding: a browser trick cannot make the Host header name a
		// host that is not this listener.
		if !s.hostOK(r.Host) {
			http.Error(w, "dashboard: unexpected host", http.StatusMisdirectedRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// hostOK requires the Host header to name exactly this listener.
func (s *Server) hostOK(host string) bool {
	name, port, err := net.SplitHostPort(host)
	if err != nil || port != s.port() {
		return false
	}
	return strings.EqualFold(name, "localhost") || name == "127.0.0.1" || name == "[::1]"
}

// originOK requires a mutating request to come from this page.
func (s *Server) originOK(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return false // a browser always sends it for a JSON POST; curl must use the API token path
	}
	u, err := url.Parse(o)
	if err != nil || u.Scheme != "http" {
		return false
	}
	return s.hostOK(u.Host)
}

// authed reports whether the request carries this process's session cookie.
func (s *Server) authed(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.session)) == 1
}

// csrfOK compares the per-session token a mutating call must echo.
func (s *Server) csrfOK(r *http.Request) bool {
	got := r.Header.Get("X-CWL-CSRF")
	return got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(s.csrf)) == 1
}

// api wraps a read-only handler with the session check.
func (s *Server) api(h func(http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authed(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "open the dashboard link printed in the console"})
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		h(w, r)
	}
}

// mutate wraps a state-changing handler with session, origin and CSRF checks.
func (s *Server) mutate(h func(http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST required"})
			return
		}
		if !s.authed(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not signed in"})
			return
		}
		if !s.originOK(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "origin does not match this dashboard"})
			return
		}
		if !s.csrfOK(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "missing or stale CSRF token; reload the page"})
			return
		}
		h(w, r)
	}
}

// root serves the shell, exchanging the bootstrap token for the session cookie.
func (s *Server) root(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if t := r.URL.Query().Get("t"); t != "" {
		s.mu.Lock()
		fresh := !s.used && subtle.ConstantTimeCompare([]byte(t), []byte(s.boot)) == 1
		if fresh {
			s.used = true
		}
		s.mu.Unlock()
		if fresh {
			http.SetCookie(w, &http.Cookie{
				Name: cookieName, Value: s.session, Path: "/", HttpOnly: true,
				SameSite: http.SameSiteStrictMode, MaxAge: 12 * 3600,
			})
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
	}
	if !s.authed(r) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, deniedPage)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	http.ServeFileFS(w, r, *s.page, "index.html")
}

// static serves one embedded asset.
func (s *Server) static(name, ctype string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authed(r) {
			http.NotFound(w, r)
			return
		}
		b, err := fs.ReadFile(*s.page, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", ctype)
		w.Write(b)
	}
}

// port is this listener's port, as a string.
func (s *Server) port() string {
	_, p, _ := net.SplitHostPort(s.addr)
	return p
}

const cookieName = "cwl_session"

// randHex returns n random bytes as hex; a failure to read entropy is fatal
// rather than a weak token.
func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("dashboard: no entropy: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// writeJSON answers with one JSON value.
func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// readJSON decodes a bounded request body.
func readJSON(r *http.Request, v any) error {
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return err
	}
	if len(b) == 0 {
		return errors.New("empty body")
	}
	return json.Unmarshal(b, v)
}

// errText is one line, redacted, for a response body.
func errText(err error) string {
	return security.Redact(strings.ReplaceAll(err.Error(), "\n", " "))
}

// strconvPort validates a decimal port.
func strconvPort(p string) (int, error) {
	n := 0
	if p == "" || len(p) > 5 {
		return 0, errors.New("not a port")
	}
	for _, r := range p {
		if r < '0' || r > '9' {
			return 0, errors.New("not a port")
		}
		n = n*10 + int(r-'0')
	}
	if n < 1 || n > 65535 {
		return 0, errors.New("out of range")
	}
	return n, nil
}

// deniedPage is what a browser without a session sees.
const deniedPage = `<!doctype html><meta charset="utf-8"><title>cwl</title>
<body style="font:15px/1.6 system-ui;background:#111;color:#eee;padding:2rem">
<h1>cwl dashboard</h1>
<p>This page needs the sign-in link printed by <code>cwl</code> on its console.</p>
<p>Look for a line like <code>dashboard: http://127.0.0.1:8788/?t=…</code> and open it once.</p>
<p>Stop the process and start it again to get a fresh link.</p>
</body>`

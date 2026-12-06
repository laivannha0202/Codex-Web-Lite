// Package tunnel supervises the official OpenAI Secure MCP Tunnel client.
//
// It does not implement the tunnel protocol. It locates the official binary,
// builds an argument vector that keeps every credential out of argv and out of
// logs, runs `doctor` diagnostics, marks readiness from the client's own
// /readyz, restarts a dead client with bounded backoff, and shuts the group
// down with the workspace on SIGINT.
package tunnel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/proc"
	"github.com/laivannha0202/codex-web-lite/internal/security"
)

// Env names the operator provides. Values are passed through the child
// environment, never through argv: a tunnel API key must not be readable in
// another user's process list.
const (
	EnvBinary = "CWL_TUNNEL_CLIENT"
	EnvTunnel = "CWL_TUNNEL_ID"
	EnvAPIKey = "CONTROL_PLANE_API_KEY"
	// EnvMCPAuth carries the local listener's Authorization header. The client
	// resolves `env:` header values, so the token never lands in argv or a file.
	EnvMCPAuth = "CWL_MCP_AUTH"
	envTunnelD = "CONTROL_PLANE_TUNNEL_ID"
	// ReleasesURL is where the official client comes from. The product never
	// downloads it by itself: installing a binary needs the operator.
	ReleasesURL = "https://github.com/openai/tunnel-client/releases"
	// VaultKey is the keystore entry for the runtime API key. env:CONTROL_PLANE_API_KEY
	// still takes precedence when the operator sets it explicitly.
	VaultKey = "tunnel-api-key"
)

// Config is one supervised run.
type Config struct {
	// TunnelID and APIKey are the tunnel identity. Read from the environment
	// when the fields are empty.
	TunnelID string
	APIKey   string
	// LocalURL is the loopback MCP endpoint the client forwards to.
	LocalURL string
	// Token is the bearer token the local listener requires. It reaches the
	// client through an `env:` header reference, so no copy ever touches disk.
	Token  string
	Bin    string // explicit binary path; empty means Discover()
	Health string // client health base URL, default http://127.0.0.1:8790
	Log    func(string)
	// Managed runs the main MCP channel on a client-owned ephemeral health port.
	// Its separate discovery credential is for startup probes only.
	Managed *ManagedConfig
	// ReadyDelay is how long the client may take to report readiness before
	// the supervisor reports it as slow (not fatal).
	ReadyDelay time.Duration
}

// Command is a resolved invocation: argv plus the environment overlay it needs.
type Command struct {
	Path string
	Args []string
	Env  []string
}

// Discover locates the official tunnel-client binary: explicit flag, the
// environment, PATH, then the well-known install locations.
func Discover(explicit string) (string, error) {
	candidates := []string{}
	if explicit != "" {
		candidates = append(candidates, explicit)
	}
	if p := os.Getenv(EnvBinary); p != "" {
		candidates = append(candidates, p)
	}
	if p, err := exec.LookPath(binaryName()); err == nil {
		candidates = append(candidates, p)
	}
	candidates = append(candidates, knownLocations()...)
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if fi, err := os.Stat(c); err == nil && !fi.IsDir() {
			return c, nil
		}
	}
	return "", fmt.Errorf("tunnel-client not found: install the official client (https://github.com/openai/tunnel-client/releases) or pass --tunnel-client PATH")
}

func binaryName() string {
	if runtime.GOOS == "windows" {
		return "tunnel-client.exe"
	}
	return "tunnel-client"
}

func knownLocations() []string {
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "windows":
		var out []string
		if v := os.Getenv("LOCALAPPDATA"); v != "" {
			out = append(out, v+`\Programs\tunnel-client\`+binaryName(), v+`\tunnel-client\`+binaryName())
		}
		if home != "" {
			out = append(out, home+`\bin\`+binaryName(), home+`\go\bin\`+binaryName())
		}
		return out
	case "darwin":
		return []string{"/opt/homebrew/bin/" + binaryName(), "/usr/local/bin/" + binaryName()}
	default:
		if home == "" {
			return []string{"/usr/local/bin/" + binaryName()}
		}
		return []string{home + "/.local/bin/" + binaryName(), "/usr/local/bin/" + binaryName()}
	}
}

// Build returns the argument vector for `tunnel-client run`. Both secrets are
// referenced by environment variable name, never spelled out in argv or in a
// file on disk.
func Build(cfg Config) (Command, error) {
	tunnelID := firstNonEmpty(cfg.TunnelID, os.Getenv(EnvTunnel), os.Getenv(envTunnelD))
	if tunnelID == "" {
		return Command{}, errors.New("tunnel: no tunnel id (pass --tunnel-id or set " + EnvTunnel + ")")
	}
	apiKey := firstNonEmpty(cfg.APIKey, os.Getenv(EnvAPIKey))
	if apiKey == "" {
		return Command{}, errors.New("tunnel: no runtime API key (set " + EnvAPIKey + " or run: cwl tunnel key set)")
	}
	if cfg.LocalURL == "" {
		return Command{}, errors.New("tunnel: a local MCP URL is required")
	}
	u, err := url.Parse(cfg.LocalURL)
	if err != nil || u.Scheme != "http" || u.Host == "" {
		return Command{}, fmt.Errorf("tunnel: local URL %q must be http on loopback", cfg.LocalURL)
	}
	if host, _, _ := net.SplitHostPort(u.Host); !isLoopbackHost(host) {
		return Command{}, fmt.Errorf("tunnel: local URL %q must point at loopback", cfg.LocalURL)
	}
	if cfg.Token == "" {
		return Command{}, errors.New("tunnel: the local bearer token is required")
	}
	health := cfg.Health
	if health == "" {
		health = "http://127.0.0.1:8790"
	}
	bin, err := Discover(cfg.Bin)
	if err != nil {
		return Command{}, err
	}
	args := []string{
		"run",
		"--control-plane.tunnel-id=" + tunnelID,
		// The key is read from the child environment by name, never placed on
		// the command line.
		"--control-plane.api-key=env:" + EnvAPIKey,
		"--mcp.server-url=" + cfg.LocalURL,
		// `env:` names the variable; its value is the whole header value, so
		// neither the token nor the file it would live in ever exists.
		"--mcp.extra-headers=Authorization: env:" + EnvMCPAuth,
		"--mcp.discovery-extra-headers=Authorization: env:" + EnvMCPAuth,
		// Our listener serves a static credential, so OAuth discovery is off.
		"--mcp.oauth-discovery=disabled",
		"--mcp.startup-wait-timeout=30s",
		"--health.listen-addr=" + strings.TrimPrefix(health, "http://"),
	}
	command := Command{Path: bin, Args: args, Env: []string{
		EnvAPIKey + "=" + apiKey,
		EnvMCPAuth + "=Bearer " + cfg.Token,
	}}
	if cfg.Managed != nil {
		cfg.Managed.configure(&command)
	}
	return command, nil
}

// DoctorArgs is `tunnel-client doctor` with the same secret handling: the key
// and the tunnel id are named by reference, never spelled out. localURL is the
// MCP target the daemon will forward to, so the report can validate it instead
// of skipping the MCP section.
func DoctorArgs(tunnelID, localURL string) []string {
	args := []string{
		"doctor", "--explain",
		"--control-plane.tunnel-id=" + tunnelID,
		"--control-plane.api-key=env:" + EnvAPIKey,
	}
	if localURL != "" {
		args = append(args, "--mcp.server-url="+localURL)
	}
	return args
}

// Doctor runs the client's own `doctor` diagnostics once and returns its
// combined output with any credential value redacted. The client reports on
// stdout, so both streams are captured; the exit status is returned as-is.
func (s *Supervisor) Doctor(ctx context.Context) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, s.cmd.Path, DoctorArgs(s.id(), s.cfg.LocalURL)...)
	cmd.Env = append(proc.ChildEnv(), s.cmd.Env...)
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(security.Redact(string(out)))
	if err != nil {
		return text, fmt.Errorf("doctor: %w", err)
	}
	return text, nil
}

// id is the tunnel id this supervisor was built for.
func (s *Supervisor) id() string {
	return firstNonEmpty(s.cfg.TunnelID, os.Getenv(EnvTunnel), os.Getenv(envTunnelD))
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// isLoopbackHost reports whether host names this machine only.
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Status is the supervisor's observation of the client.
type Status struct {
	State     string `json:"state"` // stopped | starting | ready | degraded
	HealthOK  bool   `json:"health_ok"`
	ReadyOK   bool   `json:"ready_ok"`
	Polled    bool   `json:"polled"` // one successful control-plane poll observed
	HTTPCode  int    `json:"http_code,omitempty"`
	Restarts  int    `json:"restarts"`
	PID       int    `json:"pid,omitempty"`
	Detail    string `json:"detail,omitempty"`
	CheckedAt string `json:"checked_at,omitempty"`
}

// Supervisor runs one tunnel client and keeps it up while ctx lives.
type Supervisor struct {
	cfg     Config
	cmd     Command
	health  string
	client  *http.Client
	log     func(string)
	restart atomic.Int32
	status  atomic.Pointer[Status]
	mu      sync.Mutex
	proc    *proc.Process
}

// NewSupervisor resolves the binary and argument vector without starting it.
func NewSupervisor(cfg Config) (*Supervisor, error) {
	cmd, err := Build(cfg)
	if err != nil {
		return nil, err
	}
	health := healthURL(cfg.Health)
	logf := cfg.Log
	if logf == nil {
		logf = func(string) {}
	}
	s := &Supervisor{
		cfg: cfg, cmd: cmd, health: health, log: logf,
		client: &http.Client{
			Timeout:       2 * time.Second,
			Transport:     &http.Transport{MaxResponseHeaderBytes: 32 << 10},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
	s.status.Store(&Status{State: "stopped"})
	return s, nil
}

// Command is the resolved invocation, for `--print-command` diagnostics.
func (s *Supervisor) Command() Command { return s.cmd }

// Status is the latest observation.
func (s *Supervisor) Status() Status { return *s.status.Load() }

// Check probes the client's own surfaces. Health, readiness and a real
// control-plane poll are separate on purpose: `/readyz` answers 200 as soon as
// the daemon is up, even when its polls are rejected (`startup catalog
// failed`), so only the poll metric proves ChatGPT can reach this server.
func (s *Supervisor) Check(ctx context.Context) Status {
	st := Status{CheckedAt: time.Now().UTC().Format(time.RFC3339), Restarts: int(s.restart.Load())}
	s.mu.Lock()
	if s.proc != nil {
		st.PID = s.proc.Cmd.Process.Pid
	}
	s.mu.Unlock()
	base := s.health
	if s.cfg.Managed != nil {
		base = s.cfg.Managed.healthBase()
	}
	if base != "" {
		st.HealthOK, st.HTTPCode = s.probe(ctx, base, "/healthz")
		if st.HealthOK {
			st.ReadyOK, _ = s.probe(ctx, base, "/readyz")
			st.Polled = s.polled(ctx, base)
		}
	}
	switch {
	case st.HealthOK && st.ReadyOK && st.Polled:
		st.State = "ready"
	case st.HealthOK && st.ReadyOK:
		st.State = "starting"
		st.Detail = "no successful control-plane poll yet"
	case st.HealthOK:
		st.State = "degraded"
		st.Detail = "ready endpoint does not answer"
	case st.PID != 0:
		st.State = "degraded"
		st.Detail = "process is running but its health endpoint does not answer"
	default:
		st.State = "stopped"
	}
	if st.State != "ready" && st.Restarts > 0 {
		st.Detail = fmt.Sprintf("%d restarts; %s", st.Restarts, st.Detail)
	}
	s.status.Store(&st)
	return st
}

// polled reads the client's Prometheus metric for the last successful poll.
func (s *Supervisor) polled(ctx context.Context, base string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/metrics", nil)
	if err != nil {
		return false
	}
	res, err := s.client.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(body), "\n") {
		v, ok := strings.CutPrefix(line, "commands_poll_last_successful_timestamp_seconds")
		if !ok {
			continue
		}
		if i := strings.IndexByte(v, '}'); i >= 0 {
			v = v[i+1:]
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err == nil && f > 0 && (s.cfg.Managed == nil || s.cfg.Managed.recentPoll(f)) {
			return true
		}
	}
	return false
}

func (s *Supervisor) probe(ctx context.Context, base, pathname string) (bool, int) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+pathname, nil)
	if err != nil {
		return false, 0
	}
	res, err := s.client.Do(req)
	if err != nil {
		return false, 0
	}
	defer res.Body.Close()
	return res.StatusCode == http.StatusOK, res.StatusCode
}

// Run starts the client and restarts it after an unexpected exit, with capped
// exponential backoff, until ctx is cancelled. Context cancellation stops the
// client gracefully and returns nil.
func (s *Supervisor) Run(ctx context.Context, ready func(Status)) error {
	backoff := time.Second
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil
		}
		if s.cfg.Managed != nil {
			if err := s.cfg.Managed.clearHealth(); err != nil {
				return err
			}
		}
		p, err := proc.Start(ctx, s.cmd.Path, "", s.cmd.Args, append(proc.ChildEnv(), s.cmd.Env...))
		if err != nil {
			return err
		}
		s.mu.Lock()
		s.proc = p
		s.mu.Unlock()
		s.log(fmt.Sprintf("tunnel-client started (pid %d)", p.Cmd.Process.Pid))
		watchDone := make(chan struct{})
		watchStopped := make(chan struct{})
		watchCtx, stopWatch := context.WithCancel(ctx)
		go func() {
			defer close(watchStopped)
			s.watch(watchCtx, ready, watchDone)
		}()
		select {
		case <-p.Done():
		case <-ctx.Done():
			_ = p.Stop(5 * time.Second)
		}
		close(watchDone)
		stopWatch()
		<-watchStopped
		_ = p.Stop(5 * time.Second)
		s.mu.Lock()
		s.proc = nil
		s.mu.Unlock()
		if ctx.Err() != nil {
			return nil
		}
		tail := ""
		if s.cfg.Managed == nil {
			tail = strings.TrimSpace(security.Redact(p.StderrTail()))
		}
		if tail != "" {
			s.log("tunnel-client exited: " + lastLine(tail))
		}
		if attempt >= 20 {
			return fmt.Errorf("tunnel: client keeps exiting; last output: %s", lastLine(tail))
		}
		s.restart.Add(1)
		s.status.Store(&Status{State: "degraded", Detail: "client exited; restarting in " + backoff.String(), Restarts: int(s.restart.Load())})
		s.log(fmt.Sprintf("tunnel-client restarting in %s", backoff))
		select {
		case <-time.After(backoff):
		case <-ctx.Done():
			return nil
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

// watch polls the client's state and reports every transition. A tunnel that
// never polls the control plane successfully is reported as `starting`, never
// as ready, so the operator sees an honest state.
func (s *Supervisor) watch(ctx context.Context, ready func(Status), done <-chan struct{}) {
	delay := s.cfg.ReadyDelay
	if delay <= 0 {
		delay = 30 * time.Second
	}
	deadline := time.Now().Add(delay)
	var last Status
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-tick.C:
		}
		st := s.Check(ctx)
		if st.State != last.State || st.Detail != last.Detail ||
			st.HealthOK != last.HealthOK || st.ReadyOK != last.ReadyOK || st.Polled != last.Polled {
			last = st
			if st.State == "ready" {
				s.log("tunnel ready: control-plane polling confirmed")
			}
			if ready != nil {
				ready(st)
			}
		}
		if st.State != "ready" && time.Now().After(deadline) {
			s.log("tunnel not ready: " + st.State + " — " + st.Detail)
			deadline = time.Now().Add(delay)
		}
	}
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	line := strings.TrimSpace(lines[len(lines)-1])
	if len(line) > 300 {
		line = line[:300] + "…"
	}
	return line
}

// healthURL accepts the saved `host:port` as well as a full base URL. A bare
// host:port used to become a URL with scheme "127.0.0.1", so every probe failed
// and the dashboard reported `degraded` while the client answered a direct
// check — the contradiction the operator saw. One normalization, here.
func healthURL(raw string) string {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return "http://127.0.0.1:8790"
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	return raw
}

// envKeys are the credential-bearing variable names this package reads.
var envKeys = []string{EnvAPIKey, EnvMCPAuth, EnvTunnel, envTunnelD}

// RedactEnv removes credential values from a slice of KEY=VALUE pairs, for
// diagnostic printing.
func RedactEnv(env []string) []string {
	out := slices.Clone(env)
	for i, kv := range out {
		for _, k := range envKeys {
			if strings.HasPrefix(kv, k+"=") {
				out[i] = k + "=[REDACTED]"
			}
		}
	}
	return out
}

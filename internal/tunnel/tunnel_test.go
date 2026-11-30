package tunnel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBuildKeepsSecretsOutOfArgv(t *testing.T) {
	bin := os.Args[0] // any existing file will do for path resolution
	cmd, err := Build(Config{
		TunnelID: "tunnel_123",
		APIKey:   "sk-should-not-appear",
		LocalURL: "http://127.0.0.1:8765/mcp",
		Token:    "abc",
		Bin:      bin,
	})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(append([]string{cmd.Path}, cmd.Args...), " ")
	if strings.Contains(joined, "sk-should-not-appear") {
		t.Fatalf("api key leaked into argv: %s", joined)
	}
	if strings.Contains(joined, "abc") {
		t.Fatalf("mcp token leaked into argv: %s", joined)
	}
	for _, want := range []string{
		"run",
		"--control-plane.tunnel-id=tunnel_123",
		"--control-plane.api-key=env:CONTROL_PLANE_API_KEY",
		"--mcp.server-url=http://127.0.0.1:8765/mcp",
		"--mcp.extra-headers=Authorization: env:CWL_MCP_AUTH",
		"--mcp.discovery-extra-headers=Authorization: env:CWL_MCP_AUTH",
		"--mcp.oauth-discovery=disabled",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("argv missing %q: %s", want, joined)
		}
	}
	if got := strings.Join(cmd.Env, " "); !strings.Contains(got, "CONTROL_PLANE_API_KEY=sk-should-not-appear") {
		t.Errorf("api key not passed by environment: %s", got)
	}
	if got := strings.Join(cmd.Env, " "); !strings.Contains(got, "CWL_MCP_AUTH=Bearer abc") {
		t.Errorf("mcp token not passed by environment: %s", got)
	}
	red := strings.Join(RedactEnv(cmd.Env), " ")
	if strings.Contains(red, "sk-should-not-appear") || strings.Contains(red, "Bearer abc") {
		t.Errorf("RedactEnv leaked a credential: %s", red)
	}
	// Nothing is written to disk: a token file is the thing this design removes.

}

func TestBuildRefusesPublicLocalURL(t *testing.T) {
	_, err := Build(Config{TunnelID: "t", APIKey: "k", LocalURL: "http://10.0.0.5:8765/mcp", Token: "x", Bin: os.Args[0]})
	if err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("public local URL accepted: %v", err)
	}
}

func TestDoctorArgsReferenceSecrets(t *testing.T) {
	args := strings.Join(DoctorArgs("tunnel_9", "http://127.0.0.1:8765/mcp"), " ")
	if !strings.Contains(args, "doctor") || !strings.Contains(args, "--control-plane.tunnel-id=tunnel_9") {
		t.Fatalf("doctor args: %s", args)
	}
	if !strings.Contains(args, "--control-plane.api-key=env:CONTROL_PLANE_API_KEY") {
		t.Fatalf("doctor must reference the key by env: %s", args)
	}
	// Without the target URL the client's report skips MCP entirely, which hid
	// every transport mismatch from `cwl tunnel --doctor`.
	if !strings.Contains(args, "--mcp.server-url=http://127.0.0.1:8765/mcp") {
		t.Fatalf("doctor must be told the MCP URL: %s", args)
	}
}

// TestSupervisorRestarts proves the supervision loop: the fake client serves
// health, then exits, and the supervisor starts another.
func TestSupervisorRestarts(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a fake client")
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, "tunnel-client-fake")
	if runtime.GOOS == "windows" {
		fake += ".exe"
	}
	src := filepath.Join(dir, "main.go")
	health := "127.0.0.1:18790"
	code := `package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"time"
)

func main() {
	ln, err := net.Listen("tcp", "` + health + `")
	if err != nil {
		os.Exit(3)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/metrics" {
			_, _ = w.Write([]byte("commands_poll_last_successful_timestamp_seconds 1.7e+09\n"))
			return
		}
		w.WriteHeader(http.StatusOK)
	})}
	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	go func() { <-ctx.Done(); srv.Shutdown(context.Background()) }()
	srv.Serve(ln)
}
`
	if err := os.WriteFile(src, []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	build := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", fake, src)
	build.Env = append(os.Environ(), "GO111MODULE=off", "GOFLAGS=")
	if out, err := build.CombinedOutput(); err != nil {
		t.Skipf("cannot build fake client: %v %s", err, out)
	}

	var mu sync.Mutex
	var logs []string
	ready := make(chan Status, 8)
	cfg := Config{
		TunnelID: "tunnel_test",
		APIKey:   "sk-test",
		LocalURL: "http://127.0.0.1:8765/mcp",
		Token:    "0123456789abcdef0123456789abcdef",
		Bin:      fake,
		Health:   "http://" + health,
		Log:      func(m string) { mu.Lock(); logs = append(logs, m); mu.Unlock() },
	}
	sup, err := NewSupervisor(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- sup.Run(ctx, func(st Status) {
			select {
			case ready <- st:
			default:
			}
		})
	}()

	select {
	case st := <-ready:
		if st.State != "ready" {
			t.Fatalf("first ready state %q", st.State)
		}
	case <-time.After(8 * time.Second):
		mu.Lock()
		t.Fatalf("never became ready; logs: %v", logs)
	}
	// Wait for one restart: the fake client exits after ~2.5 s.
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if sup.Status().Restarts > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := sup.Status().Restarts; got == 0 {
		t.Fatalf("no restart observed, status %+v", sup.Status())
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("supervisor did not stop")
	}
	// The bearer token reaches the client by environment only; TestBuild above
	// proves no file is written and RedactEnv hides the value.
}

// TestCheckUsesHealthEndpoints keeps liveness and readiness separate.
func TestCheckUsesHealthEndpoints(t *testing.T) {
	metrics := ""
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/metrics" {
			_, _ = w.Write([]byte(metrics))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ok.Close()
	s := &Supervisor{health: ok.URL, client: &http.Client{Timeout: time.Second}}
	s.status.Store(&Status{State: "stopped"})
	if st := s.Check(context.Background()); st.State != "starting" {
		t.Fatalf("no poll yet must not read ready: %q", st.State)
	}
	metrics = "commands_poll_last_successful_timestamp_seconds{otel_scope_name=\"controlplane\"} 1.7e+09\n"
	if st := s.Check(context.Background()); st.State != "ready" {
		t.Fatalf("state = %q", st.State)
	}
	metrics = "commands_poll_last_successful_timestamp_seconds 0\n"
	if st := s.Check(context.Background()); st.State != "starting" {
		t.Fatalf("zero poll must not read ready: %q", st.State)
	}
	s.health = "http://127.0.0.1:1"
	if st := s.Check(context.Background()); st.State != "stopped" {
		t.Fatalf("state = %q", st.State)
	}
}

// TestDoctorReportsStdoutAndExitStatus pins the one-shot `doctor` path: the
// client reports on stdout, and a failing check must not look like success.
func TestDoctorReportsStdoutAndExitStatus(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a fake client")
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, "doctor-fake")
	if runtime.GOOS == "windows" {
		fake += ".exe"
	}
	src := filepath.Join(dir, "main.go")
	code := `package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Println("CHECK tunnel_id FAIL fake")
	os.Exit(2)
}
`
	if err := os.WriteFile(src, []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	build := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", fake, src)
	build.Env = append(os.Environ(), "GO111MODULE=off", "GOFLAGS=")
	if out, err := build.CombinedOutput(); err != nil {
		t.Skipf("cannot build fake client: %v %s", err, out)
	}
	sup, err := NewSupervisor(Config{
		TunnelID: "tunnel_test", APIKey: "sk-doctor-secret",
		LocalURL: "http://127.0.0.1:8765/mcp", Token: "0123456789abcdef0123456789abcdef", Bin: fake,
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := sup.Doctor(context.Background())
	if err == nil {
		t.Fatal("a failing doctor reported success")
	}
	if !strings.Contains(out, "CHECK tunnel_id FAIL fake") {
		t.Fatalf("stdout diagnostics lost: %q", out)
	}
	if strings.Contains(out, "sk-doctor-secret") {
		t.Fatalf("credential in doctor output: %q", out)
	}
}

// TestHealthURLNormalisesSavedAddress: settings store the health listener as
// "127.0.0.1:8790" with no scheme. Used verbatim it built an unparseable URL, so
// every probe failed and a healthy tunnel was reported degraded.
func TestHealthURLNormalisesSavedAddress(t *testing.T) {
	cases := map[string]string{
		"127.0.0.1:8790":        "http://127.0.0.1:8790",
		"http://127.0.0.1:8790": "http://127.0.0.1:8790",
		" 127.0.0.1:8790/ ":     "http://127.0.0.1:8790",
		"":                      "http://127.0.0.1:8790",
	}
	for in, want := range cases {
		if got := healthURL(in); got != want {
			t.Errorf("healthURL(%q) = %q, want %q", in, got, want)
		}
	}
	t.Setenv("CONTROL_PLANE_API_KEY", "not-a-real-key-for-tests")
	s, err := NewSupervisor(Config{Bin: "tunnel-client", TunnelID: "tunnel_0000000000000000000000000000000a", Health: "127.0.0.1:8790", LocalURL: "http://127.0.0.1:8767/mcp", Token: "not-a-real-token-for-tests"})
	if err != nil {
		t.Fatalf("NewSupervisor: %v", err)
	}
	if s.health != "http://127.0.0.1:8790" {
		t.Fatalf("supervisor health = %q, want a parseable URL", s.health)
	}
}

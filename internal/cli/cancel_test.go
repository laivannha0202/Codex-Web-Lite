package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/config"
)

// buildCwl compiles the real binary once, outside any per-test temp dir.
func buildCwl(t *testing.T) string {
	t.Helper()
	if cwlBinary != "" {
		return cwlBinary
	}
	dir, err := os.MkdirTemp("", "cwl-bin-")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "cwl")
	if strings.HasSuffix(strings.ToLower(fakeServer), ".exe") {
		path += ".exe"
	}
	build := exec.Command("go", "build", "-o", path, "../../cmd/cwl")
	build.Env = os.Environ()
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build cwl: %v\n%s", err, out)
	}
	cwlBinary = path
	return path
}

// signedInHome writes a private state dir with one ChatGPT-plan account so the
// real binary can start a session without touching the operator's state.
func signedInHome(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	paths := config.Paths{
		Root:     root,
		Host:     filepath.Join(root, "host.json"),
		State:    filepath.Join(root, "state.json"),
		Profiles: filepath.Join(root, "profiles"),
		Lock:     filepath.Join(root, "state.lock"),
	}
	if err := os.MkdirAll(paths.Profiles, 0o700); err != nil {
		t.Fatal(err)
	}
	prof := config.Profile{
		ID:             "work",
		Email:          "person@example.com",
		Subject:        "sub-1",
		ClientID:       "oaiapp_client",
		AccessToken:    "access-token",
		AccountID:      "acct-1",
		PlanUsageGrant: "granted",
		Scopes:         []string{"chatgpt.tokens.use.direct"},
		AccessExpiry:   time.Now().Add(time.Hour).Unix(),
		SavedAt:        "2026-01-01T00:00:00Z",
	}
	if err := config.SaveProfile(paths, prof); err != nil {
		t.Fatal(err)
	}
	if err := config.SaveState(paths, config.State{ActiveProfile: "work", Mode: config.ModeChatGPTPlan}); err != nil {
		t.Fatal(err)
	}
	return root
}

// safeBuf is a buffer that the child's output goroutine fills while the test
// reads it, so neither side races the other.
type safeBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// startRun launches a real cwl process against the fake app-server.
func startRun(t *testing.T, mode string) (*exec.Cmd, *safeBuf, *safeBuf) {
	t.Helper()
	cmd := exec.Command(buildCwl(t), "run", "--cwd", t.TempDir(), "--", "clean the build dir")
	cmd.Env = append(childEnv(mode), "CWL_HOME="+signedInHome(t), "CWL_CODEX="+fakeServer)
	stdout, stderr := &safeBuf{}, &safeBuf{}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	newProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	return cmd, stdout, stderr
}

// waitForOutput polls captured output until the child is deep enough into a turn
// that a signal exercises the interrupt path.
func waitForOutput(buf *safeBuf, want string, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if strings.Contains(buf.String(), want) {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

// waitExit waits for the child, killing it if it overstays, and returns its code.
func waitExit(t *testing.T, cmd *exec.Cmd, limit time.Duration) int {
	t.Helper()
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(limit):
		_ = cmd.Process.Kill()
		<-done
		t.Fatalf("process did not exit within %s (no bounded shutdown)", limit)
	}
	return cmd.ProcessState.ExitCode()
}

// TestSignalInterruptsTurnAndExits130 is the regression for Ctrl+C being ignored:
// the process must send turn/interrupt, wait for the authoritative status, and
// exit 130.
func TestSignalInterruptsTurnAndExits130(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the real binary")
	}
	cmd, stdout, stderr := startRun(t, "slow")
	if !waitForOutput(stdout, "cwl ", 30*time.Second) {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("binary never started a session; stderr=%q", stderr.String())
	}
	time.Sleep(700 * time.Millisecond) // let turn/start complete
	if err := signalInterrupt(cmd.Process); err != nil {
		t.Fatalf("signal: %v", err)
	}
	if code := waitExit(t, cmd, 30*time.Second); code != 130 {
		t.Fatalf("exit code = %d, want 130; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

// TestSigtermInterruptsTurn covers SIGTERM taking the same native interrupt path
// as Ctrl+C. Cancellation while an approval prompt is pending is covered at the
// session layer (TestApprovalCtxCancelUnblocksPrompt), because a non-console
// child fails approvals closed instead of prompting.
func TestSigtermInterruptsTurn(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the real binary")
	}
	if !supportsSigterm {
		t.Skip("no deliverable SIGTERM on this platform; see docs/SECURITY.md")
	}
	cmd, stdout, stderr := startRun(t, "slow")
	if !waitForOutput(stdout, "cwl ", 30*time.Second) {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("binary never started a session; stderr=%q", stderr.String())
	}
	time.Sleep(700 * time.Millisecond)
	if err := signalTerm(cmd.Process); err != nil {
		t.Fatalf("signal: %v", err)
	}
	if code := waitExit(t, cmd, 30*time.Second); code != 130 {
		t.Fatalf("exit code = %d, want 130; stdout=%q", code, stdout.String())
	}
}

// TestSecondSignalExitsImmediately covers the escape hatch for a wedged server.
func TestSecondSignalExitsImmediately(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the real binary")
	}
	cmd, stdout, stderr := startRun(t, "interrupt-ignored")
	if !waitForOutput(stdout, "cwl ", 30*time.Second) {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("binary never started; stderr=%q", stderr.String())
	}
	time.Sleep(700 * time.Millisecond)
	_ = signalInterrupt(cmd.Process)
	_ = signalInterrupt(cmd.Process)
	if code := waitExit(t, cmd, 5*time.Second); code != 130 {
		t.Fatalf("exit code = %d, want 130", code)
	}
}

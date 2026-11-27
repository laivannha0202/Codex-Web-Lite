package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/codex"
	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/session"
)

// fakeServer is the deterministic stand-in app-server, built once per test run.
// cwlBinary is the real CLI built by the cancellation tests.
var (
	fakeServer string
	cwlBinary  string
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "cwl-cli-fake-")
	if err != nil {
		panic(err)
	}
	fakeServer = filepath.Join(dir, "fake-app-server")
	if runtime.GOOS == "windows" {
		fakeServer += ".exe"
	}
	// No test in this binary may reach the real system browser, whatever a
	// future command does: the default launcher refuses and says why.
	openInBrowser = func(string) error { return errors.New("test binary: real browser launch refused") }
	build := exec.Command("go", "build", "-o", fakeServer, "../testdata/fakeapp")
	build.Env = os.Environ()
	if out, err := build.CombinedOutput(); err != nil {
		panic("build fake app-server: " + err.Error() + "\n" + string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// childEnv is the stand-in server's environment: a scrubbed parent env plus the
// mode selector and one credential variable.
func childEnv(mode string) []string {
	env := []string{"FAKE_MODE=" + mode, codex.EnvAccessToken + "=test-token"}
	for _, k := range []string{"PATH", "SYSTEMROOT", "TEMP", "TMP", "HOME", "USERPROFILE"} {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// fakeEnv prepares a private state dir with one saved ChatGPT-plan account and
// routes the engine factory at the stand-in app-server.
type fakeEnv struct {
	dir string
	eng *session.Client
	// opened records every browser launch the CLI attempted, so a test can
	// prove a command has no OS side effect.
	opened []string
	env    Env
	out    *bytes.Buffer
	err    *bytes.Buffer
}

func newFakeEnv(t *testing.T, mode string) *fakeEnv {
	t.Helper()
	root := t.TempDir()
	t.Setenv(config.EnvDir, root)
	cwd := t.TempDir()
	// The stub lives outside the private state dir so `uninstall` can remove the
	// whole tree without touching a running binary.
	exe := filepath.Join(t.TempDir(), "codex.exe")
	if err := os.WriteFile(exe, []byte("stub"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CWL_CODEX", exe)

	paths, err := config.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	prof := config.Profile{
		ID:             "work",
		Email:          "person@example.com",
		Subject:        "sub-1",
		ClientID:       "oaiapp_client",
		AccessToken:    "access-token",
		RefreshToken:   "refresh-token",
		AccountID:      "acct-1",
		PlanType:       "plus",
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

	f := &fakeEnv{
		dir: cwd,
		env: Env{Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}, NonInteractive: true},
	}
	f.out = f.env.Stdout.(*bytes.Buffer)
	f.err = f.env.Stderr.(*bytes.Buffer)

	prev := engineFactory
	engineFactory = func(ctx context.Context, _ string, _ codex.Config, engCwd string, ap session.Approver, tr session.TokenRefresher) (sessionEngine, error) {
		c, err := session.OpenWith(ctx, fakeServer, []string{"app-server"}, childEnv(mode), engCwd, ap, tr)
		if err != nil {
			return nil, err
		}
		f.eng = c
		return c, nil
	}
	prevBrowser := openInBrowser
	openInBrowser = func(u string) error { f.opened = append(f.opened, u); return nil }
	t.Cleanup(func() {
		engineFactory = prev
		openInBrowser = prevBrowser
	})
	return f
}

func (f *fakeEnv) run(t *testing.T, args ...string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	return Run(ctx, f.env, args)
}

func TestHelpAndUnknownCommandExitCodes(t *testing.T) {
	f := newFakeEnv(t, "")
	if code := f.run(t, "help"); code != 0 {
		t.Fatalf("help exit = %d", code)
	}
	if !strings.Contains(f.out.String(), "cwl <command>") {
		t.Fatalf("help text = %q", f.out.String())
	}
	f.out.Reset()
	if code := f.run(t); code != 2 {
		t.Fatalf("bare exit = %d", code)
	}
	if code := f.run(t, "nonsense"); code != 2 {
		t.Fatalf("unknown command exit = %d", code)
	}
	if !strings.Contains(f.err.String(), "unknown command") {
		t.Fatalf("stderr = %q", f.err.String())
	}
}

func TestRunRequiresPrompt(t *testing.T) {
	f := newFakeEnv(t, "")
	if code := f.run(t, "run", "--cwd", f.dir); code != 1 {
		t.Fatalf("exit = %d", code)
	}
	if !strings.Contains(f.err.String(), "missing prompt") {
		t.Fatalf("stderr = %q", f.err.String())
	}
	if f.eng != nil {
		t.Fatal("engine started without a prompt")
	}
}

func TestRunExitCodesFollowTurnStatus(t *testing.T) {
	cases := map[string]int{"": 0, "fail": 1}
	for mode, want := range cases {
		t.Run("mode="+mode, func(t *testing.T) {
			f := newFakeEnv(t, mode)
			code := f.run(t, "run", "--cwd", f.dir, "--", "summarize the repo")
			if code != want {
				t.Fatalf("exit = %d, want %d (stderr %s)", code, want, f.err.String())
			}
			if mode == "" {
				out := f.out.String()
				if !strings.Contains(out, "Hello ") || !strings.Contains(out, "world") {
					t.Fatalf("stdout = %q", out)
				}
			}
			if mode == "fail" && !strings.Contains(f.err.String(), "usage_limit") {
				t.Fatalf("failure not reported: %q", f.err.String())
			}
			paths, err := config.Resolve()
			if err != nil {
				t.Fatal(err)
			}
			st, err := config.LoadState(paths)
			if err != nil {
				t.Fatal(err)
			}
			if len(st.Sessions) != 1 || st.Sessions[0].ThreadID != "thr_fake" {
				t.Fatalf("session index = %+v", st.Sessions)
			}
			if st.Sessions[0].Provider != config.ModeChatGPTPlan || st.Sessions[0].ProfileID != "work" {
				t.Fatalf("session binding = %+v", st.Sessions[0])
			}
		})
	}
}

func TestRunApprovalsFailClosedWhenNonInteractive(t *testing.T) {
	f := newFakeEnv(t, "approval")
	code := f.run(t, "run", "--cwd", f.dir, "--", "clean the build dir")
	if code != 0 {
		t.Fatalf("exit = %d (%s)", code, f.err.String())
	}
	combined := f.out.String() + f.err.String()
	if strings.Contains(combined, "y] accept") {
		t.Fatalf("interactive prompt shown in non-interactive run: %q", combined)
	}
	if !strings.Contains(combined, "declined") {
		t.Fatalf("approval was not declined: %q", combined)
	}
}

func TestRunRejectsUnknownFlags(t *testing.T) {
	f := newFakeEnv(t, "")
	for _, args := range [][]string{
		{"run", "--sandbox", "nope", "--", "x"},
		{"run", "--approval", "nope", "--", "x"},
		{"run", "--effort", "nope", "--", "x"},
	} {
		if code := f.run(t, args...); code == 0 {
			t.Fatalf("%v accepted", args)
		}
	}
}

func TestAccountStatusNeverPrintsTokens(t *testing.T) {
	f := newFakeEnv(t, "")
	if code := f.run(t, "account", "status"); code != 0 {
		t.Fatalf("exit = %d (%s)", code, f.err.String())
	}
	out := f.out.String()
	for _, secret := range []string{"access-token", "refresh-token"} {
		if strings.Contains(out, secret) {
			t.Fatalf("token leaked: %q", out)
		}
	}
	for _, want := range []string{"person@example.com", "chatgpt-plan", "plan usage granted"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
}

func TestAccountStatusWithoutLogin(t *testing.T) {
	t.Setenv(config.EnvDir, t.TempDir())
	out := &bytes.Buffer{}
	f := &fakeEnv{env: Env{Stdout: out, Stderr: &bytes.Buffer{}, NonInteractive: true}, out: out}
	f.err = f.env.Stderr.(*bytes.Buffer)
	if code := f.run(t, "account", "status"); code != 0 {
		t.Fatalf("exit = %d", code)
	}
	if !strings.Contains(out.String(), "account: none") {
		t.Fatalf("stdout = %q", out.String())
	}
}

func TestSessionsIndexAfterRun(t *testing.T) {
	f := newFakeEnv(t, "")
	if code := f.run(t, "sessions"); code != 0 {
		t.Fatalf("exit = %d", code)
	}
	if !strings.Contains(f.out.String(), "no sessions yet") {
		t.Fatalf("stdout = %q", f.out.String())
	}
	f.out.Reset()
	if code := f.run(t, "run", "--cwd", f.dir, "--", "first task"); code != 0 {
		t.Fatalf("run exit = %d (%s)", code, f.err.String())
	}
	f.out.Reset()
	if code := f.run(t, "sessions"); code != 0 {
		t.Fatalf("exit = %d", code)
	}
	if !strings.Contains(f.out.String(), "completed") {
		t.Fatalf("sessions output = %q", f.out.String())
	}
}

func TestResumeRefusesUnknownSession(t *testing.T) {
	f := newFakeEnv(t, "")
	if code := f.run(t, "resume", "nope"); code != 1 {
		t.Fatalf("exit = %d", code)
	}
	if !strings.Contains(f.err.String(), "unknown local session") {
		t.Fatalf("stderr = %q", f.err.String())
	}
}

func TestResumeRefusesProviderCrossing(t *testing.T) {
	f := newFakeEnv(t, "")
	paths, err := config.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	st, err := config.LoadState(paths)
	if err != nil {
		t.Fatal(err)
	}
	st.Sessions = append(st.Sessions, config.Session{
		LocalID: "s1", ThreadID: "thr_old", ProfileID: "work", Provider: "openai-api", Cwd: f.dir,
	})
	if err := config.SaveState(paths, st); err != nil {
		t.Fatal(err)
	}
	if code := f.run(t, "resume", "s1"); code != 1 {
		t.Fatalf("exit = %d", code)
	}
	if !strings.Contains(f.err.String(), "cross providers") {
		t.Fatalf("stderr = %q", f.err.String())
	}
}

func TestResumeRefusesForeignAccount(t *testing.T) {
	f := newFakeEnv(t, "")
	paths, err := config.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	st, err := config.LoadState(paths)
	if err != nil {
		t.Fatal(err)
	}
	st.Sessions = append(st.Sessions, config.Session{
		LocalID: "s2", ThreadID: "thr_other", ProfileID: "other-account", Provider: config.ModeChatGPTPlan, Cwd: f.dir,
	})
	if err := config.SaveState(paths, st); err != nil {
		t.Fatal(err)
	}
	if code := f.run(t, "resume", "s2"); code != 1 {
		t.Fatalf("exit = %d", code)
	}
	if !strings.Contains(f.err.String(), "belongs to account") {
		t.Fatalf("stderr = %q", f.err.String())
	}
}

// TestUsagePointsAtChatGPTSettings is the regression for `cwl usage` launching
// the real system browser: the URL is printed and nothing is opened.
func TestUsagePointsAtChatGPTSettings(t *testing.T) {
	f := newFakeEnv(t, "")
	for i := 0; i < 2; i++ {
		if code := f.run(t, "usage"); code != 0 {
			t.Fatalf("exit = %d (%s)", code, f.err.String())
		}
	}
	if !strings.Contains(f.out.String(), planUsageURL) {
		t.Fatalf("stdout = %q", f.out.String())
	}
	if len(f.opened) != 0 {
		t.Fatalf("usage launched a browser without --open: %v", f.opened)
	}
}

func TestUsageOpenUsesLauncher(t *testing.T) {
	f := newFakeEnv(t, "")
	if code := f.run(t, "usage", "--open"); code != 0 {
		t.Fatalf("exit = %d (%s)", code, f.err.String())
	}
	if len(f.opened) != 1 || f.opened[0] != planUsageURL {
		t.Fatalf("opened = %v, want [%s]", f.opened, planUsageURL)
	}
}

// TestUsageOpenReportsLauncherFailure: an explicitly requested launch that
// fails is an error, not a note with exit 0.
func TestUsageOpenReportsLauncherFailure(t *testing.T) {
	f := newFakeEnv(t, "")
	openInBrowser = func(string) error { return errors.New("no handler for https") }
	if code := f.run(t, "usage", "--open"); code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if !strings.Contains(f.err.String(), "no handler for https") {
		t.Fatalf("stderr = %q", f.err.String())
	}
}

func TestUsageRejectsUnexpectedArguments(t *testing.T) {
	f := newFakeEnv(t, "")
	if code := f.run(t, "usage", "now"); code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if len(f.opened) != 0 {
		t.Fatalf("rejected arguments still launched: %v", f.opened)
	}
}

func TestUninstallRequiresConfirmation(t *testing.T) {
	f := newFakeEnv(t, "")
	if code := f.run(t, "uninstall"); code == 0 {
		t.Fatalf("uninstall without --yes exit = %d", code)
	}
	paths, err := config.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(paths.State); err != nil {
		t.Fatal("state removed without confirmation")
	}
	if code := f.run(t, "uninstall", "--yes"); code != 0 {
		t.Fatalf("uninstall exit = %d (%s)", code, f.err.String())
	}
	if _, err := os.Stat(paths.State); !os.IsNotExist(err) {
		t.Fatalf("state still present: %v", err)
	}
}

// TestDoctorReportsCodexAndState pins the exit-code contract: a required check
// is FAIL (the stub "codex" is a text file, so the version probe fails), so
// doctor must exit 1 rather than reporting FAIL and returning success.
func TestDoctorReportsCodexAndState(t *testing.T) {
	f := newFakeEnv(t, "")
	if code := f.run(t, "doctor"); code != 1 {
		t.Fatalf("doctor exit = %d, want 1 for a FAIL check (%s)", code, f.err.String())
	}
	out := f.out.String()
	if !strings.Contains(out, "codex") || !strings.Contains(out, "state") {
		t.Fatalf("doctor output = %q", out)
	}
	if !strings.Contains(out, "FAIL") {
		t.Fatalf("doctor reported no FAIL line: %q", out)
	}
	if strings.Contains(out, "access-token=") || strings.Contains(out, "refresh-token=") {
		t.Fatalf("token leaked in doctor output: %q", out)
	}
}

func TestModelsShowsCatalogFromAppServer(t *testing.T) {
	f := newFakeEnv(t, "")
	code := f.run(t, "models")
	if code != 0 && code != 1 {
		t.Fatalf("exit = %d", code)
	}
	if f.out.Len() == 0 {
		t.Fatalf("no catalog output; stderr = %q", f.err.String())
	}
}

// TestAPIKeyModeNeedsNoChatGPTProfile is the regression for API-key mode being
// blocked by a missing ChatGPT profile.
func TestAPIKeyModeNeedsNoChatGPTProfile(t *testing.T) {
	t.Setenv(config.EnvDir, t.TempDir())
	t.Setenv(codex.EnvAPIKey, "sk-test-key")
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
	prev := modelCatalog
	t.Cleanup(func() { modelCatalog = prev })
	sawToken := ""
	modelCatalog = func(_ context.Context, _, token string) ([]session.CatalogModel, error) {
		sawToken = token
		return []session.CatalogModel{{Slug: "gpt-api", DisplayName: "GPT API", Visibility: "list"}}, nil
	}
	paths, err := config.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if err := config.SaveState(paths, config.State{Mode: config.ModeOpenAIAPI}); err != nil {
		t.Fatal(err)
	}
	env := Env{Stdin: strings.NewReader(""), Stdout: out, Stderr: errOut, NonInteractive: true}
	if code := Run(context.Background(), env, []string{"models"}); code != 0 {
		t.Fatalf("models exit = %d (%s)", code, errOut.String())
	}
	if !strings.Contains(out.String(), "OpenAI API key") {
		t.Fatalf("stdout = %q (API-key mode must not claim a ChatGPT profile)", out.String())
	}
	if sawToken != "sk-test-key" || !strings.Contains(out.String(), "gpt-api") {
		t.Fatalf("catalog not reached with the API key; token=%q", sawToken)
	}
}

// TestUnknownProviderModeFailsClosed covers a corrupted or hand-edited mode.
func TestUnknownProviderModeFailsClosed(t *testing.T) {
	t.Setenv(config.EnvDir, t.TempDir())
	paths, err := config.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if err := config.SaveState(paths, config.State{Mode: "gpt-free-tier"}); err != nil {
		t.Fatal(err)
	}
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
	env := Env{Stdin: strings.NewReader(""), Stdout: out, Stderr: errOut, NonInteractive: true}
	if code := Run(context.Background(), env, []string{"models"}); code == 0 {
		t.Fatalf("unknown mode was accepted; stdout=%q", out.String())
	}
	if !strings.Contains(errOut.String(), "unknown provider mode") {
		t.Fatalf("stderr = %q", errOut.String())
	}
}

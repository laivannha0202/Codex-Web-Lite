package diagnostics_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/diagnostics"
)

func paths(t *testing.T) config.Paths {
	t.Helper()
	t.Setenv(config.EnvDir, t.TempDir())
	p, err := config.Resolve()
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	return p
}

func TestDoctorReportsWithoutSecrets(t *testing.T) {
	const secret = "sk-live-0123456789abcdefghijklmn"
	p := paths(t)
	if err := config.SaveProfile(p, config.Profile{
		ID: "work", ClientID: "oaiapp_abcdef123456", AccessToken: secret,
		RefreshToken: "refresh-" + secret, AccountID: "acct-1",
		Email: "person@example.com", PlanType: "plus", PlanUsageGrant: "granted",
		Scopes: []string{"chatgpt.tokens.use.direct"},
	}); err != nil {
		t.Fatalf("save profile: %v", err)
	}
	if err := config.SaveState(p, config.State{ActiveProfile: "work", Mode: config.ModeChatGPTPlan}); err != nil {
		t.Fatalf("save state: %v", err)
	}
	t.Setenv("CWL_CODEX", filepath.Join(t.TempDir(), "absent-codex.exe"))

	r := diagnostics.Doctor(context.Background(), p, false)
	if len(r.Checks) == 0 {
		t.Fatal("no checks reported")
	}
	seen := map[string]bool{}
	for _, c := range r.Checks {
		seen[c.Name] = true
		if c.Status == "" {
			t.Fatalf("check %q has no status", c.Name)
		}
		if strings.Contains(c.Detail, secret) || strings.Contains(c.Detail, "refresh-") {
			t.Fatalf("secret leaked in %q: %q", c.Name, c.Detail)
		}
	}
	for _, want := range []string{"go", "codex", "state", "host", "profile", "plan-scope"} {
		if !seen[want] {
			t.Fatalf("missing check %q in %+v", want, r.Checks)
		}
	}
	// An absent explicit CWL_CODEX is a real failure, not a silent pass.
	if !r.Failed() {
		t.Fatalf("missing codex reported as healthy: %+v", r.Checks)
	}
}

func TestDoctorWithoutProfile(t *testing.T) {
	p := paths(t)
	r := diagnostics.Doctor(context.Background(), p, false)
	for _, c := range r.Checks {
		if c.Name == "profile" && c.Status == "FAIL" {
			t.Fatalf("no profile should be a warning, not a failure: %+v", c)
		}
	}
}

func TestHostIDIsStable(t *testing.T) {
	p := paths(t)
	first := diagnostics.Doctor(context.Background(), p, false)
	second := diagnostics.Doctor(context.Background(), p, false)
	hostOf := func(r diagnostics.Report) string {
		for _, c := range r.Checks {
			if c.Name == "host" {
				return c.Detail
			}
		}
		return ""
	}
	if a, b := hostOf(first), hostOf(second); a == "" || a != b {
		t.Fatalf("host id unstable: %q vs %q", a, b)
	}
	if _, err := os.Stat(p.Host); err != nil {
		t.Fatalf("host file missing: %v", err)
	}
}

func TestCategorize(t *testing.T) {
	cases := map[string]string{
		"auth: grant is missing chatgpt.tokens.use.direct":       diagnostics.CategoryAuth,
		"turn failed: subscription_sharing_usage_limit_exceeded": diagnostics.CategoryAuth,
		"http 429 too many requests":                             diagnostics.CategoryLimit,
		"rpc: connection closed":                                 diagnostics.CategoryTransport,
		"approval declined by policy":                            diagnostics.CategoryApproval,
		"config: read profile work":                              diagnostics.CategoryConfig,
		"something odd":                                          diagnostics.CategoryProtocol,
	}
	for msg, want := range cases {
		if got := diagnostics.Categorize(errString(msg)); got != want {
			t.Fatalf("%q -> %q, want %q", msg, got, want)
		}
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func TestCategorizeRedactsBeforeMatching(t *testing.T) {
	got := diagnostics.Categorize(errString("401 unauthorized with sk-abcdefghijklmnopqrstuvwxyz"))
	if got != diagnostics.CategoryAuth {
		t.Fatalf("category = %q", got)
	}
}

func TestRuntimeLine(t *testing.T) {
	r := diagnostics.Doctor(context.Background(), paths(t), false)
	for _, c := range r.Checks {
		if c.Name == "go" && !strings.Contains(c.Detail, runtime.GOOS) {
			t.Fatalf("go check = %q", c.Detail)
		}
	}
}

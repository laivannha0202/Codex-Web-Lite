package codex_test

import (
	"os"
	"strings"
	"testing"

	"github.com/laivannha0202/codex-web-lite/internal/codex"
)

func TestArgsChatGPTPlan(t *testing.T) {
	args := codex.Args(codex.Config{Mode: "chatgpt-plan", AccessToken: "tok"})
	if args[0] != "app-server" || args[1] != "--listen" || args[2] != "stdio://" {
		t.Fatalf("prefix = %v", args[:3])
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{
		`model_provider="openai_chatgpt_plan"`,
		`model_providers.openai_chatgpt_plan.base_url="https://api.openai.com/v1"`,
		`model_providers.openai_chatgpt_plan.env_key="ACCESS_TOKEN"`,
		`model_providers.openai_chatgpt_plan.wire_api="responses"`,
		`model_providers.openai_chatgpt_plan.supports_websockets=false`,
		`model_providers.openai_chatgpt_plan.requires_openai_auth=false`,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %s in %v", want, args)
		}
	}
	if strings.Contains(joined, "tok") {
		t.Fatal("token must never appear on the command line")
	}
}

func TestArgsOpenAIAPIIsSeparateProvider(t *testing.T) {
	joined := strings.Join(codex.Args(codex.Config{Mode: "openai-api"}), " ")
	if !strings.Contains(joined, `model_provider="cwl_openai_api"`) {
		t.Fatalf("api mode args = %s", joined)
	}
	if !strings.Contains(joined, `env_key="CWL_OPENAI_API_KEY"`) {
		t.Fatalf("api mode env key = %s", joined)
	}
	if strings.Contains(joined, "requires_openai_auth") {
		t.Fatal("API-key mode must not claim ChatGPT auth")
	}
}

func TestEnvCarriesExactlyOneCredential(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "foreign-key")
	t.Setenv("ACCESS_TOKEN", "stale-token")

	plan := codex.Env(codex.Config{Mode: "chatgpt-plan", AccessToken: "plan-token", APIKey: "api-key"})
	if count(plan, "ACCESS_TOKEN=") != 1 || last(plan, "ACCESS_TOKEN=") != "ACCESS_TOKEN=plan-token" {
		t.Fatalf("plan env = %v", plan)
	}
	for _, e := range plan {
		if strings.HasPrefix(e, "CWL_OPENAI_API_KEY=") || strings.HasPrefix(e, "OPENAI_API_KEY=") {
			t.Fatalf("foreign credential inherited: %q", e)
		}
	}

	api := codex.Env(codex.Config{Mode: "openai-api", AccessToken: "plan-token", APIKey: "api-key"})
	if last(api, "CWL_OPENAI_API_KEY=") != "CWL_OPENAI_API_KEY=api-key" {
		t.Fatalf("api env = %v", api)
	}
	for _, e := range api {
		if strings.HasPrefix(e, "ACCESS_TOKEN=") {
			t.Fatalf("plan token leaked into API mode: %q", e)
		}
	}
}

func TestDiscoverHonoursExplicitPath(t *testing.T) {
	dir := t.TempDir()
	path := dir + string(os.PathSeparator) + "codex.exe"
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CWL_CODEX", path)
	info, err := codex.Discover()
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if info.Path != path {
		t.Fatalf("path = %s", info.Path)
	}
}

func TestDiscoverMissingIsTyped(t *testing.T) {
	t.Setenv("CWL_CODEX", "")
	t.Setenv("PATH", "")
	_, err := codex.Discover()
	if err == nil {
		t.Skip("a codex binary is installed in a well-known location on this host")
	}
	if !strings.Contains(err.Error(), "CWL_CODEX") {
		t.Fatalf("unhelpful error: %v", err)
	}
}

func count(env []string, prefix string) int {
	n := 0
	for _, e := range env {
		if strings.HasPrefix(e, prefix) {
			n++
		}
	}
	return n
}

func last(env []string, prefix string) string {
	out := ""
	for _, e := range env {
		if strings.HasPrefix(e, prefix) {
			out = e
		}
	}
	return out
}

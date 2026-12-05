package chatgptplan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProfileTOMLIsLoopbackAndSeparate(t *testing.T) {
	body := ProfileTOML("http://127.0.0.1:8767/v1", `C:\state\codex-catalog.json`, "model-a")
	for _, want := range []string{
		`model_provider = "cwl-plan"`,
		`base_url = "http://127.0.0.1:8767/v1"`,
		`env_key = "CWL_PLAN_LOCAL_TOKEN"`,
		`wire_api = "responses"`,
		`requires_openai_auth = false`,
		`max_concurrent_threads_per_session = 3`,
		`model = "model-a"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("profile missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "danger-full-access") || strings.Contains(body, "api.openai.com") || strings.Contains(body, "ACCESS_TOKEN") {
		t.Fatalf("profile weakens or leaks the route:\n%s", body)
	}
}

func TestCatalogJSONUsesAccountRows(t *testing.T) {
	b, err := CatalogJSON("Codex harness", []Model{{Slug: "model-a", DisplayName: "A"}, {Slug: "model-b"}})
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`"slug": "model-a"`, `"slug": "model-b"`, `"display_name": "A"`, "Codex harness", `"visibility": "list"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("catalog missing %q:\n%s", want, s)
		}
	}
	if _, err := CatalogJSON("x", nil); err == nil {
		t.Fatal("empty catalog accepted")
	}
}

func TestCatalogMergesBundledCapabilities(t *testing.T) {
	bundled := map[string]map[string]any{
		"model-a": {
			"multi_agent_version": "v2",
			"tool_mode":           "code_mode_only",
			"use_responses_lite":  true,
			"model_messages":      map[string]any{"instructions_template": "native prompt"},
		},
	}
	b, err := CatalogJSONWith("", bundled, []Model{{Slug: "model-a"}, {Slug: "unknown"}})
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{
		`"multi_agent_version": "v2"`,
		`"tool_mode": "code_mode_only"`,
		`"use_responses_lite": true`,
		"native prompt",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("merged catalog missing %q:\n%s", want, s)
		}
	}
	if strings.Count(s, `"multi_agent_version": "v2"`) != 1 || strings.Contains(s, `"default_reasoning_level"`) ||
		strings.Contains(s, `"context_window"`) || strings.Contains(s, `"apply_patch_tool_type"`) {
		t.Fatalf("catalog added unverified capabilities:\n%s", s)
	}
	if !strings.Contains(s, "These instructions come from Codex Web") {
		t.Fatalf("unknown model did not get a fallback prompt:\n%s", s)
	}
}

func TestCodexEnvCarriesOnlyLoopbackToken(t *testing.T) {
	env := CodexEnv([]string{"PATH=/bin", "OPENAI_API_KEY=secret", "ACCESS_TOKEN=oauth", "CWL_HOME=state", "HOME=/home/x"}, "loopback")
	joined := strings.Join(env, "\n")
	if strings.Contains(joined, "oauth") || strings.Contains(joined, "OPENAI_API_KEY") || !strings.Contains(joined, "CWL_PLAN_LOCAL_TOKEN=loopback") {
		t.Fatalf("unsafe child env: %v", env)
	}
	if !strings.Contains(joined, "HOME=/home/x") {
		t.Fatal("runtime environment dropped")
	}
}

func TestProfileAndAgentsRespectForeignFiles(t *testing.T) {
	home := t.TempDir()
	foreign := ProfilePath(home)
	if err := os.WriteFile(foreign, []byte("model = \"mine\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteProfile(home, "Written by cwl\n"); err == nil {
		t.Fatal("foreign profile overwritten")
	}
	if err := os.Remove(foreign); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteProfile(home, ProfileTOML("http://127.0.0.1:8767/v1", "catalog.json", "model-a")); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteProfile(home, ProfileTOML("http://127.0.0.1:8767/v1", "catalog.json", "model-a")); err != nil {
		t.Fatalf("own profile not replaceable: %v", err)
	}
	if err := InstallAgents(home); err != nil {
		t.Fatal(err)
	}
	for name := range AgentFiles() {
		p := filepath.Join(AgentDir(home), name)
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("agent %s not written: %v", name, err)
		}
	}
	foreignAgent := filepath.Join(AgentDir(home), "cwl-architect.toml")
	if err := os.WriteFile(foreignAgent, []byte("name = \"mine\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := InstallAgents(home); err == nil {
		t.Fatal("foreign agent file overwritten")
	}
	if err := RemoveProfile(home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ProfilePath(home)); !os.IsNotExist(err) {
		t.Fatal("profile survived removal")
	}
	if _, err := os.Stat(foreignAgent); err != nil {
		t.Fatal("foreign agent file was removed")
	}
}

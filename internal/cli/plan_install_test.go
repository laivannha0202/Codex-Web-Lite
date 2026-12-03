package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/laivannha0202/codex-web-lite/internal/chatgptplan"
	"github.com/laivannha0202/codex-web-lite/internal/integration"
)

// TestPlanInstallWritesProfileCatalogAndAgents covers the offline half of
// `cwl plan install`: the separate profile, the account catalog and the three
// standalone agent files, then their removal.
func TestPlanInstallWritesProfileCatalogAndAgents(t *testing.T) {
	isolate(t)
	st, err := chatgptplan.OpenStore()
	if err != nil {
		t.Fatal(err)
	}
	models := []chatgptplan.Model{
		{Slug: "model-a", DisplayName: "Model A", Visibility: "list"},
		{Slug: "model-b", DisplayName: "Model B", Visibility: "list"},
	}
	a := chatgptplan.Account{Label: "plan-test", DefaultModel: "model-b"}
	slug, err := writePlanProfile(context.Background(), st, a, "", "127.0.0.1:8767", true, models)
	if err != nil {
		t.Fatal(err)
	}
	if slug != "model-b" {
		t.Fatalf("profile model = %q, want model-b", slug)
	}

	home := integration.Home()
	profile, err := os.ReadFile(chatgptplan.ProfilePath(home))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`model_provider = "cwl-plan"`, `model = "model-b"`, "codex-catalog.json", `base_url = "http://127.0.0.1:8767/v1"`, "[agents]"} {
		if !strings.Contains(string(profile), want) {
			t.Errorf("profile missing %q:\n%s", want, profile)
		}
	}
	catalog := filepath.Join(st.Dir(), "codex-catalog.json")
	body, err := os.ReadFile(catalog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"slug": "model-a"`) || !strings.Contains(string(body), `"slug": "model-b"`) {
		t.Fatalf("catalog does not list both account models:\n%s", body)
	}
	for name := range chatgptplan.AgentFiles() {
		if _, err := os.Stat(filepath.Join(chatgptplan.AgentDir(home), name)); err != nil {
			t.Errorf("agent %s: %v", name, err)
		}
	}

	var out, errb bytes.Buffer
	code := Run(context.Background(), Env{Stdout: &out, Stderr: &errb}, []string{"plan", "uninstall"})
	if code != 0 {
		t.Fatalf("uninstall exit %d: %s", code, errb.String())
	}
	for _, p := range []string{chatgptplan.ProfilePath(home), catalog} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s still exists after uninstall: %v", p, err)
		}
	}
	for name := range chatgptplan.AgentFiles() {
		if _, err := os.Stat(filepath.Join(chatgptplan.AgentDir(home), name)); !os.IsNotExist(err) {
			t.Errorf("agent %s still exists after uninstall: %v", name, err)
		}
	}
}

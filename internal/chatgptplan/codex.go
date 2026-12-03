package chatgptplan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ProfileName is the Codex profile this package writes for the plan route. It
// is separate from the cwl handoff profile and never edits config.toml.
const ProfileName = "cwl-plan"

// LocalTokenEnv is the environment variable Codex reads for the loopback
// provider. The ChatGPT plan access token never reaches Codex or its tools.
const LocalTokenEnv = "CWL_PLAN_LOCAL_TOKEN"

// ProfilePath is <CODEX_HOME>/cwl-plan.config.toml.
func ProfilePath(home string) string { return filepath.Join(home, ProfileName+".config.toml") }

// AgentDir is where the plan profile's custom agents are written.
func AgentDir(home string) string { return filepath.Join(home, "agents") }

// AppServerArgs configures the officially documented OAuth plan provider for a
// native Codex app-server process. Native sandbox and approval policy are not
// weakened, and shell tools never inherit the access token.
func AppServerArgs() []string {
	return []string{"app-server", "--listen", "stdio://",
		"-c", `model_provider="openai_chatgpt_plan"`,
		"-c", `model_providers.openai_chatgpt_plan.name="ChatGPT plan"`,
		"-c", `model_providers.openai_chatgpt_plan.base_url="https://api.openai.com/v1"`,
		"-c", `model_providers.openai_chatgpt_plan.env_key="ACCESS_TOKEN"`,
		"-c", `model_providers.openai_chatgpt_plan.wire_api="responses"`,
		"-c", `model_providers.openai_chatgpt_plan.requires_openai_auth=false`,
		"-c", `model_providers.openai_chatgpt_plan.supports_websockets=false`,
		"-c", `shell_environment_policy.ignore_default_excludes=false`,
		"-c", `shell_environment_policy.exclude=["ACCESS_TOKEN","*REFRESH*","*ID_TOKEN*","*KEY*","*SECRET*","*TOKEN*"]`,
	}
}

// Command builds a stdio app-server child from an explicitly trusted native
// Codex executable. Supply a fresh protected grant; close and restart after a
// refresh, then thread/resume.
func Command(ctx context.Context, nativeBin string, g Grant) (*exec.Cmd, error) {
	if err := g.Check(); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(nativeBin) {
		return nil, errors.New("absolute path to trusted native Codex executable required")
	}
	st, err := os.Stat(nativeBin)
	if err != nil || !st.Mode().IsRegular() {
		return nil, errors.New("native Codex executable not found")
	}
	cmd := exec.CommandContext(ctx, nativeBin, AppServerArgs()...)
	cmd.Env = childEnv(os.Environ(), g.AccessToken)
	return cmd, nil
}

func filterEnv(env []string) []string {
	// Keep only core runtime variables; never pass the parent OAuth refresh
	// token, other API keys, or cwl control credentials into the child.
	allowed := map[string]bool{
		"PATH": true, "HOME": true, "USER": true, "LOGNAME": true, "USERNAME": true,
		"USERPROFILE": true, "SYSTEMROOT": true, "WINDIR": true, "COMSPEC": true,
		"PATHEXT": true, "TEMP": true, "TMP": true, "TMPDIR": true, "APPDATA": true,
		"LOCALAPPDATA": true, "HOMEDRIVE": true, "HOMEPATH": true, "LANG": true,
		"LC_ALL": true, "TERM": true, "CODEX_HOME": true, "XDG_CONFIG_HOME": true,
		"XDG_CACHE_HOME": true, "XDG_DATA_HOME": true,
	}
	var out []string
	for _, e := range env {
		k, _, ok := strings.Cut(e, "=")
		if ok && allowed[strings.ToUpper(k)] {
			out = append(out, e)
		}
	}
	return out
}

func childEnv(env []string, token string) []string {
	return append(filterEnv(env), "ACCESS_TOKEN="+token)
}

// CodexEnv builds the child environment for a plan launch: the normal runtime
// plus the loopback bearer under the profile's own variable, never the OAuth
// access token.
func CodexEnv(env []string, localToken string) []string {
	return append(filterEnv(env), LocalTokenEnv+"="+localToken)
}

// RunAppServer forwards the app-server JSON-RPC protocol over stdio. The
// calling UI must implement initialize/initialized, thread/start or resume,
// turn/start, events, approvals, cancellation and refresh. Raw stderr is
// discarded by this low-level helper.
func RunAppServer(ctx context.Context, nativeBin string, g Grant, in io.Reader, out io.Writer) error {
	cmd, err := Command(ctx, nativeBin, g)
	if err != nil {
		return err
	}
	cmd.Stdin = in
	cmd.Stdout = out
	cmd.Stderr = io.Discard
	return cmd.Run()
}

// ProfileTOML is the separate Codex profile for this machine's loopback plan
// provider. It does not edit config.toml, does not name an OpenAI API key, and
// keeps the native approval/sandbox model.
func ProfileTOML(baseURL, catalogPath, model string) string {
	return strings.Join([]string{
		`# Written by cwl (Codex Web Lite) for the ChatGPT plan provider.`,
		`# Remove with: cwl plan uninstall`,
		`model_provider = "cwl-plan"`,
		`model = ` + tomlString(model),
		`model_catalog_json = ` + tomlString(catalogPath),
		`approval_policy = "on-request"`,
		`sandbox_mode = "workspace-write"`,
		``,
		`# Codex reaches this loopback proxy, which checks the account catalog and`,
		`# refreshes the OAuth access token. The ChatGPT plan token never enters`,
		`# Codex, its shell tools or argv.`,
		``,
		`[model_providers.cwl-plan]`,
		`name = "ChatGPT plan (official OAuth)"`,
		`base_url = ` + tomlString(baseURL),
		`env_key = ` + tomlString(LocalTokenEnv),
		`env_key_instructions = "cwl sets this in the session it launches; the token is in the OS keystore"`,
		`wire_api = "responses"`,
		`requires_openai_auth = false`,
		`supports_websockets = false`,
		`request_max_retries = 0`,
		`stream_max_retries = 1`,
		``,
		`[agents]`,
		`enabled = true`,
		`max_concurrent_threads_per_session = 3`,
		``,
	}, "\n")
}

// CatalogJSON renders the account's real model rows into Codex's catalog
// format. template is Codex's own instructions template when it can be read;
// otherwise a short, truthful fallback is used.
func CatalogJSON(template string, models []Model) ([]byte, error) {
	return CatalogJSONWith(template, nil, models)
}

// CatalogJSONWith merges each account model with the matching row from Codex's
// own bundled catalog. The account endpoint only names models; the local Codex
// catalog is what says whether a model has the native multi-agent harness,
// which tool mode it uses and which reasoning levels it accepts. Copying those
// fields is what keeps subagents and the native harness enabled. A model that
// is not in the bundled catalog gets a conservative Codex-compatible row.
func CatalogJSONWith(template string, bundled map[string]map[string]any, models []Model) ([]byte, error) {
	if len(models) == 0 {
		return nil, errors.New("no model is listed for this account")
	}
	rows := make([]map[string]any, 0, len(models))
	for i, m := range models {
		row := map[string]any{}
		if b, ok := bundled[m.Slug]; ok {
			for k, v := range b {
				row[k] = v
			}
		}
		for k, v := range catalogDefaults(i) {
			if _, ok := row[k]; !ok {
				row[k] = v
			}
		}
		row["slug"] = m.Slug
		row["display_name"] = firstNonEmpty(m.DisplayName, m.Slug)
		row["visibility"] = "list"
		row["priority"] = i
		mm, _ := row["model_messages"].(map[string]any)
		if mm == nil {
			mm = map[string]any{}
		}
		if strings.TrimSpace(template) != "" {
			mm["instructions_template"] = template
		} else if _, ok := mm["instructions_template"]; !ok {
			mm["instructions_template"] = fallbackTemplate
		}
		row["model_messages"] = mm
		rows = append(rows, row)
	}
	return json.MarshalIndent(map[string]any{"models": rows}, "", "  ")
}

// catalogDefaults is the minimum a Codex catalog row needs. multi_agent_version
// is included because without it Codex never exposes spawn_agent, even when the
// account model supports the native harness.
func catalogDefaults(priority int) map[string]any {
	return map[string]any{
		"description":                       "Model listed for this ChatGPT plan account",
		"default_reasoning_level":           "medium",
		"supported_reasoning_levels":        effortLevels(),
		"shell_type":                        "unified_exec",
		"supported_in_api":                  true,
		"priority":                          priority,
		"input_modalities":                  []string{"text"},
		"supports_reasoning_effort_updates": true,
		"use_responses_lite":                false,
		"tool_mode":                         "default",
		"multi_agent_version":               "v2",
		"support_verbosity":                 false,
		"apply_patch_tool_type":             "freeform",
		"truncation_policy":                 map[string]any{"mode": "tokens", "limit": 10000},
		"experimental_supported_tools":      []string{},
	}
}

func effortLevels() []map[string]string {
	return []map[string]string{
		{"effort": "low", "description": "shorter answers"},
		{"effort": "medium", "description": "balanced"},
		{"effort": "high", "description": "think longer"},
	}
}

const fallbackTemplate = `You are Codex, a coding agent working in the user's approved workspace.
Read before writing, keep patches small, run the project's own checks, and state
what you verified and what you did not. These instructions come from Codex Web
Lite because the installed Codex binary did not expose its own bundled template.`

// BundledModels reads Codex's own model catalog keyed by slug. A missing or
// unreadable binary returns nil, and CatalogJSONWith then uses conservative
// defaults rather than pretending to know a capability.
func BundledModels(ctx context.Context, nativeBin string) map[string]map[string]any {
	if nativeBin == "" {
		return nil
	}
	out, err := exec.CommandContext(ctx, nativeBin, "debug", "models", "--bundled").Output()
	if err != nil {
		return nil
	}
	var cat struct {
		Models []map[string]any `json:"models"`
	}
	if json.Unmarshal(out, &cat) != nil {
		return nil
	}
	rows := make(map[string]map[string]any, len(cat.Models))
	for _, m := range cat.Models {
		slug, _ := m["slug"].(string)
		if slug != "" {
			rows[slug] = m
		}
	}
	return rows
}

// BundledTemplate reads Codex's own instruction template from its bundled
// model catalog, so the plan catalog keeps the real harness prompt. A missing
// binary is reported by returning "".
func BundledTemplate(ctx context.Context, nativeBin string) string {
	rows := BundledModels(ctx, nativeBin)
	for _, m := range rows {
		if mm, ok := m["model_messages"].(map[string]any); ok {
			if s, ok := mm["instructions_template"].(string); ok && strings.TrimSpace(s) != "" {
				return s
			}
		}
	}
	return ""
}

// AgentFiles are the specialized subagents installed beside the plan profile.
// They use the current standalone schema: name, description and instructions.
// They inherit the parent's permissions and provider; none weakens the sandbox.
func AgentFiles() map[string]string {
	return map[string]string{
		"cwl-architect.toml": `# Written by cwl (Codex Web Lite). Remove with: cwl plan uninstall
name = "cwl_architect"
description = "Read-only architecture and requirements analyst. Produces a plan, trade-offs, risks and assumptions without editing files."
developer_instructions = """
Inspect only the approved workspace. Produce a concise architecture plan, the
trade-offs you considered, the risks you found, and explicit assumptions.
Do not edit files, run destructive commands, or access credentials. Prefer
evidence from the repository over guesses.
"""
`,
		"cwl-developer.toml": `# Written by cwl (Codex Web Lite). Remove with: cwl plan uninstall
name = "cwl_developer"
description = "Implements one bounded task in the approved workspace and validates it with the project's own checks."
developer_instructions = """
Implement only the assigned bounded task. Keep patches small, avoid files owned
by another concurrent agent, never touch credentials, and run the relevant local
tests. Report exactly what changed and which checks passed or failed.
"""
`,
		"cwl-reviewer.toml": `# Written by cwl (Codex Web Lite). Remove with: cwl plan uninstall
name = "cwl_reviewer"
description = "Read-only reviewer focused on correctness, security, regressions and missing tests."
developer_instructions = """
Review the proposed changes for correctness, security, behavior regressions and
missing tests. Do not change files. Separate observed results from unverified
assumptions, lead with concrete findings, and cite files and symbols.
"""
`,
	}
}

func firstNonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return fallback
}

// tomlString quotes a value so a Windows path with backslashes survives.
func tomlString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// WriteProfile writes the plan profile only when the file is absent or was
// written by cwl. A foreign file is refused, never overwritten.
func WriteProfile(home, body string) (string, error) {
	path := ProfilePath(home)
	if b, err := os.ReadFile(path); err == nil && !strings.Contains(string(b), "Written by cwl") {
		return path, fmt.Errorf("codex: %s was not written by cwl; leaving it untouched", path)
	}
	if err := writeAtomic(path, []byte(body)); err != nil {
		return path, err
	}
	return path, nil
}

// InstallAgents writes the three cwl agent files, refusing to replace a file
// with the same name that cwl did not write.
func InstallAgents(home string) error {
	dir := AgentDir(home)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("codex: create %s: %w", dir, err)
	}
	for name, body := range AgentFiles() {
		path := filepath.Join(dir, name)
		if b, err := os.ReadFile(path); err == nil && !strings.Contains(string(b), "Written by cwl") {
			return fmt.Errorf("codex: %s already exists and was not written by cwl", path)
		}
		if err := writeAtomic(path, []byte(body)); err != nil {
			return err
		}
	}
	return nil
}

// RemoveProfile deletes only the profile and agent files this package wrote.
func RemoveProfile(home string) error {
	path := ProfilePath(home)
	if b, err := os.ReadFile(path); err == nil && !strings.Contains(string(b), "Written by cwl") {
		return fmt.Errorf("codex: %s was not written by cwl; leaving it untouched", path)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for name := range AgentFiles() {
		p := filepath.Join(AgentDir(home), name)
		if b, err := os.ReadFile(p); err == nil && strings.Contains(string(b), "Written by cwl") {
			_ = os.Remove(p)
		}
	}
	return nil
}

func writeAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("codex: create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("codex: create temp beside %s: %w", path, err)
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

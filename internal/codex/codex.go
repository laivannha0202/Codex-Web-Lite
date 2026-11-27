// Package codex owns the official Codex executable: discovery, argument
// construction and process lifetime. It never reimplements the harness.
package codex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// ProviderName is the documented per-process Responses provider for
// ChatGPT-plan usage through the public API endpoint.
const ProviderName = "openai_chatgpt_plan"

// APIProviderName is the explicit, separately-billed API-key provider.
const APIProviderName = "cwl_openai_api"

// EnvAccessToken carries the OAuth access token to the child. The value never
// appears on a command line.
const EnvAccessToken = "ACCESS_TOKEN"

// EnvAPIKey carries an explicit API key for the opt-in openai-api mode.
const EnvAPIKey = "CWL_OPENAI_API_KEY"

// Info describes the resolved executable.
type Info struct {
	Path    string
	Version string
}

// ErrNotFound means no official Codex executable was located.
var ErrNotFound = errors.New("codex: executable not found; install the official Codex CLI or set CWL_CODEX")

// Discover locates the official Codex executable. Order: CWL_CODEX, PATH, then
// the well-known npm global locations on Windows and Unix.
func Discover() (Info, error) {
	candidates := []string{}
	if p := os.Getenv("CWL_CODEX"); p != "" {
		candidates = append(candidates, p)
	}
	if p, err := exec.LookPath("codex"); err == nil {
		candidates = append(candidates, p)
	}
	candidates = append(candidates, knownLocations()...)
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if fi, err := os.Stat(c); err != nil || fi.IsDir() {
			continue
		}
		// npm shims are .cmd/.ps1 scripts; the native binary is what we spawn.
		if runtime.GOOS == "windows" && strings.HasSuffix(strings.ToLower(c), ".cmd") {
			if native := nativeSibling(c); native != "" {
				c = native
			} else {
				continue
			}
		}
		return Info{Path: c}, nil
	}
	return Info{}, ErrNotFound
}

// knownLocations lists install paths used by the official npm package and
// direct downloads.
func knownLocations() []string {
	exe := "codex"
	if runtime.GOOS == "windows" {
		exe = "codex.exe"
	}
	var out []string
	if home, err := os.UserHomeDir(); err == nil {
		base := filepath.Join(home, "AppData", "Roaming", "npm")
		if runtime.GOOS != "windows" {
			base = filepath.Join(home, ".local", "bin")
		}
		out = append(out, filepath.Join(base, exe))
		if runtime.GOOS == "windows" {
			// npm-installed platform package layout.
			out = append(out,
				filepath.Join(home, "AppData", "Roaming", "npm", "node_modules", "@openai", "codex-win32-x64", "vendor", "x86_64-pc-windows-msvc", "bin", exe),
				filepath.Join(home, "AppData", "Roaming", "npm", "node_modules", "@openai", "codex", "bin", exe),
			)
		}
		out = append(out, filepath.Join(home, ".codex", "bin", exe))
	}
	if runtime.GOOS == "windows" {
		if pf := os.Getenv("ProgramFiles"); pf != "" {
			out = append(out, filepath.Join(pf, "Codex", exe))
		}
	}
	out = append(out, "/usr/local/bin/"+exe, "/opt/homebrew/bin/"+exe)
	return out
}

// nativeSibling maps an npm .cmd shim to the native binary beside it, if any.
func nativeSibling(cmdPath string) string {
	dir := filepath.Dir(cmdPath)
	for _, rel := range []string{
		filepath.Join(dir, "node_modules", "@openai", "codex-win32-x64", "vendor", "x86_64-pc-windows-msvc", "bin", "codex.exe"),
		filepath.Join(filepath.Dir(dir), "@openai", "codex-win32-x64", "vendor", "x86_64-pc-windows-msvc", "bin", "codex.exe"),
	} {
		if fi, err := os.Stat(rel); err == nil && !fi.IsDir() {
			return rel
		}
	}
	return ""
}

// Version asks the executable for its version string.
func Version(ctx context.Context, path string) (string, error) {
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return "", fmt.Errorf("codex: version: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// Config is the per-process provider configuration for app-server.
type Config struct {
	// Mode is "chatgpt-plan" or "openai-api"; there is no automatic fallback.
	Mode string
	// AccessToken is the ChatGPT-plan OAuth access token (chatgpt-plan mode).
	AccessToken string
	// APIKey is the explicit API credential (openai-api mode).
	APIKey string
	// BaseURL overrides the API base URL for the selected mode. Used by tests.
	BaseURL string
}

// Args builds the app-server argument vector. Everything is a separate argv
// element: no shell interpolation is ever involved.
func Args(cfg Config) []string {
	args := []string{"app-server", "--listen", "stdio://"}
	provider := ProviderName
	envKey := EnvAccessToken
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	if cfg.Mode == "openai-api" {
		provider = APIProviderName
		envKey = EnvAPIKey
	}
	kv := [][2]string{
		{"model_provider", provider},
		{"model_providers." + provider + ".name", map[bool]string{true: "OpenAI API key", false: "ChatGPT plan"}[cfg.Mode == "openai-api"]},
		{"model_providers." + provider + ".base_url", baseURL},
		{"model_providers." + provider + ".env_key", envKey},
		{"model_providers." + provider + ".wire_api", "responses"},
		{"model_providers." + provider + ".supports_websockets", "false"},
	}
	if cfg.Mode != "openai-api" {
		kv = append(kv, [2]string{"model_providers." + provider + ".requires_openai_auth", "false"})
	}
	for _, p := range kv {
		args = append(args, "-c", p[0]+"="+quoteTOML(p[0], p[1]))
	}
	return args
}

// quoteTOML renders a config value the way the CLI's TOML parse expects: strings
// quoted unless already a bare TOML literal.
func quoteTOML(key, val string) string {
	switch val {
	case "true", "false":
		return val
	}
	if strings.HasSuffix(key, ".env_key") || strings.HasSuffix(key, ".wire_api") || key == "model_provider" || strings.HasSuffix(key, ".supports_websockets") || strings.HasSuffix(key, ".requires_openai_auth") {
		return `"` + strings.ReplaceAll(val, `"`, `\"`) + `"`
	}
	return `"` + strings.ReplaceAll(val, `"`, `\"`) + `"`
}

// Env builds the child environment: the parent environment plus exactly one
// credential variable for the selected mode. Existing unrelated Codex
// variables are preserved; no global config file is touched.
func Env(cfg Config) []string {
	env := make([]string, 0, len(os.Environ())+2)
	for _, e := range os.Environ() {
		name, _, _ := strings.Cut(e, "=")
		switch name {
		case EnvAccessToken, EnvAPIKey, "OPENAI_API_KEY":
			continue // never inherit stale or foreign credentials
		}
		env = append(env, e)
	}
	if cfg.Mode == "openai-api" {
		env = append(env, EnvAPIKey+"="+cfg.APIKey)
	} else {
		env = append(env, EnvAccessToken+"="+cfg.AccessToken)
	}
	return env
}

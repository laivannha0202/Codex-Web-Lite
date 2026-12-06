package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/laivannha0202/codex-web-lite/internal/proc"
)

func launchClaude(ctx context.Context, dir, bin, workspace, model, resume string) error {
	key := os.Getenv("GATEWAY_CLIENT_KEY")
	_ = os.Unsetenv("GATEWAY_CLIENT_KEY")
	digest, found := strings.CutPrefix(key, "gw_")
	if _, err := hex.DecodeString(digest); !found || len(digest) != 64 || err != nil {
		return errors.New("set GATEWAY_CLIENT_KEY to a local Gateway API key")
	}
	if model == "" || strings.ContainsAny(model, "\r\n") {
		return errors.New("select a model with -model")
	}
	if !filepath.IsAbs(workspace) || strings.HasPrefix(workspace, `\\`) {
		return errors.New("select a local absolute workspace path with -workspace")
	}
	root, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return err
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() || strings.HasPrefix(root, `\\`) {
		return errors.New("workspace must be an existing local directory")
	}
	if bin != "" && (!filepath.IsAbs(bin) || !strings.EqualFold(filepath.Base(bin), "claude.exe") || strings.HasPrefix(bin, `\\`)) {
		return errors.New("-claude-bin must be the absolute path of the local native claude.exe")
	}
	dir, err = gatewayDir(dir)
	if err != nil {
		return err
	}
	base, err := runningInstance(ctx, dir)
	if err != nil {
		return err
	}
	installed := claudeInstallation{dir: dir, override: bin, slot: make(chan struct{}, 1)}
	bin, _, err = installed.executable(ctx, false)
	if err != nil {
		return err
	}
	if err := checkClaudeExecutableOutsideWorkspace(bin, root); err != nil {
		return err
	}
	if err := checkClaudeModel(ctx, base, key, model); err != nil {
		return err
	}
	args := []string{"--model", model, "--disallowedTools", "Bash", "PowerShell", "Monitor"}
	if resume != "" {
		args = append(args, "--resume", resume)
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir = root
	cmd.Env = claudeEnvironment(base, key, model)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return proc.RunInteractive(ctx, cmd)
}

func checkClaudeModel(ctx context.Context, base, key, model string) error {
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/models", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Anthropic-Version", "2023-06-01")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var catalog struct {
		Data []struct{ ID string }
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&catalog) != nil {
		return errors.New("Gateway refused model discovery; check its local client key and readiness")
	}
	for _, entry := range catalog.Data {
		if entry.ID == model {
			return nil
		}
	}
	return errors.New("model is not listed by the running Gateway")
}

func claudeEnvironment(base, key, model string) []string {
	var env []string
	for _, value := range os.Environ() {
		name, _, _ := strings.Cut(value, "=")
		name = strings.ToUpper(name)
		switch {
		case strings.HasPrefix(name, "ANTHROPIC_"), strings.HasPrefix(name, "CLAUDE_CODE_USE_"),
			strings.HasPrefix(name, "CWL_PLAN_"), strings.HasPrefix(name, "GATEWAY_"),
			name == "OPENAI_API_KEY", name == "HTTP_PROXY", name == "HTTPS_PROXY", name == "ALL_PROXY",
			name == "MAX_THINKING_TOKENS", name == "ENABLE_TOOL_SEARCH", name == "CLAUDE_CODE_GATEWAY_HINT_HEADERS",
			name == "CLAUDE_CODE_SUBAGENT_MODEL", name == "CLAUDE_CODE_SUBAGENT_MODEL_FORCE":
		default:
			env = append(env, value)
		}
	}
	return append(env, "ANTHROPIC_BASE_URL="+base, "ANTHROPIC_AUTH_TOKEN="+key, "ANTHROPIC_MODEL="+model,
		"ANTHROPIC_CUSTOM_MODEL_OPTION="+model, "MAX_THINKING_TOKENS=0", "ENABLE_TOOL_SEARCH=false",
		"CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY=1", "CLAUDE_CODE_GATEWAY_HINT_HEADERS=1",
		"CLAUDE_CODE_SUBAGENT_MODEL="+model, "CLAUDE_CODE_SUBAGENT_MODEL_FORCE=1")
}

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/laivannha0202/codex-web-lite/internal/config"
	"github.com/laivannha0202/codex-web-lite/internal/folderpicker"
	"github.com/laivannha0202/codex-web-lite/internal/gateway"
)

func newProjectClient(dir, override, address, dataDir string) gateway.ProjectClient {
	claude := &claudeInstallation{dir: dir, override: override, slot: make(chan struct{}, 1)}
	return gateway.ProjectClient{
		Prepare: claude.prepare,
		Start:   claude.start,
		Pick: func(ctx context.Context) (string, error) {
			path, err := folderpicker.Pick(ctx)
			if errors.Is(err, folderpicker.ErrCancelled) {
				return "", nil
			}
			return path, err
		},
		Explorer: func(action string) error { return configureExplorer(action, address, dataDir) },
	}
}

func (c *claudeInstallation) start(ctx context.Context, root, base, key string) error {
	bin, _, err := c.executable(ctx, false)
	if err != nil {
		return err
	}
	if err := checkClaudeModel(ctx, base, key, gateway.Route); err != nil {
		return errors.New("Claude Code không xác minh được model Web handoff qua Gateway.")
	}
	profiles := filepath.Join(c.dir, "claude-sessions")
	if err := config.EnsurePrivateDir(profiles); err != nil {
		return errors.New("Không thể mở thư mục profile riêng cho Claude Code.")
	}
	profile, err := os.MkdirTemp(profiles, "session-")
	if err != nil {
		return errors.New("Không thể tạo profile riêng cho Claude Code.")
	}
	defer os.RemoveAll(profile)
	if err := config.WriteAtomic(filepath.Join(profile, "settings.json"), map[string]any{
		"disableAllHooks":   true,
		"autoMemoryEnabled": false,
	}); err != nil {
		return errors.New("Không thể lưu cấu hình phiên Claude Code.")
	}
	if err := runClaudeConsole(ctx, bin, root, managedClaudeArgs(), projectClaudeEnv(base, key, profile)); err != nil && ctx.Err() == nil {
		return err
	}
	return ctx.Err()
}

func managedClaudeArgs() []string {
	return []string{"--bare", "--setting-sources", "", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
		"--tools", "", "--disallowedTools", "mcp__*", "--disable-slash-commands", "--model", gateway.Route}
}

func managedClaudeEnv() []string {
	var env []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(name) {
		case "SYSTEMROOT", "WINDIR", "SYSTEMDRIVE", "TEMP", "TMP", "PATHEXT", "USERPROFILE", "LOCALAPPDATA", "APPDATA", "PROGRAMFILES", "PROGRAMFILES(X86)", "PROGRAMDATA":
			env = append(env, entry)
		}
	}
	system := filepath.Join(os.Getenv("SystemRoot"), "System32")
	paths := []string{system, filepath.Join(system, "WindowsPowerShell", "v1.0")}
	if programFiles := os.Getenv("ProgramFiles"); programFiles != "" {
		paths = append(paths, filepath.Join(programFiles, "Git", "cmd"))
	}
	return append(env, "PATH="+strings.Join(paths, string(os.PathListSeparator)), "COMSPEC="+filepath.Join(system, "cmd.exe"),
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1", "DISABLE_UPDATES=1")
}

func projectClaudeEnv(base, key, profile string) []string {
	return append(managedClaudeEnv(), "CLAUDE_CONFIG_DIR="+profile,
		"ANTHROPIC_BASE_URL="+base, "ANTHROPIC_API_KEY="+key, "ANTHROPIC_MODEL="+gateway.Route,
		"ANTHROPIC_CUSTOM_MODEL_OPTION="+gateway.Route, "MAX_THINKING_TOKENS=0", "ENABLE_TOOL_SEARCH=false",
		"CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS=1", "CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY=1",
		"CLAUDE_CODE_GATEWAY_HINT_HEADERS=1", "CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1")
}

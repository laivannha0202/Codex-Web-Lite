package chatgptplan

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// AppServerArgs configures only the officially documented OAuth plan route.
// Native sandbox and approval policy are not weakened. Credentials must not be
// inherited by shell tools. Verify this on the pinned real Codex version before use.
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

// Command builds a stdio app-server child using an explicitly trusted real
// executable (use integration.Discover in CWL; never invoke its codex shim).
// Supply a protected, fresh Grant. Close/restart after refresh, then thread/resume.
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
func childEnv(env []string, token string) []string {
	// Keep only core runtime variables; never pass the parent OAuth refresh token,
	// other API keys, or CWL control credentials into the child.
	allowed := map[string]bool{"PATH": true, "HOME": true, "USER": true, "LOGNAME": true, "USERNAME": true, "USERPROFILE": true, "SYSTEMROOT": true, "WINDIR": true, "COMSPEC": true, "PATHEXT": true, "TEMP": true, "TMP": true, "TMPDIR": true, "APPDATA": true, "LOCALAPPDATA": true, "HOMEDRIVE": true, "HOMEPATH": true, "LANG": true, "LC_ALL": true, "TERM": true, "CODEX_HOME": true, "XDG_CONFIG_HOME": true, "XDG_CACHE_HOME": true, "XDG_DATA_HOME": true}
	var out []string
	for _, e := range env {
		k, _, ok := strings.Cut(e, "=")
		if ok && allowed[strings.ToUpper(k)] {
			out = append(out, e)
		}
	}
	return append(out, "ACCESS_TOKEN="+token)
}

// RunAppServer forwards the JSON-RPC protocol over stdio; the calling UI must
// implement initialize/initialized, thread/start or resume, turn/start, events,
// approvals, cancellation and refresh. Discard raw stderr in this starter.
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

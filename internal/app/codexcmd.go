package app

import (
	"os"
	"os/exec"
	"strings"
)

// codexArgs builds the argv for a Codex session whose cwd is the operator's
// current directory. `-p cwl` selects the cwl profile (written into
// CODEX_HOME/config.toml by the installer, so no flag is needed at the prompt);
// the working directory is inherited, never passed, and every operator argument
// is forwarded verbatim.
func codexArgs(args []string) []string {
	if hasFlag(args, "-p", "--profile") || metaCommand(args) {
		return args
	}
	out := make([]string, 0, len(args)+2)
	out = append(out, "-p", "cwl")
	return append(out, args...)
}

// codexCommand builds the interactive Codex session for this provider. The
// bearer travels in the environment (Codex's env_key), never in argv, and the
// directory is inherited: `codex` launched in a project works on that project
// without a workspace picker.
func codexCommand(bin string, dir string, args []string, token string) *exec.Cmd {
	cmd := exec.Command(bin, codexArgs(args)...)
	cmd.Env = append(envWithout(os.Environ(), "CWL_LOCAL_TOKEN"), "CWL_LOCAL_TOKEN="+token)
	if dir != "" {
		cmd.Dir = dir
	}
	return cmd
}

// envWithout returns base minus any assignment of key.
func envWithout(base []string, key string) []string {
	out := make([]string, 0, len(base))
	for _, kv := range base {
		if len(kv) > len(key) && kv[:len(key)+1] == key+"=" {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// metaCommand reports a Codex invocation that is not a session: Codex itself
// refuses --profile for these ("--profile only applies to runtime commands"),
// so `codex --version` must reach the original argv untouched.
func metaCommand(args []string) bool {
	if len(args) == 0 {
		return false // no arguments is the interactive session
	}
	switch args[0] {
	case "--version", "-V", "version", "--help", "-h", "help",
		"login", "logout", "completion", "apply", "mcp", "uninstall":
		return true
	}
	return strings.HasPrefix(args[0], "-") && !strings.HasPrefix(args[0], "--cd")
}

// hasFlag reports whether args already select a profile, so a forwarded
// `--profile x` is never doubled.
func hasFlag(args []string, names ...string) bool {
	for _, a := range args {
		for _, n := range names {
			if a == n || strings.HasPrefix(a, n+"=") {
				return true
			}
		}
	}
	return false
}

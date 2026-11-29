package app

import (
	"context"
	"os"
	"os/exec"
)

// runCodex runs a read-only Codex diagnostic command and returns its stdout.
func runCodex(ctx context.Context, bin string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, bin, args...).Output()
}

// codexCommand builds an interactive Codex session for this provider. The
// bearer travels in the environment (Codex's env_key), never in argv.
func codexCommand(bin, dir, token string) (*exec.Cmd, error) {
	cmd := exec.Command(bin, "-p", "cwl", "--cd", dir)
	cmd.Env = append(envWithout(os.Environ(), "CWL_LOCAL_TOKEN"), "CWL_LOCAL_TOKEN="+token)
	cmd.Dir = dir
	return cmd, nil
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

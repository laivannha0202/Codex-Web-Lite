package workspace

import "github.com/laivannha0202/codex-web-lite/internal/proc"

// ChildEnvForTest exposes the child environment to the leak test.
func ChildEnvForTest() []string { return proc.ChildEnv() }

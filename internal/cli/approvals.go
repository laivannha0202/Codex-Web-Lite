package cli

import (
	"fmt"

	"github.com/laivannha0202/codex-web-lite/internal/approval"
	"github.com/laivannha0202/codex-web-lite/internal/workspace"
)

// approvals opens the local operator console when the policy allows side
// effects. Without it a client that cannot elicit (ChatGPT Web) could never get
// a write approved.
//
// It is a hard error, not a warning: a runtime with no console cannot ask, and
// starting it silently in that state would hide every refusal.
func approvals(env Env, w *workspace.Workspace) (*approval.Engine, error) {
	if !w.Policy.Write && !w.Policy.Exec {
		return nil, nil
	}
	e, err := approval.Open()
	if err != nil {
		return nil, fmt.Errorf("%w; --allow-write and --allow-exec need a human to approve each call", err)
	}
	fmt.Fprintln(env.Stderr, "approval: side effects appear on this console; type `y <id>` to allow once, `n <id>` to deny")
	return e, nil
}

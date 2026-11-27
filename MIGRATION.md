# Migration: TypeScript/Bun → Go Native Edition

This decision supersedes the earlier language/runtime specification. It does not authorize deleting user work. The previous workspace state is unknown.

## Operator handoff
1. Interrupt the active OMP turn with Ctrl+C and confirm pending work has stopped. Exit the session using its supported quit command (check help if needed). Inspect any active builds/tests separately; do not kill unrelated processes.
2. Safest path: retain the old directory untouched and extract this Go kit into a new sibling directory named `codex-web-lite-go-starter`. Open OMP there. Do not copy credential stores, history, or generated dependency folders into the new project.
3. If continuing in the same repository instead, inspect `git status --short`, `git diff`, staged changes and untracked files. Preserve original docs and source in a user-approved backup or branch; do not automatically commit secrets. Do not run reset/clean, destructive commands or overwrite unrelated edits. Request consent if replacing conflicting files or archiving work requires it.

## Agent migration contract
- Read the new AGENTS.md, PROJECT_SPEC.md, BUILD_PROMPT.md, docs/UPSTREAM.md and docs/PROGRESS.md. Treat prior instructions about Bun/TypeScript as superseded for this implementation. Do not edit global OMP/Codex settings.
- Inventory any prior code. Preserve valuable research, upstream pins, protocol fixtures, tests and acceptance criteria. Verify each reused assumption against current upstream. Record what is reused and what is rebuilt in docs/PROGRESS.md.
- Reimplement application source and tests in idiomatic Go. Do not mechanically translate async TS code; use context, explicit goroutine ownership, bounded channels and typed errors. Keep native Codex state and execution in Codex.
- No JS/TS, Python, or Rust sidecar; no Bun/Node runtime. External Codex and optional tunnel binaries are allowed. Prior implementation may remain outside the new Go tree as read-only reference. No deleting it unless authorized.
- Reset Go acceptance evidence to PENDING; previous test outcomes are references only. Run Go tests and real smoke gates. Document any unsupported official flow rather than inventing a workaround.
- Finish all unblocked phases, report live/account/platform gates separately, and update the progress ledger. No claim of parity or speedup without evidence.

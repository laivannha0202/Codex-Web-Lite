# Security and threat model — MCP-native

`cwl` in its primary mode is a **tool server** for one workspace. It holds no
model credential, calls no inference endpoint, and never opens an inbound public
port. The untrusted inputs are the model's tool arguments and the repository
content it reads; the trusted boundary is the operator's launch flags.

## Assets

| Asset | Where | Control |
|---|---|---|
| MCP bearer token | `$CWL_HOME/mcp-token` (0600) or `CWL_MCP_TOKEN` | generated once with `crypto/rand`, compared in constant time, required on every `/mcp` request, never logged |
| Workspace content | the `--root` tree | every path resolved inside the root, symlinks resolved and re-checked |
| Operator's machine | whatever `--allow-exec` permits | opt-in only; allowlisted child environment; bounded time and output; process tree killed on cancel |
| Legacy SIWC/profile material | `$CWL_HOME/profiles/…` | untouched and unread by `cwl mcp`; a test forbids importing that code from the MCP path |

## Defences

| Risk | Control | Evidence |
|---|---|---|
| Path traversal (`..`, absolute, encoded) | `workspace.Resolve` rejects anything outside the canonical root | `TestResolveRefusesEscape` |
| Symlink escape | link target resolved and re-checked against the root | `TestResolveRefusesSymlinkEscape`, template escape test |
| Unauthorised write | `--allow-write` gate returns `denied by workspace policy` | `TestWriteDeniedWithoutPolicy`, `TestWriteToolsRespectPolicy` |
| Partial or hostile patch | `git apply --check` must pass first; nothing is written otherwise; CRLF normalised | `TestApplyPatchFailsClosed` |
| Unbounded output | 64 KiB budget keeping head and tail with an explicit truncation marker | `limitedWriter` |
| Runaway command | 120 s default (max 600 s), Windows job object / POSIX process group, tree killed on timeout or protocol cancel | `TestRunBoundsOutputAndExits` |
| Secret leakage into a model-proposed process | child env built from an allowlist; no `CWL_*`, no provider keys | `TestCleanEnvDropsStateAndTokens` |
| Secret leakage into results | `security.Redact` applied to every tool text block and error | `TestRedact*` |
| Unauthenticated remote access | loopback-only bind without a token; 401 otherwise | HTTP smoke: unauth `POST /mcp` → 401 |
| Prompt injection from repository content | the model is untrusted by design: every write/exec still needs the operator's launch flags, and ChatGPT separately confirms write actions | design + `docs/COMPATIBILITY.md` |
| Silent inference reintroduction | `internal/mcpserver` and `internal/workspace` may not import `internal/auth`/`internal/session` nor name an inference endpoint | `TestMCPPathHasNoInferenceOrCredentials` |
| Duplicate execution | one call, one process; no retry of a side effect; cancelled requests are not replayed | design (`Run` has no retry) |

## Known limits

- No OS-level sandbox. The jail is path-based; a permitted command still runs with
  the operator's full rights. `ponytail:` upgrade path — AppContainer (Windows)
  or a user namespace (Linux) when untrusted tenants must be supported.
- ChatGPT-side confirmation is host behaviour; `readOnlyHint` is advisory. The
  real guarantee is the local launch flags, not the host UI.
- The bearer token is static. Rotation means replacing `CWL_MCP_TOKEN` and
  restarting; there is no OAuth flow, so no client secrets are stored.
- Windows `0600` is approximated by the private directory's DACL; another process
  running as the same user can read the token file.
- `tunnel-client` and any reverse proxy are outside this threat model: they see
  plaintext MCP traffic between themselves and the loopback listener.
- Race verification needs a C toolchain; it ran here for the new packages.

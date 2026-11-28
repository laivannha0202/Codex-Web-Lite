# Security and threat model

`cwl` is a tool server for one workspace. It holds no model credential, calls no
inference endpoint, and never opens an inbound public port. Untrusted inputs are
the model's tool arguments and the repository content it reads; the trusted
boundary is the operator's launch flags plus the per-call confirmation.

## Assets

| Asset | Where | Control |
|---|---|---|
| MCP bearer token | `$CWL_HOME/mcp-token` in the private dir, or `CWL_MCP_TOKEN` | `crypto/rand`, 32 bytes, constant-time compare, required on every `/mcp` request, never printed |
| Tunnel API key | `CONTROL_PLANE_API_KEY` in the environment | passed to the child by `env:` name, never argv; scrubbed from logs, `RedactEnv` |
| Workspace content | the `--root` tree | handle-relative `os.Root` opens; escape, hard link and credential names refused |
| Operator's machine | whatever `--allow-exec` permits | opt-in, per-call confirmation, bounded time/output, tree kill |
| Token file for the tunnel client | temp file, `0600` outside Windows ACL model | removed when the run ends |

## Defences

| Risk | Control | Evidence |
|---|---|---|
| Path traversal | `os.Root` resolves every open relative to the handle; `..`, absolute and expanded aliases rejected | `TestResolveRefusesEscape` |
| Symlink/junction/rename race | the handle, not the path string, decides; links pointing out fail to open | `TestRefusesSymlinkEscape` |
| Hard link into a private file | link count > 1 refused | `TestRefusesHardLinkedFile` |
| Credential exfiltration by the model | deny-list of names (`.git`, `.ssh`, `.aws`, `.gnupg`, `.env*`, `.netrc`, `.pgpass`, `.git-credentials`, keys, `mcp-token`, `state.json`, …), no override; search and glob skip them | `TestRefusesCredentialLikePaths`, `TestSearchSkipsCredentialFiles` |
| Unapproved write | launch flag gate, then MRTR confirmation; decline or no capability ⇒ `isError`, no file | `TestWriteDeniedWithoutPolicy`, `TestWriteToolsRespectPolicy`, `TestNoApproverMeansNoSideEffect` |
| Hostile patch | `git apply --check` before writing; `core.hooksPath` and `core.fsmonitor` disabled; `GIT_TERMINAL_PROMPT=0` | `TestApplyPatchFailsClosed` |
| Repo-configured git hook execution | hooks path pointed at `os.DevNull` | `workspace.Git` |
| Runaway command | timeout 110 s / cap 115 s, 64 KiB bounded output, job object / process group kill | `TestRunKillsTreeOnTimeout` |
| Secret leak into a command | allowlisted child env | `TestChildEnvDropsStateAndTokens` |
| Secret leak into results/logs | `security.Redact` on text, errors and tunnel stderr | `internal/security` tests |
| Unauthenticated remote access | loopback bind enforced; 401 otherwise | `TestHTTPListenerRequiresTokenAndAnswersHealth` |
| Body-flood / slow-loris | 16 MiB body cap, header read timeout, idle timeout, session timeout | `ServeHTTP` |
| Silent inference reintroduction | dependency proof on `cmd/cwl` + text scan of the product packages | `TestProductPathHasNoInferenceOrCredentials` |
| Tunnel argv exposed in `ps` | `env:` and `file:` references only | `TestBuildKeepsSecretsOutOfArgv` |
| Stale token file after a crash | deleted at supervisor exit; regenerated per run | `TestSupervisorRestarts` |

## Known limits

- No OS sandbox. The jail is path-based; an approved command runs with the
  operator's rights. `ponytail:` upgrade path — AppContainer on Windows or a user
  namespace on Linux when untrusted tenants must be supported.
- The confirmation is enforceable, not advisory: an elicitation-capable host
  answers an MCP `inputRequests` bound to the operation's arguments, and every
  other host is answered on this machine's console by a human (`y <id>`). A host
  that can do neither runs nothing. The launch flag stays the first gate.
- Anyone with a shell as the same user can type `y <id>` on that console or read
  the bearer token from the private state dir; the approval UI does not defend
  against a compromised operator account.
- The MCP bearer token is static; rotation means replacing it and restarting.
- On Windows the token file's protection is the private directory's DACL; another
  process running as the same user can read it.
- `tunnel-client` and any proxy are outside this model: they see plaintext MCP
  traffic on loopback and hold the control-plane key.
- Race verification needs a C toolchain; the fuzz corpus is short-run, not a proof.

# Security and threat model

`cwl` has two halves. The **tool server** holds no model credential, calls no
inference endpoint and never opens an inbound public port. The optional
**provider** serves a loopback Responses endpoint for Codex and performs **no
inference and no outbound model call**: each turn becomes a task whose prompt the
operator pastes into their own ChatGPT Web conversation, and whose answer they
push back. It holds its own loopback bearer, stored in DPAPI; it holds no OpenAI,
ChatGPT or Codex credential, and reads no browser session, cookie or token. The
opt-in **Full Harness** broker gives that conversation the native tools inside
one workspace under the operator's write/exec policy, with every write and
command answered by the operator. Untrusted inputs are the model's tool arguments
and the repository content it reads; the trusted boundary is the operator's
launch flags plus the per-call confirmation.

## Assets

| Asset | Where | Control |
|---|---|---|
| MCP bearer token | `$CWL_HOME/mcp-token` in the private dir, or `CWL_MCP_TOKEN` | `crypto/rand`, 32 bytes, constant-time compare, required on every `/mcp` request, never printed |
| Tunnel API key (saved connection) | `$CWL_HOME/secrets/<name>.key`, DPAPI-encrypted under this user | `CryptProtectData` with app entropy; never in `settings.json`, argv, logs or any HTTP response — the dashboard reports only `has_key` |
| Dashboard session | memory only, in the `cwl_session` cookie | 32 random bytes, `HttpOnly`, `SameSite=Strict`, minted from a one-time `?t=` link printed on the console; constant-time compare |
| Tunnel API key | `CONTROL_PLANE_API_KEY` in the environment | passed to the child by `env:` name, never argv; scrubbed from logs, `RedactEnv` |
| Workspace content | the `--root` tree | handle-relative `os.Root` opens; escape, hard link and credential names refused |
| Operator's machine | whatever `--allow-exec` permits | opt-in, per-call confirmation, bounded time/output, tree kill |
| Provider bearer | `$CWL_HOME/secrets/provider-token`, DPAPI-encrypted | `crypto/rand`, 32 bytes, constant-time compare, required on `/v1/*`, `/control/*` and `/harness/*`; reaches Codex only as `CWL_LOCAL_TOKEN` in its environment |
| Harness capability | memory only, minted per task | 16 random bytes, 15-minute expiry, release or broker shutdown ends it; replay of an identical mutation is refused |
| Turn handle (`turn` argument) | memory only, minted per waiting turn | 32 random bytes, written only into that turn's own prompt; 15-minute expiry and death on delivery, cancellation or shutdown. It is the only turn identity: a task id or a path authorizes nothing |
| Connector bearer | `$CWL_HOME/mcp-token` in the private dir | one value for the whole install, because a ChatGPT connector's `Authorization` header is fixed at install and no prompt can change it; it authenticates this machine, and every call still needs a live `turn` handle |
| Codex configuration | `$CODEX_HOME/cwl.config.toml`, `<CWL_HOME>/codex-catalog.json` | only these two files are written; `config.toml`, `auth.json` and every other profile are never opened for writing; removal refuses files without the `Written by cwl` marker |
| MCP bearer token for the tunnel client | child environment only (`CWL_MCP_AUTH`), referenced by `--mcp.extra-headers=Authorization: env:CWL_MCP_AUTH` | never written to disk, never in argv (`TestBuildKeepsSecretsOutOfArgv`, live stub capture) |

## Defences

| Risk | Control | Evidence |
|---|---|---|
| Path traversal | `os.Root` resolves every open relative to the handle; `..`, absolute and expanded aliases rejected | `TestResolveRefusesEscape` |
| Symlink/junction/rename race | the handle, not the path string, decides; links pointing out fail to open | `TestRefusesSymlinkEscape` |
| Hard link into a private file | link count > 1 refused | `TestRefusesHardLinkedFile` |
| Credential exfiltration by the model | deny-list of names (`.git`, `.ssh`, `.aws`, `.gnupg`, `.env*`, `.netrc`, `.pgpass`, `.git-credentials`, keys, `mcp-token`, `state.json`, …), no override; search and glob skip them | `TestRefusesCredentialLikePaths`, `TestSearchSkipsCredentialFiles` |
| Dashboard reached by another origin | loopback-only listener; exact `Host`+port (else 421); `Origin` must match on every POST; per-session `X-CWL-CSRF` (else 403); CSP `frame-ancestors 'none'`, `no-store` | `internal/dashboard/server.go` `guard`/`hostOK`/`originOK`/`csrfOK`, `TestHostAndOriginChecks`, `TestRequiresSession` |
| Dashboard served through the MCP tunnel | the tunnel's `LocalURL` is only `http://<mcp addr>/mcp` | `internal/app/manager.go` `serve` |
| Approval decided twice or after expiry | engine ids are single-use; a second decision answers not-pending (409) | `TestApprovalRoundTrip`, `internal/approval` |
| Unapproved write | launch flag gate, then MRTR confirmation; decline or no capability ⇒ `isError`, no file | `TestWriteDeniedWithoutPolicy`, `TestWriteToolsRespectPolicy`, `TestNoApproverMeansNoSideEffect` |
| Hostile patch | `git apply --check` before writing; `core.hooksPath` and `core.fsmonitor` disabled; `GIT_TERMINAL_PROMPT=0` | `TestApplyPatchFailsClosed` |
| Repo-configured git hook execution | hooks path pointed at `os.DevNull` | `workspace.Git` |
| Runaway command | timeout 110 s / cap 115 s, 64 KiB bounded output, job object / process group kill | `TestRunKillsTreeOnTimeout` |
| Secret leak into a command | allowlisted child env | `TestChildEnvDropsStateAndTokens` |
| Orphaned tunnel client after a crash | Windows job object with `KILL_ON_JOB_CLOSE` armed before the child can spawn anything; closing the handle on exit and on wait | `TestJobObjectKillsTreeWhenHandleCloses`, hard-kill run (no `tunnel-client` left, `:8765`/`:8790` free) |
| Secret leak into results/logs | `security.Redact` on text, errors and tunnel stderr | `internal/security` tests |
| Unauthenticated remote access | loopback bind enforced; 401 otherwise | `TestHTTPListenerRequiresTokenAndAnswersHealth` |
| Body-flood / slow-loris | loopback bind first, then session cookie, then a 1 MiB decoded body cap (`readJSON`), header read timeout, idle timeout, session timeout; oversized bodies reset the connection | `readJSON`, `internal/dashboard/server.go` |
| Silent inference reintroduction into the tool server | dependency proof on the four tool packages + text scan; `cmd/cwl` is the composition root and is checked separately | `TestMCPPathHasNoInferenceOrCredentials`, `TestToolServerCannotReachTheModelProvider` |
| Tunnel argv exposed in `ps` | `env:` and `file:` references only | `TestBuildKeepsSecretsOutOfArgv` |
| Stale credential file after a crash | there is none: the token travels by environment | `TestBuildKeepsSecretsOutOfArgv` |

## Provider-specific risks

| Risk | Control |
|---|---|
| The provider is reachable from a browser page or another machine | binds loopback only; the tunnel forwards `/mcp` only, never `:8766`; bearer required on every request |
| A caller asks for a model the machine does not have | 400 with the discovered list; no silent substitution, so a weak model is never mistaken for the requested one |
| Prompt/response logging leaks code | the provider logs method, model and status only; request bodies are never written |
| Model output drives tool execution | that is Codex's own sandbox and approval policy; the provider never executes anything it generates and advertises no tool of its own |
| A command escaping its workspace | every command runs inside the operator's own Codex sandbox (`codex sandbox -c windows.sandbox="unelevated" -c sandbox_mode="workspace-write"`): a Windows restricted token whose write root is the workspace plus `<root>\.cwl-cache`, no network, and a job object for the tree. **Reads are not confined** (see Known limits). Without that binary the command is not run unattended at all | `TestSandboxConfinesACommand`, `TestSandboxBuildsAndTests`, `TestConnectorTurnHandleEndToEnd`, `TestTrustedCommandNeedsContainment`, `TestRunAsksWhenNothingContainsIt` |
| MCP path grows an inference dependency | `TestToolServerCannotReachTheModelProvider` fails if any tool package imports `internal/localapi` or `internal/chatgptplan` |
| Plan access/refresh/ID token leaks into Codex, argv, logs or tool output | Both Codex launch paths use the loopback proxy. The child environment is allowlisted and adds only `CWL_PLAN_LOCAL_TOKEN`. Native shell configuration excludes it. HTTP errors forward bounded machine fields and omit upstream error messages. `TestCodexEnvCarriesOnlyLoopbackToken`, `TestProxyPreservesRefusalsAndRejectsExpiredCatalog` |
| Plan proxy is reachable from a browser page or another machine | binds loopback only; every `/v1/*` request needs the constant-time loopback bearer; the ChatGPT grant is never accepted as a bearer |
| Expired catalog authorizes an unknown or withdrawn model | The cache is bound to the active grant for five minutes. An expired catalog must refresh successfully. A rotated grant fetches its own catalog before retry. The upstream still enforces entitlement for each request. |
| Plan refresh races two processes and loses the rotated refresh token | refresh runs under `config.Lock` at `plan/plan.lock`; the rotated record is saved atomically before use |
| Plan logout leaves a usable refresh token | revocation uses the discovery `revocation_endpoint`; local credentials are cleared even when remote revocation is unconfirmed, and the warning says so |
| Identity-only login is mistaken for plan entitlement | `chatgpt.tokens.use.direct` is required; without it `plan_enabled=false` and every inference path refuses |
| System browser launcher exposes an ID token in argv | The CLI omits the optional `id_token_hint` from the authorization URL it passes to the system opener. Returning sign-in still binds the saved client and verified subject. |
| Tunnel runtime key appears in `ps`, logs or the vault listing | `key set` reads stdin, `key status` prints only the source, the official client receives `env:CONTROL_PLANE_API_KEY`, and an explicit env var still wins (`TestTunnelKeyVaultRoundTrip`, `TestTunnelKeyEnvironmentWins`) |

## Known limits

- Containment is the operator's own Codex sandbox, not cwl's. `proc.Sandbox`
  probes `mxc` first with a private permission profile written to a temp
  directory that becomes the child's `CODEX_HOME` (inline `-c permissions…`
  shapes are rejected by Codex 0.173), then falls back to the legacy
  `unelevated` restricted token. The probe
  measures both halves: a write inside the workspace must succeed, a write
  outside it must fail, and a read of a sentinel in a denied directory must be
  refused before `ReadIsolated` is reported true. On this host the MXC backend
  passes both probes; the legacy backend denies writes, network and children but
  still reads operator files. The consent rule follows the measurement, not the
  trust: a trusted root runs a contained command unattended, and an uncontained
  one still needs a human (`Trusted && (!command || Contained)` in
  `mcpserver.confirm`, the same predicate in `workspace.Run`). No binary, or a
  sandbox that does not start here, means no containment and no unattended
  command — fail closed.
- The `elevated` Windows backend is not used: it needs administrator rights and
  `codex sandbox` refuses it here with `requires effective ':root' read access`.
  Read isolation is therefore whatever the `mxc` probe measured, never an
  assumption; if MXC is unavailable the row reports reads as unconfined and the
  `isolationGate` refuses unattended exec.
- Without containment the command runs with the operator's own rights but with a
  redirected home: `HOME`/`USERPROFILE` point at `<root>\.cwl-home`, so an
  uncontained command is not handed the real profile. The Windows job object
  still bounds its lifetime and membership (`KILL_ON_JOB_CLOSE`,
  `TerminateJobObject`).
- The confirmation is enforceable, not advisory: an elicitation-capable host
  answers an MCP `inputRequests` bound to the operation's arguments, and every
  other host is answered on this machine's console by a human (`y <id>`). A host
  that can do neither runs nothing. The launch flag stays the first gate.
- Anyone with a shell as the same user can type `y <id>` on that console or read
  the bearer token from the private state dir; the approval UI does not defend
  against a compromised operator account.
- The connector bearer is static per install (`$CWL_HOME/mcp-token`), by design:
  a ChatGPT connector's `Authorization` header is set when the operator installs
  it, and no prompt text can rewrite it. It therefore authenticates only "this
  machine", never a turn: every call must also carry the live `turn` handle, and
  that handle exists only in one turn's prompt. Anyone who can read the file can
  call tools with a handle they also have; the handle dies with its turn.
- The MCP bearer token is static per install (`$CWL_HOME/mcp-token`); rotation
  means replacing that file and restarting.
- On Windows the token file's protection is the profile directory's DACL; another
  process running as the same user can read it. `cwl doctor` therefore reports
  the ACL, not a synthesized `0666`.
- `tunnel-client` and any proxy are outside this model: they see plaintext MCP
  traffic on loopback and hold the control-plane key.
- Race verification needs a C toolchain; the fuzz corpus is short-run, not a proof.
- The dashboard is protected by a cookie, not by an OS boundary: a process
  running as the same user on this machine can read the browser profile or the
  console and act as the operator. It defends against other origins, DNS
  rebinding, CSRF and framing — not against a compromised account.
- The dashboard's approval channel needs no console, which is what makes a
  double-click launch possible; it is exactly as strong as the browser session
  holding it.
- Off Windows the keystore backend is a `0600` file (`file`), not an OS
  keystore; the diagnostics page reports the active backend so the difference is
  never implied away.
## Gateway Windows workspace consent

The local Dashboard session, host and origin checks, and CSRF authorize
changes to the Gateway's execution mode. The plugin bearer carries no
policy-changing capability. Each tool resolves a live turn and an admitted
workspace. A key bound to a revoked Dashboard workspace cannot regain access
after that path is admitted again. Changing the mode cancels the affected
turns. The Gateway retains only bounded tool names and outcome labels in its
live activity panel.

Full Autonomous grants file mutations through the workspace jail and commands
through Windows AppContainer only, subject to the root's launch capabilities.
Commands run from a bounded disposable snapshot with a restricted environment
and a Job Object. The OS can expose its low-privilege system files. Gateway
credentials remain in private storage and the shell receives no runtime key.
Build and test share the turn's mutation guard, with an identical command
eligible to run again after a successful source edit. The ChatGPT app still
applies its own authorization controls.

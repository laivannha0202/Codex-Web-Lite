# Compatibility matrix — MCP runtime + local Codex model provider

Environment: Windows 10.0.26100 amd64, Go 1.27.4 (module `go 1.25.0`),
`github.com/modelcontextprotocol/go-sdk` v1.8.0. Upstream docs read 2026-11-27:
`developers.openai.com/api/docs/guides/secure-mcp-tunnels`,
`developers.openai.com/api/docs/guides/custom-mcp-server`,
`help.openai.com/en/articles/12584461`, `github.com/openai/tunnel-client`
(`393bbd7`).

`PASS` = verified by a run in this session. `BLOCKED` = needs an account,
identity or platform not available here. `NOT SUPPORTED` = deliberately absent.

## A. Local, verified here

| Capability | Evidence | Status |
|---|---|---|
| MCP over stdio | `cwl mcp`; `TestToolListShape`, `TestProbeProvesTheEngine` drive real MCP sessions | PASS |
| MCP over Streamable HTTP | `TestHTTPListenerRequiresTokenAndAnswersHealth`: real listener, 401 without token, `/healthz` body, SDK client `initialize` + tool listing | PASS (local) |
| 19 tools | 14 read-only + 5 side effects; probe prints name, kind, `readOnlyHint` | PASS |
| Resources / prompts | `cwl://workspace/summary`, template `cwl://file{/path*}`, 3 prompts (`TestPromptsAndResources`) | PASS |
| Per-action approval | Elicitation-capable client: MRTR `inputRequests` with `requestState` bound to the arguments; decline or mismatched state ⇒ refusal (`TestWriteToolsRespectPolicy`, `TestElicitationCapableClientIsStillAsked`, `TestStaleAnswerStateIsRefused`). Client without the capability (ChatGPT Web): local console approval, a human types `y <id>` (`TestLocalOperatorApprovesWrite`, `TestLocalOperatorDeniesWrite`, `TestTunnelShapedClientWithoutElicitation`). No console, timeout or cancellation ⇒ refusal and no file (`TestNonInteractiveRuntimeFailsClosed`, `TestLocalApprovalTimesOut`, `TestCancelWhilePendingWithdraws`) | PASS |
| Launch policy gate | `--allow-write` / `--allow-exec` refuse before any confirmation is even asked (`TestWriteToolsRespectPolicy`) | PASS |
| Path jail | `os.Root`: `..`, absolute, symlink escape, hard link, credential names (`TestResolveRefusesEscape`, `TestRefusesSymlinkEscape`, `TestRefusesHardLinkedFile`, `TestRefusesCredentialLikePaths`) | PASS |
| Patch safety | `git apply --check` first; nothing written when it fails (`TestApplyPatchFailsClosed`); diff paths checked for credentials before git runs | PASS |
| Bounded execution | 110 s default / 115 s cap, 64 KiB head+tail output, process tree killed on timeout (`TestRunKillsTreeOnTimeout`) | PASS |
| Child environment | allowlist; no `CWL_*`, provider keys or proxy credentials reach a command (`TestChildEnvDropsStateAndTokens`) | PASS |
| Session reporting | `session_status` reports the transport session id, or `in-process` when the transport has none (`TestSessionStatusNamesTransport`) | PASS |
| Streamable HTTP is stateless | No `Mcp-Session-Id` issued or required; `server/discover` and `tools/list` succeed as independent POSTs and a sessionless `tools/list` still returns all 19 tools (`TestStatelessTunnelDiscoverySequence`). Live through `tunnel-client dev proxy`: the stateful listener answered `-32022` for 2026-07-28 and code 0 "invalid during session initialization" for the legacy shape | PASS |
| `/healthz` | `{ok, server, version, health:{listen, tunnel, detail, uptime_s}}`, no secret (`TestHTTPListenerRequiresTokenAndAnswersHealth`) | PASS |
| Bearer token lifecycle | 32 bytes from `crypto/rand`, private state dir, stable across runs (`TestLoadOrCreateTokenIsPrivateAndStable`) | PASS |
| Tunnel argv is secret-free | `env:CONTROL_PLANE_API_KEY`, `Authorization: file:<tmp>`, `--mcp.oauth-discovery=disabled`, no key/token in argv, `RedactEnv` scrubs (`TestBuildKeepsSecretsOutOfArgv`) | PASS |
| Tunnel loopback constraint | non-loopback `--mcp.server-url` refused (`TestBuildRefusesPublicLocalURL`) | PASS |
| Supervisor restart + shutdown | fake client serves health, exits, restart observed, token file deleted at exit (`TestSupervisorRestarts`) | PASS |
| Health / readiness / poll split | `/healthz` liveness, `/readyz` daemon-up, `commands_poll_last_successful_timestamp_seconds` a real control-plane poll; `ready` needs all three (`TestCheckUsesHealthEndpoints`). Measured against the real client: `/readyz` answers 200 with an invalid key, so the metric is the only honest readiness signal | PASS |
| Tunnel argv matches the real client | `tunnel-client` v0.0.21 `run --help` lists every flag `internal/tunnel.Build` emits; release zip SHA-256 matches `SHA256SUMS.txt` | PASS (offline, this host) |
| `cwl doctor` pass/warn truthfulness | unset `CWL_TUNNEL_ID` / `CONTROL_PLANE_API_KEY` report `warn` (`TestDoctorReportsUnsetTunnelIdentity`) | PASS |
| `cwl tunnel --doctor` surfaces the client's report | client writes to stdout; one-shot capture, redacted, non-zero exit propagated (`TestDoctorReportsStdoutAndExitStatus`) | PASS |
| Tunnel supervisor, real client, invalid key | `cwl tunnel` read-only: cwl `/healthz` 200, client `/healthz` 200, `/readyz` 200, client reports `startup catalog failed` and no poll; cwl reports `starting`, never `ready` | PASS (fail-closed) |
| Doctor args | `--control-plane.tunnel-id`, `env:` key reference and `--mcp.server-url` so the client validates the MCP target (`TestDoctorArgsReferenceSecrets`) | PASS |
| `cwl doctor` | offline rows, exit 0 (`TestDoctorRunsOffline`) | PASS |
| MCP tool path holds no model client | `go list -deps` on `internal/{mcpserver,workspace,tunnel,proc}` contains neither `internal/localapi` nor `internal/chatgptplan`; no inference endpoint text in those packages (`TestMCPPathHasNoInferenceOrCredentials`, `TestToolServerCannotReachTheModelProvider`). `cmd/cwl` is the composition root and intentionally reaches both providers | PASS |
| Race detector | `go test -race ./internal/...` with mingw-w64 gcc | PASS |
| Fuzz | `FuzzPatchPaths` 1.7 M execs / 10 s, `FuzzReadFileWindow` 321 k execs / 10 s, no crashers | PASS |
| Remote compaction (`POST /v1/responses/compact`) | `TestCompactInstallsASummaryAsHistory`, `TestCompactWithoutASummaryFailsLoudly`: the installed history is the Web summary plus recent user messages; an empty summary is a 503, never a silent success | PASS |
| Replayed compaction item | `TestCompactionItemIsTextForTheConversation`: an `ocx1:` summary is read back, an OpenAI-only blob is named as opaque | PASS |
| Attachments on a handoff turn | `TestImagesRideTheTurnOnlyWhenCarryable`: small inline PNG/JPEG/GIF/RIFF is carried, remote/oversized images and files are named, never silently dropped | PASS (text-only) |
| Cross-build | `CGO_ENABLED=0` linux/amd64, darwin/arm64, windows/arm64 | PASS |
| First-run setup | fresh `CWL_HOME`: wizard names the three missing pieces (workspace, connection, key); sample workspace `<CWL_HOME>\workspace` seeded so nothing personal is touched (`seedSampleWorkspace`) | PASS |
| Dashboard end-to-end (real browser) | Chromium: workspace create (unicode + space path), relative path refused, connection save/edit/delete guards (409 while running), key saved via DPAPI with the input cleared, start/stop/reconnect, log filters, diagnostics, dark/light, 390 px viewport without horizontal overflow | PASS |
| Approval round trip through the dashboard | `write_file` POSTed to `/mcp` with the bearer token, approved in the page ⇒ file content lands; denied ⇒ `declined by the operator`, no file; stale id ⇒ 409 (`TestEveryToolThroughRealSession`, `TestApprovedWriteLandsAndDeniedDoesNot`, browser run) | PASS |
| Every tool callable | table over all 19 tools through a real MCP session, including jail escape, policy-off and `approved:false` denials (`TestEveryToolThroughRealSession`), plus a stateless HTTP call (`TestTunnelShapedToolsCall`) | PASS |
| Dashboard guards | bad `Host` ⇒ 421, foreign `Origin`/missing `X-CWL-CSRF` ⇒ 403, `/api/*` without the session cookie ⇒ 401, traversal path ⇒ 404, 1 MiB body cap ⇒ connection reset above the limit | PASS |
| No credential on disk for the tunnel client | `env:CWL_MCP_AUTH` header reference; argv, `ps` and `%TEMP%` hold neither token nor key; canary key absent from `CWL_HOME`, logs, DOM, `localStorage` and process argv | PASS |
| No orphan after a crash | job object with `KILL_ON_JOB_CLOSE` armed (`TestJobObjectKillsTreeWhenHandleCloses`); killing `cwl.exe` ends `tunnel-client` and frees `:8765`/`:8790` (measured) | PASS |

## B. Host side (not verifiable from this machine)

| Capability | Official statement | Status |
|---|---|---|
| Add the server in ChatGPT web (`chatgpt.com/plugins`) | Needs a public HTTPS MCP endpoint or a Secure MCP Tunnel | BLOCKED — needs an eligible account |
| Transport ChatGPT accepts | "SSE and streaming HTTP"; cwl serves Streamable HTTP at `/mcp` | BLOCKED — implementation ready, host call unverified |
| Local/stdio MCP from ChatGPT web | Not supported by OpenAI; the tunnel is the documented path | NOT SUPPORTED (upstream limit) |
| Connector configured once (fixed catalog + bearer) | The connector's `Authorization` header is fixed at install and a prompt cannot change it, so the server advertises one immutable catalog (`ToolCatalogVersion "1"`, 19 tools) behind one saved bearer | BLOCKED — host call unverified; implementation PASS locally (two independent stateless POSTs, same catalog, same bearer) |
| Turn identity as a tool argument | The per-turn secret arrives in the prompt text as `Handle: …` and is passed as `turn`; a call without it is refused, a foreign path is refused, and the handle dies on delivery | BLOCKED — depends on how a host relays prompt text; implementation PASS locally (`TestConnectorTurnHandleEndToEnd`, live loopback POSTs against the running provider) |
| Plan entitlement | Full MCP: Business/Enterprise/Edu; Pro/Plus: custom MCP with read/fetch; Free: not listed | BLOCKED — account-dependent |
| Write/command tools on Pro/Plus | Write tools are documented for Business/Enterprise | BLOCKED |
| Host shows the confirmation dialog | Depends on the host rendering MRTR `inputRequests` | BLOCKED — host behaviour |
| Progress notifications reach the host | Optional `progressToken` in the spec | BLOCKED — host does not document sending one |
| Real Secure MCP Tunnel | Needs a Platform org, a tunnel id and a runtime API key; the tunnel must be bound to the workspace | BLOCKED — the tunnel id exists, the runtime API key is not in this machine's vault; the supervisor path is proven with a fake client and with the real client driven by a placeholder key (401 on the control-plane poll, correctly reported as `starting`) |
| Public HTTPS alternative | Operator network setup; the submission requires a public HTTPS endpoint | BLOCKED |

Superseded detail: the official client is installed on this host
(`%LOCALAPPDATA%\Programs\tunnel-client\tunnel-client.exe`, v0.0.21) and every
flag `internal/tunnel` emits is accepted by it, including the
`env:CWL_MCP_AUTH` header reference (a logging stub server captured
`Authorization: Bearer <token>` from the client). The tunnel id is known; the
runtime API key is not in the vault, so a successful control-plane poll is still
unproven and is reported as `starting`, never as `ready`.

## B2. Codex model provider (this host)

| Capability | Evidence | Status |
|---|---|---|
| Detect real Codex CLI | `cwl install` prints the recorded native path, `codex-cli 0.172.0`; `Discover` skips cwl's own launcher so PATH order cannot cause recursion | PASS |
| Install nothing but our files | `cwl codex install` wrote only `$CODEX_HOME/cwl.config.toml` + `<CWL_HOME>/codex-catalog.json`; `config.toml`/`auth.json` byte-identical before/after | PASS |
| Remove is reversible and guarded | `cwl codex remove` deletes only a file carrying `Written by cwl`; a foreign profile is refused (`TestRemoveRefusesForeignProfile`) | PASS |
| Catalog parses in Codex | 21 required fields + `model_messages.instructions_template` (25 933 bytes) copied from `codex debug models --bundled`; the `cwl-auto` warning disappeared after adding the alias entry | PASS |
| Codex text turn through the handoff | `TestTextHandoffRoundTrip` over the real HTTP handler, plus a live `codex-cli 0.172.0` turn on this host ending with `exit=0` | PASS |
| Codex tool round trip | `TestToolCallBecomesAFunctionCall`: a `tool_call` becomes a native `function_call` item, and the next turn's prompt carries `[tool result from my machine]` | PASS (protocol) |
| 401 without/with wrong bearer | `TestEveryRouteNeedsTheProviderBearer`; dashboard Test button: `không bearer → 401 · có bearer → 200` | PASS |
| Token accounting honesty | `usage.input_tokens == 0` in every response (`TestTextHandoffRoundTrip`): cwl never measured any | PASS |
| Streaming over the real Codex WebSocket transport | Codex fell back to HTTPS automatically (`warning: Falling back from WebSockets to HTTPS`) because it was not offered, and the turn still worked | NOT SUPPORTED (HTTPS only, by design) |

## B3. ChatGPT Web handoff provider (PROVIDER-3, this session)

| Capability | Evidence | Status |
|---|---|---|
| Fixed catalog | `TestCatalogIsTheTwoWebRows`: `cwl-web`, `cwl-web-thinks`, backend `chatgpt-web` | PASS |
| Unknown model | `TestUnknownModelIsRefusedWithTheList`: 400 naming a usable slug | PASS |
| One turn = one task | `TestTextHandoffRoundTrip`: claim carries the rendered prompt; push + finish completes the response | PASS |
| Tool round trip | `TestToolCallBecomesAFunctionCall` | PASS |
| Empty answer | `TestEmptyAnswerFailsLoudly`: 503 whose message Codex reports | PASS |
| Cancel | `TestCancelEndsTheTurn`: `/v1/responses/{id}/cancel` ends the wait | PASS |
| Stale answer | `TestPushAfterFinishIsRefused`: 409 | PASS |
| Answer contract | `TestParsePieceRejectsEmptyAndMultiCall` | PASS |
| No inference | `/healthz` reports `inference:"none"` (`TestHealthzReportsNoInference`) | PASS |
| Full Harness | `internal/harness/broker_test.go`: 19 tools under a capability, unknown/released capability refused, unadvertised tool refused, write refused until the operator answers, identical mutation refused | PASS (protocol) |
| Connector catalog (fixed) | `TestEveryToolThroughRealSession`, `internal/mcpserver` + `internal/app/conn_e2e_test.go`: one bearer and one tool list for the whole process (`ToolCatalogVersion = "1"`), so the ChatGPT connector is installed once; no per-turn header or token | PASS (offline + loopback) |
| Turn identity by argument | `TestTurnHandleAnswersOnlyItsOwnTurn` + `TestTwoTurnsNeverCross` (harness) and `TestConnectorTurnHandleEndToEnd` (provider wiring): the secret `turn` argument names the task, a call without it is refused, two concurrent turns never read, write or deliver across, and the handle binds nothing after delivery | PASS (offline + loopback) |
| Automatic dispatch (MCP Events) | `internal/events`: `initialize`/`server/discover` advertise `capabilities.events`; `events/subscribe` verifies a signed challenge; `task.ready` is delivered signed, filtered by workspace and deduped by event id; outbox survives restart | PASS (offline + local self-test) |
| Automatic end-to-end on this host | `.tmp/accept/driver.py` plays the ChatGPT side: verification → one signed `task.ready` for `D:\Code` → `task_context` → `task_deliver` → `codex-cli 0.172.0` printed `CWL_WEB_TEST_OK`, one task, `DELIVERED`. One Codex retry (`Reconnecting…`) still produced one task | PASS (one-time subscription is operator-side) |
| Automatic Web backend (browser) | prompt submission and answer scraping would need DOM automation and session reuse | `AUTOMATIC_WEB_BACKEND_BLOCKED` (refused by design) |
| Turn-owned tools | `TestTurnHandleAnswersOnlyItsOwnTurn` + `TestTwoTurnsNeverCross` (harness) and `TestConnectorTurnHandleEndToEnd` (provider wiring): the fixed catalog carries `task_context`/`task_deliver`, the `turn` argument resolves to that turn, deliver records the text into that task, the handle binds nothing after delivery, and two concurrent turns never read, write or deliver across | PASS |
| Automatic turn completion | `TestTaskDeliverCompletesTheCodexTurn`: `task_deliver` ends a live `/v1/responses` with exactly the delivered text; live smoke with Codex 0.172.0 + a simulated conversation wrote `auto.txt` and printed the answer, `exit=0`, no `cwl web push`/`finish` | PASS (submission still manual) |
| Live Codex turn through the handoff | `codex-cli 0.172.0`: `cwl codex launch exec` in `D:\Code\cwl-e2e` → task → `cwl web claim/push/finish` → `done.txt` written through the harness → `exit=0` | PASS (this host) |
| Dashboard three pages | Overview/settings/logs in Chromium: cards, policy radio, trusted root, launcher state, task table, logs; no console error | PASS (offline state) |
| One install, one command | `cwl install` → `where cwl`, `where codex`, `where codex-native` resolve in a fresh PowerShell 5.1 and a fresh `cmd.exe`; `cwl version`/`cwl help` exit `0`, an unknown subcommand exits `2`, `codex-native --version` prints `codex-cli 0.172.0`, `cwl install --check` reports 7/7 checks PASS after the installed exe was repaired | PASS (this host) |
| Retried Codex turn | `TestRetriedTurnReturnsTheRecordedAnswer` + `TestRegisterIsIdempotentPerTurn`: one turn id yields one task, and a delivered turn answers its retry with the recorded text instead of an empty completion | PASS |
| Start at login, tray icon | no scheduled task created by cwl, no tray process | NOT SUPPORTED |
| Delta turn continuity | `TestDeltaTurnCarriesPriorConversation`: the turn naming `previous_response_id` renders the conversation that response answered; an unknown id renders its own input (`TestStoreDropsAConversationItNeverAnswered`) | PASS |
| Unattended exec needs read isolation | `TestUnattendedExecNeedsReadIsolation`: `ExecRequiresIsolation` + `isolationGate` refuse on a host whose sandbox bounds writes only | PASS |
| MCP Events removed | `internal/events`, `cwl events`, `cwl connector` and the capability resolver are gone; no `capabilities.events` is advertised | REMOVED |
| Manager lifecycle | `cwl up --detach` → `/healthz` 200 → `cwl down` releases the port; `cwl status --json` reports backend/release/roots | PASS (smoke on this host) |
| Release store and rollback | `TestVersionStoreActivatesAndRollsBack`, `TestInstallAndVerifyLeavesCurrentOnAFailedCandidate`, `TestCollectKeepsCurrentAndPrevious`, `TestReconcileRestoresTheRunningCopy` | PASS |
| Dashboard window | `cwl ui` printed the loopback link and started; the page answered `401` without its one-time `?t=` token. WebView2 runtime `158.0.4370.45` is installed; a manual run of the window itself is left to the operator | PASS (link) / manual (window) |
| Remote compaction (`POST /v1/responses/compact`) | `TestCompactInstallsASummaryAsHistory`, `TestCompactWithoutASummaryFailsLoudly`: the installed history is the Web summary plus recent user messages; an empty summary is a 503, never a silent success | PASS |
| Replayed compaction item | `TestCompactionItemIsTextForTheConversation`: an `ocx1:` summary is read back, an OpenAI-only blob is named as opaque | PASS |
| Attachments on a handoff turn | `TestImagesRideTheTurnOnlyWhenCarryable`: small inline PNG/JPEG/GIF/RIFF is carried, remote/oversized images and files are named, never silently dropped | PASS (text-only) |
| Cross-build | `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build ./...` and `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...` both succeed after the `loopnet` split | PASS |

## B4. ChatGPT Plan provider — official SIWC route (PLAN-1, this session)

Environment addition: `codex-cli 0.173.0-alpha.4.1`, `go-oidc` v3.16.0, Windows
DPAPI vault. `PASS` below means a local test or an offline/mock run; a live
account row is never promoted to PASS.

| Capability | Evidence | Status |
|---|---|---|
| OAuth + PKCE + state/nonce | `internal/chatgptplan/signin_test.go`: wrong state, reused code, wrong nonce and missing `chatgpt.tokens.use.direct` are refused | PASS (local) |
| OIDC verification | `oidc_test.go`: `go-oidc` checks signature, issuer, audience, expiry, nonce, subject; forged and wrong-audience tokens refused | PASS (local) |
| Per-account encrypted grant | `store_test.go`: one vault record per account, metadata only in `accounts.json`, 0600/private state, no token in list/status output | PASS (local) |
| Refresh rotation under a lock | `TestEnsureGrantRefreshesBeforeExpiry`, `TestEnsureGrantRefreshIsSerialized`: rotated refresh token saved before use; concurrent refreshes serialized across processes | PASS (local) |
| Scope gate | `TestExchangeKeepsIdentityWithoutPlanScope`, `TestEnsureGrantRefusesDisabledPlan`, `TestEnsureGrantRefusesDowngradedRefresh`: identity-only login and a refresh that loses the scope are refused for inference | PASS (local) |
| Account model discovery | `TestModelsAndStream`: `visibility=list` only, duplicates removed, server order kept, empty list is an error | PASS (local) |
| Loopback Responses proxy | `proxy_test.go`: loopback-only, constant-time bearer, forced `store:false`/`stream:true`, `previous_response_id` refused, SSE flush, terminal `response.*`, one 401 refresh retry | PASS (local) |
| Revocation | `revoke_test.go`: discovery endpoint only, correct form, 5xx retry, local clear on unconfirmed remote revoke | PASS (local) |
| Codex profile + catalog | `codex_test.go`, `TestCatalogMergesBundledCapabilities`: account slugs merged with Codex's bundled capability rows, so `multi_agent_version`, tool mode and reasoning levels are real | PASS (offline) |
| Subagent discovery | real `codex -p cwl-plan debug prompt-input` carries `<multi_agent_role>` and `spawn_agent`; without `multi_agent_version` Codex exposes neither. `TestCodexConsumesPlanProxy` captures the plan request and finds `cwl_architect`, `cwl_developer`, `cwl_reviewer`, proving the standalone TOMLs are loaded | PASS (offline, real Codex) |
| Real Codex consumes the proxy | `CWL_CODEX_SMOKE=1 CWL_CODEX_BIN=<codex> go test ./internal/chatgptplan -run CodexConsumes`: `codex-cli 0.173.0-alpha.4.1` streamed a turn from a **labelled mock upstream** and printed `MOCK_PLAN_OK`; the catalog merged the bundled `gpt-6.2-sol` row (code-mode + responses-lite) and the same request advertises the three custom agents | PASS (mock upstream, not live plan) |
| Profile/catalog/agents install | `internal/cli/plan_install_test.go`: isolated `CWL_HOME`/`CODEX_HOME`, three standalone agent TOMLs, uninstall removes only cwl-marked files including the catalog, foreign profile refused | PASS (offline) |
| Token isolation from Codex (proxy route) | `TestCodexEnvCarriesOnlyLoopbackToken`: child env allowlist adds only `CWL_PLAN_LOCAL_TOKEN`; access/refresh/ID tokens absent. `cwl plan app-server` is the documented exception: only that child gets `ACCESS_TOKEN`, with token-shaped variables excluded from shell tools | PASS (local) |
| Boundary | `TestMCPPathHasNoInferenceOrCredentials`: tool packages cannot import `internal/chatgptplan` | PASS |
| Live OAuth consent | needs the operator's browser consent | BLOCKED — no account action taken |
| Live plan entitlement and `/models` | needs the operator's plan | BLOCKED |
| Live plan inference | no token on this host | BLOCKED |
| Live subagent run on a plan model | depends on live inference | BLOCKED |
| Dashboard plan page | CLI/proxy route only | NOT IMPLEMENTED |
| Tunnel runtime key in the vault | `cwl tunnel key set|status|forget`; stdin only, no echo, explicit `CONTROL_PLANE_API_KEY` wins (`TestTunnelKeyVaultRoundTrip`, `TestTunnelKeyEnvironmentWins`) | PASS (local); live poll BLOCKED |
| Live Secure MCP Tunnel readiness | needs a Platform org, tunnel id and runtime key | BLOCKED |

## C. Deliberately absent

| Not implemented | Why |
|---|---|
| Browser-driven Web backend (upstream `v6.2.1`) | Its adapter drives Chromium with the operator's signed-in profile (`chromium.launchPersistentContext`, CDP `Network.getResponseBody`) or calls `chatgpt.com/backend-api/codex` with Codex's bearer. Both are browser automation / credential reuse / model endpoints, refused by `AGENTS.md`; see `docs/MIGRATION-UPSTREAM.md` §0 |
| Local inference inside the MCP binary | ChatGPT is the model there; the provider is a separate endpoint package (`internal/localapi`) that `cmd/cwl`'s tool packages cannot import (`TestToolServerCannotReachTheModelProvider`) |
| Hosted inference on the Web-handoff path | That path calls no model endpoint; the reasoning happens in the operator's own ChatGPT Web conversation, and nothing is substituted when that conversation is absent. The separate opt-in plan route is the documented OAuth exception (§B4) |
| Codex binary patching / `auth.json` editing | The integration is one profile file plus a catalog; Codex does its own auth for its own providers |
| Tunnel protocol reimplementation | The official `tunnel-client` binary owns it; cwl only builds argv and supervises |
| Public inbound port | Loopback bind is enforced; external reachability is the tunnel's job |
| OAuth for the local listener | A static bearer token is simpler and sufficient behind the tunnel; `--mcp.oauth-discovery=disabled` |
| OS-level sandbox | Reused from the operator's Codex CLI: `codex sandbox -c windows.sandbox="unelevated"` (restricted token). Measured: workspace writes allowed, outside writes `Access is denied.`, network blocked, child processes contained, `go build`/`go test` pass with the cache inside the workspace. **Reads are not confined**: a contained command read `%USERPROFILE%\.codex\auth.json` and this install's state, so `cwl` reports `read_isolated: false` and emits no `deny_read`. Read isolation is **BLOCKED**: `elevated` needs admin and is unreachable from `codex sandbox` 0.172 here (every accepted `[permissions.*]` shape fails with `elevated Windows sandbox requires effective ':root' read access`). Without Codex, commands are never unattended (see `docs/SECURITY.md`) |

## D. Platform

| Platform | Build | Runtime |
|---|---|---|
| Windows amd64 | PASS | PASS (probe, HTTP smoke, race, real Codex turn) |
| Linux amd64 | PASS cross-build (cgo off) | BLOCKED — no runner |
| macOS arm64 | PASS cross-build (cgo off) | BLOCKED — no runner |

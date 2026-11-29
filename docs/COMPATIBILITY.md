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
| No inference in the binary | `go list -deps ./cmd/cwl` contains no `internal/{auth,session,rpc,codex}`; no inference endpoint text in the product packages (`TestProductPathHasNoInferenceOrCredentials`) | PASS |
| Race detector | `go test -race ./internal/...` with mingw-w64 gcc | PASS |
| Fuzz | `FuzzPatchPaths` 1.7 M execs / 10 s, `FuzzReadFileWindow` 321 k execs / 10 s, no crashers | PASS |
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
| Detect real Codex CLI | `cwl codex status` finds `OpenAI.Codex_26.1120.6357.0` app package, `codex-cli 0.171.0-alpha.13.2` via `CWL_CODEX_BIN`/WindowsApps glob | PASS |
| Install nothing but our files | `cwl codex install` wrote only `$CODEX_HOME/cwl.config.toml` + `<CWL_HOME>/codex-catalog.json`; `config.toml`/`auth.json` byte-identical before/after | PASS |
| Remove is reversible and guarded | `cwl codex remove` deletes only a file carrying `Written by cwl`; a foreign profile is refused (`TestRemoveRefusesForeignProfile`) | PASS |
| Catalog parses in Codex | 21 required fields + `model_messages.instructions_template` (25 933 bytes) copied from `codex debug models --bundled`; the `cwl-auto` warning disappeared after adding the alias entry | PASS |
| Codex text turn end-to-end | `codex -p cwl exec 'say hi'` → provider → backend → `response.completed`, Codex prints `tokens used 220` | PASS on the earlier local-backend build; not re-run on the plan-usage build (no signed-in account) |
| Codex tool round trip | Codex emitted `exec_command`, the provider returned it as `function_call`, Codex ran PowerShell | same |
| 401 without/with wrong bearer | `TestNoAccountIsAnHonestRefusal` plus the dashboard Test button, observed: `không bearer → 401 · có bearer → 200` | PASS |
| Statelessness | `store:true` → 400 (`TestStoreTrueRefused`) | PASS |
| Streaming over the real Codex WebSocket transport | Codex fell back to HTTPS automatically (`warning: Falling back from WebSockets to HTTPS`) because it was not offered, and the turn still worked | NOT SUPPORTED (HTTPS only, by design) |

## B3. ChatGPT plan-usage provider (PROVIDER-2, this session)

| Capability | Evidence | Status |
|---|---|---|
| OAuth authorization request | `TestLoginCompletesTheDocumentedFlow`: `client_id=dynamic_agent_client`, `agent_name_hint`, `ext_agent_host_id` (stable UUID, minted once into the keystore), `redirect_uri=http://127.0.0.1:<port>/auth/callback`, scope `openid profile email offline_access resource.invoke chatgpt.tokens.use.direct`, `resource`, `state`, `nonce`, PKCE `S256` | PASS (against the fixture) |
| State check | `TestLoginRejectsAForeignState`: mismatched `state` refuses, nothing stored | PASS |
| Code exchange + ID-token verification | `TestLoginCompletesTheDocumentedFlow`: form grant, RS256 signature checked against the JWKS endpoint, issuer, audience, expiry and nonce | PASS |
| Issued client ID | `client_id=dynamic_agent_client` is only the registration entrypoint: the callback must carry an issued ID, which is stored and never `dynamic_agent_client`; a callback naming a different client is refused (`TestCallbackNamingAnotherClientIsRefused`) | PASS |
| Returning sign-in | `TestReturningSignInReusesTheRegistration`: the stored issued ID is sent with `id_token_hint`/`login_hint` and no `agent_name_hint`; a callback that omits the client ID keeps the stored one | PASS |
| Activation scope gate | `TestLoginRequiresTheActivationScope`: a grant without `chatgpt.tokens.use.direct` is refused and nothing is stored | PASS |
| Model list | `TestModelsListIsTheAccountsOwn`: `GET /v1/models` with the account token, only `visibility: list`, server order kept, hidden models dropped | PASS |
| Responses relay | `TestResponsesAreForwardedVerbatim`: the account's SSE reaches Codex with its event names, ids, order and usage; unknown request fields are forwarded, not dropped | PASS |
| Model identity | explicit slug forwarded verbatim (`TestBufferedPathPassesTheAnswerThrough`); unknown slug ⇒ 400, nothing sent (`TestUnknownModelIsRefusedNotSubstituted`) | PASS |
| Upstream status fidelity | `TestUpstreamRefusalKeepsItsStatus`: 429 stays 429 | PASS |
| Logged-out honesty | `TestNoAccountIsAnHonestRefusal`: `/v1/models` 200 with an empty list plus the reason; `/v1/responses` 400; nothing reaches the account | PASS |
| Refresh | `TestRefreshReplacesTheRecord`: an expired credential is refreshed and the rotating record persists | PASS |
| Catalog file | `TestCatalogJSONHasEveryFieldCodexRequires`, `TestNoInventedContextWindow` | PASS |
| `cwl-auto` in `/v1/models` | listed beside the real slugs so Codex does not warn about the pinned default | PASS |
| Dashboard login/logout | real browser: Provider tab shows the account and plan, login opens the browser and reports progress, logout guarded by a confirm; 390 px layout has no horizontal overflow | PASS (offline state) |
| Live sign-in against `auth.openai.com` | `GET /api/accounts/authorize` with the documented parameters returns `400 invalid_authorize_client` — "Check that client_id and redirect_uri match your app's registration" — for `http://127.0.0.1:{1455,54321}/{auth/,}callback` | BLOCKED — needs an eligible/pre-registered client; the code follows the documented flow |
| Live plan inference | requires the sign-in above | BLOCKED |
| Account turn end to end in Codex | requires the sign-in above | BLOCKED |

## C. Deliberately absent

| Not implemented | Why |
|---|---|
| Local inference inside the MCP binary | ChatGPT is the model there; the provider is a separate endpoint package (`internal/localapi`) that `cmd/cwl`'s tool packages cannot import (`TestToolServerCannotReachTheModelProvider`) |
| Hosted inference fallback | The provider calls one documented endpoint with the account's own token; no second model, no account rotation, no fallback when the account's list lacks a slug |
| Codex binary patching / `auth.json` editing | The integration is one profile file plus a catalog; Codex does its own auth for its own providers |
| Tunnel protocol reimplementation | The official `tunnel-client` binary owns it; cwl only builds argv and supervises |
| Public inbound port | Loopback bind is enforced; external reachability is the tunnel's job |
| OAuth for the local listener | A static bearer token is simpler and sufficient behind the tunnel; `--mcp.oauth-discovery=disabled` |
| OS-level sandbox | Out of scope; an approved command runs as the operator |

## D. Platform

| Platform | Build | Runtime |
|---|---|---|
| Windows amd64 | PASS | PASS (probe, HTTP smoke, race, real Codex turn) |
| Linux amd64 | PASS cross-build (cgo off) | BLOCKED — no runner |
| macOS arm64 | PASS cross-build (cgo off) | BLOCKED — no runner |

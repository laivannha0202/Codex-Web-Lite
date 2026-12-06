# Codex Web Lite — implementation specification

The standalone GPT Web Gateway has a [V6 parity specification](docs/V5-MASTER.md)
and a [V9 Windows setup guide](docs/V5-USER-GUIDE.md#open-project). Its Go binary serves
loopback API and Web Admin independently of the three CWL paths below. The
default Web route opens ChatGPT in a dedicated Edge profile and reports
`AUTOMATIC_WEB_BACKEND_BLOCKED`. Open Project scopes the manual Web handoff
and Workspace Harness to the exact selected directory. In V9, that explicit
project launch defaults to Full Autonomous, honors saved restrictions, and
keeps execution confined to AppContainer. This default does not apply to
`cwl` or enable inference. The existing standalone Plan adapter requires `-provider plan`
and stores its grant through `internal/chatgptplan`.

Version: 10.0 MCP tool server + Web handoff + ChatGPT Plan (SIWC) | 2026-12-03 |

The V10 release candidate hardens the Plan proxy and adds a Plan setup command.
[The architecture](docs/ARCHITECTURE.md) describes the native Codex and
blocked Web Direct routes. [The acceptance report](docs/ACCEPTANCE-REPORT.md)
records what the local build and fixtures verify.
Supersedes 7.0: adds the documented **Sign in with ChatGPT** plan route as a
third, opt-in path. That path is the only one allowed to hold an OAuth grant and
call a model endpoint; it is isolated in `internal/chatgptplan` and reached by
Codex only through a loopback proxy. The MCP tool server remains inference-free,
and the manual Web handoff is unchanged. No API key, cookie, browser automation,
account rotation, quota evasion or silent model/billing fallback is introduced.

## 1. Objective (authoritative)

Three paths, deliberately separate:

1. **Tool server (4.0, unchanged).** ChatGPT is the reasoning side; `cwl` only
   exposes tools over MCP. This path contains no model client and no API key.
2. **Web handoff provider (opt-in, unchanged).** `cwl` serves Codex CLI/Desktop
   as a Responses endpoint on loopback. Every turn becomes one task: cwl renders
   the turn as a paste-ready prompt, the operator sends it in their own ChatGPT
   Web conversation, and the reply is pushed back into the same task. cwl holds
   no inference client, makes no outbound model request, and reads no cookie,
   session or token. Codex keeps its own harness (tools, sandbox, approvals) and
   executes every tool itself.
3. **ChatGPT Plan provider (opt-in, new).** `cwl plan` performs the official SIWC
   OAuth + PKCE flow, discovers the account's own visible models, and serves a
   loopback Responses endpoint that Codex CLI/Desktop selects. Codex keeps its
   native harness, sandbox, approvals and subagents; the plan access token stays
   inside `cwl`, and Codex receives only a loopback bearer. `cwl` does not choose
   a model, rotate accounts, or fall back to an API key, another account or a
   paid API when the grant, scope or quota is insufficient.

- MCP is the exclusive AI-to-tool protocol; the MCP binary contains no model
  client, no inference request, no API key, no provider fallback.
- The provider calls no hosted API at all. Submission to chatgpt.com by driving
  a browser (DOM automation, session reuse, output scraping) is refused and
  reported as `AUTOMATIC_WEB_BACKEND_BLOCKED`. It never reads a browser session
  or cookie, never extracts Codex credentials, never rotates accounts and never
  substitutes another model.
- No automatic dispatch exists. MCP Events was removed with `internal/events`:
  the server advertises no `events` capability, no Work chat subscribes, and
  `cwl events`/`cwl connector` are gone. The Web route is the handoff the
  operator pastes into their own conversation — with the harness on, that
  conversation calls `task_context`/`task_deliver` and finishes the turn itself;
  otherwise `cwl web claim|push|finish` is the labelled fallback. A turn nobody
  claims fails fast instead of hanging.
- `cwl` serves MCP over stdio (local clients, offline checks) and Streamable HTTP
  for ChatGPT web, reached through the operator's public HTTPS endpoint or the
  official OpenAI Secure MCP Tunnel. `cwl` never opens a public interface.
- Every side effect (file write, patch, command) needs both a launch flag and a
  per-call confirmation from the user in the host.
- Full Go source. Third-party modules are the official
  `github.com/modelcontextprotocol/go-sdk`, `github.com/coreos/go-oidc/v3` for
  ID-token verification, and their pinned transitive modules. Windows first;
  Linux/macOS build from the same tree.

If a task would require a model call in the MCP path it is out of scope, not
reimplemented. A ChatGPT subscription can be used as a model backend **only**
through (a) the manual Web handoff above, or (b) the documented SIWC plan route
in §3c. Consumer-web automation, cookie/session extraction and private endpoints
remain forbidden by §9.

The reference project (`miuuyy/codex-chatgpt-web`, MIT, 6.2.0) reaches ChatGPT
Web through an Electron browser worker that types into the web UI. That
mechanism is deliberately not ported; see `docs/UPSTREAM.md` for the parity
ledger.

## 2. Commands

| Command | What it is |
|---|---|
| `cwl mcp` | MCP server. `--transport stdio` (default) or `http` (loopback + bearer token). `--allow-write`, `--allow-exec` open the side-effect tools. |
| `cwl mcp-probe` | Offline conformance check: real in-memory MCP session, lists tools with `readOnlyHint`, optionally invokes one. No network, no account. |
| `cwl tunnel` | Serves the loopback endpoint and supervises the official `tunnel-client` (discovery, `doctor`, health/ready, restart backoff, graceful shutdown, secret-free argv). `key set/status/forget` stores the runtime API key in the OS keystore; an explicit `CONTROL_PLANE_API_KEY` still wins. |
| `cwl doctor` | Offline prerequisite report: build, workspace, token file, tunnel client, tunnel identity, running listener. |
| `cwl provider` | Serves the loopback Responses endpoint (`127.0.0.1:8766/v1`) that Codex selects. No inference: each turn waits for a Web handoff. `status`/`models` report the endpoint and the two fixed slugs. |
| `cwl web` | The handoff driver: `tasks`, `claim <id>`, `push <id> --text/--file/--json`, `finish`, `cancel`, and `harness acquire/invoke/pending/allow/deny/release`. With the Full Harness on, the conversation calls the tools itself over the provider's MCP endpoint (provider port + 1) and finishes the turn with `task_deliver`, so no push/finish is needed; `cwl web` remains the manual fallback. |
| `cwl plan` | Official SIWC plan route. `setup` checks Codex, requests OAuth consent when needed, installs the account profile and runs a short plan-backed smoke. `codex` and `app-server` launch native Codex through the loopback proxy. |
| `cwl install` / `cwl uninstall` | One-time per-user install: copies `cwl.exe` to `%LOCALAPPDATA%\Programs\CodexWebLite`, writes the `cwl` profile and catalog, creates `cwl`, `codex` and `codex-native` launchers, prepends its `bin` to PATH and broadcasts `WM_SETTINGCHANGE`. `--check` reports PASS/FAIL without changing anything; `uninstall [--all]` reverses it. |
| `cwl setup` | Dashboard on the first-run wizard. |
| `cwl codex install/remove/status/launch/diagnose/profile/restore` | Writes/removes one `cwl.config.toml` plus a generated catalog in `CODEX_HOME`; `launch [args…]` runs `codex -p cwl` in the current directory and forwards every argument and the exit code (`metaCommand` keeps `--version`/`help`/`login` untouched so Codex does not reject `--profile`). Never edits `config.toml` except the marked marker, never reads `auth.json`, never patches a binary. |
| `cwl version`, `cwl help` | Build identity and the full surface. |

## 3. Architecture

```text
ChatGPT web (reasoning, tool choice, per-action confirmation)
        │  MCP Streamable HTTP · public HTTPS or OpenAI Secure MCP Tunnel
        ▼
  cwl tunnel ──supervises── official tunnel-client (external binary)
        │                        │ forwards to loopback /mcp with a bearer token
        ▼                        ▼
  cwl mcp --transport http  (127.0.0.1 only, token required, /healthz)
        │
        ├── internal/mcpserver  19 tools · resources · prompts · progress · MRTR approval
        ├── internal/workspace  os.Root jail · patch check · bounded exec · redaction
        ├── internal/tunnel     argv builder · supervisor · doctor
        └── internal/proc       process trees · bounded stderr · allowlisted child env
```

`cwl ui` starts both halves in one process. They share no state beyond settings
and the DPAPI keystore, and `cmd/cwl` may not import the provider package.

## 3b. Provider contract

```text
Codex CLI/Desktop (own harness: tools, sandbox, approvals)
        │  Responses API · loopback only · own bearer (CWL_LOCAL_TOKEN)
        ▼
  cwl provider ── internal/localapi ──► task board ──► operator's own chat
        │                                   ▲            (paste prompt)
        │                                   └── /control/push (answer)
        ├── catalog  two fixed rows: cwl-web, cwl-web-thinks
        ├── board    ClaimTTL 10m · TaskTTL 40m · answer cap 1 MiB
        ├── token    provider bearer in DPAPI, constant-time, 401 without it
        └── harness  internal/harness: native MCP tools for the Web turn
```

- **The catalog is fixed and truthful**: two slugs, one backend
  (`chatgpt-web`), `inference: "none"` in `/healthz`, token counts reported as 0
  because cwl never measured them.
- **The prompt is a rendering, not a forward.** Instructions, transcript and
  tool results are formatted for a human to paste; image bytes are named, never
  copied. A turn with no text is refused, not answered by a stub.
- **The answer comes back once.** Text streams to Codex as it is pushed; a
  `tool_call` becomes a native `function_call` item that Codex executes itself,
  and the next turn carries that result back into the prompt. A task that
  already ended refuses later pushes, so a stale answer cannot replay.
- **Failure is honest**: nothing claimed within 10 minutes fails the turn naming
  `cwl web claim`; an empty finish fails it with a reason Codex reports;
  cancellation is honoured on both `/v1/responses/{id}/cancel` and the control
  plane.
- **Full Harness (opt-in)**: `internal/harness` gives the Web conversation the
  same 19 native tools a local client gets, in one workspace, under the operator's
  write/exec policy. Every write and command still waits for the operator's
  `/harness/approval` answer, a mutation with identical arguments runs once per
  capability, and capability expiry or release stops access.

Rules: the only secret `cwl` owns is the MCP bearer token (`$CWL_HOME/mcp-token`,
private dir, or `CWL_MCP_TOKEN`). Tunnel identity (`CWL_TUNNEL_ID`,
`CONTROL_PLANE_API_KEY`) is read from the environment and passed to the child by
name: `env:` reference for the key, `file:` reference for the bearer token, so
neither appears in argv or logs.


- **A delta turn still carries its thread.** When Codex sends only the new
  message plus `previous_response_id`, cwl renders the conversation it answered
  with in front of it (`internal/localapi/store.go`: in-memory, 64 threads, 400
  items, 8 MiB). An unknown id means no context, never an error, because a
  backend that does no inference cannot invent turns it never saw.
- **The manager is the default entry point.** `cwl up` verifies the configured
  backend (`internal/backend`), starts the provider and supervises it; `cwl
  down` stops it through the control bearer; `cwl status` reports endpoint,
  backend verdict, release and roots. `cwl install` stores a verified release
  (`<CWL_HOME>/dist`, current + previous) and `cwl rollback` returns to the
  previous one after the same launch proof. One backend ships (`chatgpt-web`);
  an unverifiable backend refuses to start rather than falling back to another
  provider.

## 3c. ChatGPT Plan contract

```text
Codex CLI/Desktop (native harness, sandbox, approvals, subagents)
        │  Responses API · loopback only · CWL_PLAN_LOCAL_TOKEN
        ▼
  cwl plan serve / cwl plan codex ── internal/chatgptplan.Proxy
        │        /v1/models (account catalog, 5 min cache)
        │        /v1/responses (store=false, stream=true, no previous_response_id)
        ▼
  api.openai.com/v1 with the account's own OAuth access token
        ▲
        └── internal/chatgptplan: PKCE, OIDC, refresh, revoke, per-account store
            internal/secret: DPAPI on Windows, private file on other systems
```

- **Official only.** Authorization, token, model and Responses endpoints are the
  documented SIWC endpoints. Dynamic registration, PKCE, state and nonce are
  generated per attempt; the loopback callback is single-use and bounded. ID
  tokens are verified by `go-oidc` against JWKS, issuer, audience (the issued
  client ID), expiry, nonce and subject. A raw JWT decode is never accepted.
- **Scope gate.** Inference requires `chatgpt.tokens.use.direct`. An
  identity-only login is retained as a valid account with `plan_enabled=false`,
  and every inference path refuses it until the operator reauthorizes.
- **Token custody.** The complete protected record is one encrypted keystore
  entry per account (`plan-account-<label>`); `accounts.json` contains only
  non-secret metadata. Access tokens last about an hour, refresh tokens rotate
  and last about 30 days. Refresh runs under a cross-process lock, saves the
  rotated record atomically before use, and retries one 401 once with the same
  request body. On the default `cwl plan codex`/`serve` route, Codex, its shell
  tools and subagents never receive the access, refresh or ID token; they receive
  only a 32+ character loopback bearer. `cwl plan app-server` uses the same
  proxy with stdio JSON-RPC. The native shell environment excludes the
  loopback bearer.
- **Catalog honesty.** `/v1/models` is the account's list, filtered to
  `visibility=list` and kept in server order. The Codex catalog is generated
  from those slugs and merged with Codex's own bundled capability rows, so
  `multi_agent_version`, tool mode and reasoning levels are not invented. A
  model missing from the bundled catalog gets conservative defaults with the
  native harness enabled.
- **Responses contract.** `store` and `stream` are forced to `false` and `true`;
  `previous_response_id` is refused because this route sends the full input.
  Only `response.completed` is success. `response.failed`,
  `response.incomplete` and `error` are terminal failures. A usage-limit error
  that arrives after streaming starts is surfaced, never retried against another
  model or account.
- **Revocation.** `cwl plan logout` uses the `revocation_endpoint` from OIDC
  discovery, retries transient 5xx/transport failures, and clears the local
  record even when remote revocation cannot be confirmed; the warning says so.
- **Tunnel key.** The Secure MCP Tunnel runtime API key is a separate credential
  in the same keystore (`tunnel-api-key`), read from stdin by
  `cwl tunnel key set`, and passed to the official client as
  `env:CONTROL_PLANE_API_KEY`; it never appears in argv or logs.

## 4. Tool surface

Read-only (14): `list_files`, `read_file`, `search_files`, `glob_files`,
`inspect_symbols`, `workspace_status`, `git_status`, `git_diff`, `inspect_patch`,
`read_agents_instructions`, `discover_skills`, `session_status`,
`context_summary`, `cancel_operation`.

Side effects (5): `apply_patch`, `write_file`, `run_command`, `run_build`,
`run_tests` — each needs `--allow-write`/`--allow-exec` **and** a per-call
confirmation.

Resources: `cwl://workspace/summary`, template `cwl://file{/path*}`.
Prompts: `review_workspace`, `fix_failing_tests`, `commit_summary`.

## 5. Approval contract

Two channels, chosen by what the caller declares it supports. Both need a human;
neither can be satisfied by the model.

1. **Native (client advertises form elicitation).** SEP-2322 multi round-trip:
   the call returns an *input required* result carrying an `approve` elicitation
   (boolean, default false) and a `requestState` digest of the operation's
   arguments. Accept retries the same call with the answer. A missing or
   different `requestState` (an answer meant for other arguments) is refused, as
   is a decline.
2. **Local operator (no elicitation capability — the ChatGPT Web case).** The
   request is printed on this machine's console (`CONIN$`/`CONOUT$` on Windows,
   `/dev/tty` elsewhere) with the tool, risk class, workspace, exact path or
   command line and the proposed content or diff. The operation runs only when a
   human types `y <id>` there; `n <id>` denies. Ids are 12 hex characters,
   single-use, withdrawn when the call ends, and expire after 100 s — below the
   tunnel's request deadline.
3. Everything else — no console (non-interactive runtime), no answer, timeout,
   cancellation, transport error — means **no side effect runs**. Fail closed,
   always.

No MCP tool exposes a decision, so the model cannot approve its own request.
Server-initiated elicitation is never used: protocol 2026-07-28 forbids it while
serving a request.

## 6. Filesystem and process boundary

- `os.Root` handle: handle-relative opens, so symlink, junction and rename races
  cannot escape the root.
- Credential-shaped paths are refused outright (`.git`, `.ssh`, `.aws`, `.gnupg`,
  `.env*`, `.netrc`, `.pgpass`, `.git-credentials`, keys, `mcp-token`,
  `state.json`, …), with no override.
- Hard links (link count > 1) refused; reads capped at 1 MiB, UTF-8 only.
- Writes go through a temp file inside the root and an atomic rename.
- Patches must pass `git apply --check` first; `git` runs with `core.hooksPath`
  and `core.fsmonitor` disabled and no terminal prompts.
- Commands: 110 s default / 115 s cap (under the tunnel's 120 s deadline), 64 KiB
  bounded output, process tree killed on timeout or cancel, child environment
  from an allowlist (no `CWL_*`, no provider keys, no proxies).
- OS sandbox: the operator's Codex `sandbox` subcommand. `mxc` is probed first
  (inline `default_permissions="cwl"` profile: `:root` read, workspace and caches
  write, `CODEX_HOME` and this install's state denied) and its read refusal is
  measured, so `read_isolated` is `true` there; the legacy `unelevated`
  restricted token is the fallback and reports reads as unconfined. A host with
  neither never runs a command unattended.
- Unattended commands need read isolation, not just write containment:
  `Policy.ExecRequiresIsolation` and `mcpserver.isolationGate` refuse a trusted
  or remembered command on a host whose sandbox bounds writes only. Interactive
  approval stays the path there.

## 7. Security acceptance

| Requirement | Where |
|---|---|
| MCP tool path has no inference or credential code | `internal/mcpserver/boundary_test.go` (imports + strings + `go list -deps` on the four tool packages; `cmd/cwl` is the composition root) |
| Loopback-only listener, constant-time bearer | `internal/mcpserver/transport.go` + tests |
| Approval fails closed | `server_test.go` accept/decline/no-capability cases |
| Jail cannot be escaped | `workspace_test.go` symlink, hardlink, absolute path, credential names |
| Tunnel argv and logs carry no secret | `tunnel_test.go` |
| Token file removed when the run ends | `tunnel_test.go` |
| MCP packages cannot reach either model provider (`localapi` or `chatgptplan`) | `boundary_test.go` (`go list -deps` on four tool packages) |
| Plan OAuth, PKCE, OIDC, refresh rotation and scope gate | `internal/chatgptplan/auth_test.go`, `oidc_test.go`, `signin_test.go`, `store_test.go` |
| Plan proxy forces the documented transport, checks the account catalog, refreshes one 401 and rejects `previous_response_id` | `internal/chatgptplan/proxy_test.go`, `client_test.go` |
| Codex consumes the loopback plan profile and renders the streamed answer (mock upstream, real Codex) | `internal/chatgptplan/codex_smoke_test.go` (`CWL_CODEX_SMOKE=1`) |
| Plan catalog keeps native subagents by merging bundled capabilities | `internal/chatgptplan/codex_test.go` (`TestCatalogMergesBundledCapabilities`) |
| Tunnel key is stored in the OS keystore and never echoed | `internal/cli/tunnel_key_test.go` |
| Provider refuses unknown model, missing/wrong bearer, claims nothing it cannot do | `internal/localapi/provider_test.go` |
| Capability is the only tool gate; unadvertised tool, replayed mutation and unanswered write all refused | `internal/harness/broker_test.go` |
| Install touches only the profile; remove refuses foreign files | `internal/integration/integrate_test.go` |
| Command containment and read isolation, measured per host | `internal/proc/sandbox_test.go` (`TestSandboxConfinesACommand`, `TestSandboxBuildsAndTests`) |
| Delta turn continuity bounded and honest | `internal/localapi/store_test.go` (`TestDeltaTurnCarriesPriorConversation`, `TestStoreDropsAConversationItNeverAnswered`) |
| Unattended exec refused without read isolation | `internal/workspace/workspace_test.go` (`TestUnattendedExecNeedsReadIsolation`) |

## 8. Verification gates

`gofmt -l .` empty; `go mod tidy -diff` empty; `go mod verify`; `go vet ./...`;
`go test ./...`; `go test -race ./...` (needs a C toolchain); short fuzz on the
patch and read-window parsers; `CGO_ENABLED=0` cross-builds for linux/amd64 and
darwin/arm64; `cwl mcp-probe --invoke`; HTTP smoke (401, `/healthz`, real
`initialize`); dependency proof on `cmd/cwl`.

Plus the plan gates: `go test ./internal/chatgptplan` (OAuth/PKCE, OIDC,
refresh rotation, scope gate, model discovery, SSE terminal handling, proxy
auth/catalog/401 retry), the opt-in real-Codex smoke
(`CWL_CODEX_SMOKE=1 CWL_CODEX_BIN=<codex> go test ./internal/chatgptplan -run
CodexConsumes`), the offline profile/agent install test
(`internal/cli/plan_install_test.go`), and the vault key test
(`internal/cli/tunnel_key_test.go`). Live OAuth consent, live plan entitlement,
live `/models`, live inference and real tunnel readiness remain `BLOCKED`
without the operator's account.

Plus the provider gates: `internal/localapi/provider_test.go` (catalog, bearer,
unknown model, text round trip, tool round trip, empty answer, cancel, stale
push), `internal/harness/broker_test.go` (capability gate, unadvertised tool,
replayed mutation, operator-approved write), and one real `codex -p cwl exec`
turn with a handoff driven by `cwl web`, plus the manager gates:
`TestRegistryRefusesAnUnknownBackend`, `TestStartProviderRefusesAnUnverifiableBackend`,
`TestRunStopsWhenTheBackendCannotBeVerified`, the release-store tests
(`TestVersionStoreActivatesAndRollsBack`, `TestInstallAndVerifyLeavesCurrentOnAFailedCandidate`,
`TestCollectKeepsCurrentAndPrevious`, `TestReconcileRestoresTheRunningCopy`) and the
`cwl up --detach` → `cwl down` smoke on this host.
Browser-driven submission stays `AUTOMATIC_WEB_BACKEND_BLOCKED`, not attempted.

Live gates need the operator's account and are reported `BLOCKED`, never `PASS`:
ChatGPT adding the server, real tunnel, write confirmation in the host UI, a
real Codex turn on this host (needs the Codex binary on PATH), real SIWC OAuth
consent, live plan entitlement and `/models`, live plan inference, live subagent
runs on a plan model, and a live Secure MCP Tunnel control-plane poll.

## 9. Non-goals

Browser scraping, cookie or token extraction, private endpoints, quota evasion,
provider fallback, unauthenticated public MCP, inbound firewall ports, an
unsandboxed arbitrary shell, RAG/vector DB, Docker/Redis as requirements, a
second agent engine, reimplementation of the tunnel protocol.

The **Web handoff provider** is not a hosted-API proxy: it holds no OpenAI
credential and calls no model endpoint. Browser-driven submission to chatgpt.com
is NOT SUPPORTED and is reported `AUTOMATIC_WEB_BACKEND_BLOCKED`. No automatic
dispatch route exists on that path: the operator's paste is the route, labelled
as such everywhere.

The **plan provider** is the documented OAuth route, not consumer-web
automation. It never reuses a ChatGPT Web cookie or session, never calls a
private endpoint, never rotates accounts, and never falls back to an API key or
another billing path. When the account lacks the scope, entitlement, model or
quota, the turn fails with that reason.

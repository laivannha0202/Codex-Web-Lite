# Implementation progress — one install, one command, one policy

Status: the everyday surface is **one installer, one dashboard, one provider**.
`cwl install` copies the release into `%LOCALAPPDATA%\Programs\CodexWebLite`;
`cwl.exe` with no arguments opens the dashboard and never installs itself, so a
stray test binary cannot overwrite a working install; `cwl install --check`
compares the installed file with the binary it is running. The same install writes
the `cwl` profile and model
catalog, creates `cwl`, `codex` and `codex-native` launchers, and prepends its `bin` to
the user PATH with a `WM_SETTINGCHANGE` broadcast. In any project directory
`codex` starts native Codex on the cwl provider; `codex-native` stays the
untouched original. Every Codex turn is a ChatGPT Web handoff: cwl renders the
turn, the operator pastes it into their own conversation, and the conversation
finishes the turn itself — `task_context` reads the exact turn and
`task_deliver` pushes the answer back into the same Codex task, so with an MCP Events subscription no
`cwl web claim/push/finish` is required. The `cwl` connector is installed once:
its tool catalog (`ToolCatalogVersion = "1"`) and its bearer are fixed for the
whole process, and each turn is named by the secret `turn` argument printed in
that turn's own prompt. A ChatGPT connector cannot set `Authorization` from a
prompt, so a per-turn bearer was the defect this replaces. No inference, no OpenAI or Codex
credential, no browser automation. The automatic route is **MCP Events**
(`internal/events`, spec `mcp-events/2026-07-28`): the server advertises an
`events` capability, a ChatGPT Work chat subscribes once with a signed webhook
callback, and every waiting Codex task is announced as `task.ready`. Driving a
browser into chatgpt.com is still refused
(`AUTOMATIC_WEB_BACKEND_BLOCKED`), and a paste remains the labelled recovery.

The execution policy collapsed to one setting (`read-only`, `manual`,
`autonomous`) shared by the provider, the harness broker and the workspace, so
the dashboard cannot show one thing while another enforces a different one.
The dashboard is three pages: overview, settings, logs.

**Update 2026-12-01 (STABILIZE-2):** read isolation is enforced, not blocked.
`proc.Sandbox` probes the `mxc` backend first (`windows.sandbox="mxc"`,
`windows.allow_mxc=true`, one inline `default_permissions="cwl"` profile with
`:root` read, workspace/cache write and `Deny` entries) and measures a refused
read of a sentinel written there. Rows that describe reads as unconfined belong
to the legacy `unelevated` backend, which remains the fallback.
**Update 2026-12-01 (STABILIZE-3):** the resume path and the automatic path
stopped contradicting each other.
- Continuity: a turn carrying `previous_response_id` is rendered with the
  conversation that response answered (`internal/localapi/store.go`, bounded
  in-memory, 64 threads / 400 items / 8 MiB), so Codex's delta turns no longer
  reach ChatGPT as an orphan message. Unknown id = no context, never an error.
  `TestDeltaTurnCarriesPriorConversation`.
- Unattended exec is fail-closed: `workspace.Policy.ExecRequiresIsolation` plus
  `mcpserver.isolationGate` refuse a trusted or remembered command on a host
  whose sandbox has no read isolation. `TestUnattendedExecNeedsReadIsolation`.
- `provider.events` is opt-in. The default Codex turn is the labelled handoff;
  with the flag off a stored subscription is reported dormant
  (`EventsInfo{Off:true}`) instead of "active".
- `cwl ui` opens a WebView2 window (`internal/host`, Windows) and falls back to
  the browser elsewhere; either way the one-time `?t=` link and the bearer are
  unchanged.
- `loopnet` splits `SO_EXCLUSIVEADDRUSE` behind `//go:build windows`, so
  `GOOS=linux` and `GOOS=darwin` builds compile.

## Resume instructions

Read `AGENTS.md`, `PROJECT_SPEC.md` (v7.0), `docs/COMPATIBILITY.md` §B/§B3, then
this file. The provider package is `internal/localapi` (`discover.go` = two fixed
slugs, `jobs.go` = task board, `engine.go` = Responses surface + control plane,
`token.go` = profile + bearer). `internal/harness` is the opt-in broker that gives
the Web conversation the native tools. The product path is `cmd/cwl` →
`internal/cli` → `internal/mcpserver` + `internal/workspace` + `internal/tunnel` +
`internal/proc`. `internal/localapi` stays unreachable from those packages, and
`TestProductPathHasNoInferenceOrCredentials` proves the binary holds no model
client.

## Phase table

| Phase | State | Evidence |
|---|---|---|
| MCP-1 MCP server + tool engine | DONE | `internal/mcpserver` (19 tools, 2 resources, 3 prompts), `internal/workspace` on `os.Root` |
| MCP-2a Zero inference in the binary | DONE | legacy packages `git rm`-ed from `main`; `go list -deps ./cmd/cwl` shows only `internal/{config,security,proc,workspace,mcpserver,tunnel,cli}`; boundary test green |
| MCP-2b Process extraction | DONE | `internal/proc`: tree kill (job object / process group), bounded stderr, `ChildEnv` allowlist |
| MCP-2c Per-action approval | DONE | two channels: SEP-2322 `inputRequests` with a `requestState` digest bound to the operation's arguments for elicitation-capable clients; local console approval (`internal/approval`; `CONIN$` on Windows, `/dev/tty` elsewhere; single-use 12-hex ids, 100 s window, `y <id>` / `n <id>`) for clients without the capability, which is the live ChatGPT Web case. No console, timeout, cancellation, replay or mismatched state ⇒ `isError`, no side effect. No tool exposes an approval |
| MCP-2d HTTP hardened | DONE | loopback-only, constant-time bearer, 16 MiB body cap, header/idle timeouts, `/healthz` without secrets |
| MCP-2e Official tunnel integration | DONE (offline) | `internal/tunnel`: discovery, secret-free argv (`env:`/`file:`), `doctor`, health/ready split, restart backoff, token file removed at exit; proven with a Go-built fake client |
| MCP-2f CLI | DONE | `install`, `uninstall`, `setup`, `mcp`, `mcp-probe`, `tunnel`, `doctor`, `provider`, `web`, `codex`, `version`, `help` in `internal/cli` |
| MCP-2g Verification | DONE (offline) | commands and exit codes below |
| MCP-2h Docs | DONE | this file, `PROJECT_SPEC.md` v4.0, `README.md`, `docs/{COMPATIBILITY,SECURITY,INSTALL,BENCHMARK,UPSTREAM}.md`, `THIRD_PARTY_NOTICES.md`, CI |
| PROVIDER-1 Native Codex provider | DONE (protocol PASS, inference BLOCKED) | `internal/localapi` (discover, convert, engine, catalog, token, transport), `internal/integration` (one-file profile), `cmd/cwl provider|codex`, dashboard Provider/Codex pages; real `codex-cli 0.171.0-alpha.13.2` completed a text turn and an `exec_command` round trip against it — upstream was a **labelled stub**, no LM Studio/Ollama on this host |
| PROVIDER-2 account-signed hosted inference | REMOVED | the OAuth account client (`siwc.go`) and the API forward were deleted with their tests; no hosted inference path remains |
| PROVIDER-3 ChatGPT Web handoff provider | DONE (protocol PASS, manual step by design) | `internal/localapi`: `jobs.go` (task board with `ClaimTTL`/`TaskTTL`, answer cap, once-only finish, replay refusal), `engine.go` (Responses surface emitting message and `function_call` items, SSE + buffered, `/control/{tasks,claim,push,finish,cancel}`, `/prompt/{id}`, `/healthz` with `inference:"none"`), `discover.go` (two fixed slugs); `internal/cli/web.go` (`tasks`, `claim`, `push`, `finish`, `cancel`, `harness …`); dashboard Provider page rewritten to the task queue with claim/cancel; tests in `internal/localapi/provider_test.go` |
| PROVIDER-3 Full Harness broker | DONE (protocol PASS, tool execution opt-in) | `internal/harness`: one turn handle per task (`MintTurn`, 15 min, dies on delivery), an in-memory MCP session on the same 19 tools for the harness path, workspace resolved per turn against the trusted roots, mutation replay refused, every write/command answered through `/harness/approval`; tests in `internal/harness/{broker,task}_test.go` |
| CONNECTOR-1 stable connector catalog | DONE (offline + loopback) | `internal/mcpserver/conn.go`: `NewConnServer` advertises one fixed 18-tool catalog (`ToolCatalogVersion "1"`) resolved from the secret `turn` argument; `internal/mcpserver/turn.go` (handle → task/root/policy, workspace opened per call); `internal/app/mcp.go` serves that one server behind the one saved bearer; `TestConnectorTurnHandleEndToEnd` proves a call with no handle is refused, the turn's write lands in its own root, a command runs inside the Codex sandbox and cannot write outside its root or read the install's state, and `task_deliver` completes the Codex turn |
| PRODUCT-1 one install, one command | DONE | `internal/integration/install.go` (`InstallSelf`, copies with SHA-256 compare, `State.CWL`), `global.go` (`InstallGlobal`, `cwl.cmd`, `codex.cmd`, `codex-native.cmd`, `legacyBin` cleanup, `installPATH`/`uninstallPATH` test seams), `path_reg_windows.go` (prepended entry + `WM_SETTINGCHANGE`), `internal/cli/install.go` (`install`, `--check`, `uninstall`, PASS/FAIL lines), `internal/app/runtime.go` (`EnsureProvider`, detached spawn), `codex.command` (`-p cwl` only for sessions), `Discover` skips cwl's own shim |
| PRODUCT-2 one execution policy | DONE | `config.SettingsVersion = 5`; old write/exec checkboxes migrate into `PolicyManual` and are never written again; `Provider.AllowWrite/AllowExec`; `mcpserver.Trust` (`Trusted`, `Remembered`, `Remember`) asks once per tool under `manual`, never under `autonomous` |
| PRODUCT-3 dashboard three pages | DONE | `web/index.html`, `app.js`, `style.css`: overview cards, sessions (Codex's own directory), task table with claim/cancel, approvals box, wizard, settings (policy, roots, provider, Codex, diagnostics, optional tunnel), logs with search/filter/export; SSE carries `status`, `provider`, `logs` events |
| SANDBOX-1 unattended commands inside real containment | DONE (local proof) | `internal/proc/sandbox.go` (`Sandbox.Detect/Command/Env`, `codex sandbox -c windows.sandbox="unelevated"`), `workspace.Policy{Sandbox,Home}`, `mcpserver.Trust.Contained`, `harness.Options{CodexBin,Home}`. Measured on this host: write inside root allowed; write to `D:\tmp\sbxout.txt` and `%APPDATA%\cwl\pwn.txt` → `Access is denied.`; `Invoke-WebRequest` → `WebException`; child write outside → blocked; `go build` + `go test` inside the sandbox with `GOCACHE=<root>\.cwl-cache` → exit 0. Consent is `Trusted && (!command || Contained)`. Read restriction NOT claimed (`deny_read` ineffective in `unelevated`; `elevated` needs admin). Tests: `TestSandboxConfinesACommand`, `TestSandboxBuildsAndTests`, `TestTrustedCommandNeedsContainment`, `TestRunAsksWhenNothingContainsIt`, `TestConnectorTurnHandleEndToEnd` |
| PRODUCT-4 harness round trip in the provider | DONE | when the broker is on, `engine.go` runs the Web conversation's tool call itself (`Grant` per task, `cwl_` prefix, `WorkspaceOf`) and pushes the result back into the same task; text that arrives with a `tool_call` is marked delivered so rounds never replay |
| MCP-4 Live discovery fix | DONE (offline + real tunnel-client dev proxy) | stateless Streamable HTTP; `server/discover`, sessionless `tools/list`, `tools/call` all succeed through the real dispatcher (`TestStatelessTunnelDiscoverySequence`); ChatGPT connector gate still BLOCKED on the operator |

## Current environment

- Windows 10.0.26100 amd64; Go 1.27.4 at `D:\tools\go\bin\go.exe` (not on PATH)
- mingw-w64 gcc 16.2.0 at `D:\tools\mingw\mingw64\bin\gcc.exe` (race gate only)
- One module: `github.com/modelcontextprotocol/go-sdk` v1.8.0
- `tunnel-client` v0.0.21 (`714f2d6`) installed at
  `%LOCALAPPDATA%\Programs\tunnel-client\`; SHA-256 of the release zip matches
  `SHA256SUMS.txt`; `--version` and `doctor --explain` run clean
- Test workspace: `%LOCALAPPDATA%\cwl-testws` (read-only run, no real project)
- No Platform org/tunnel id and no runtime key on this host; no ChatGPT account
  action taken

## Execution log (PRODUCT session: install, policy, dashboard, real Codex turn)

| # | Action | Command | Result |
|---|---|---|---|
| P1 | Install for real | `bin\cwl.exe install` | `0`; `cwl.exe` copied to `%LOCALAPPDATA%\Programs\CodexWebLite`; `config.toml` marker, `codex-catalog.json` (2 cwl rows + 5 native rows merged) |
| P2 | Launchers | `where cwl`, `where codex`, `where codex-native` in a fresh PowerShell 5.1 and a fresh `cmd.exe`, then `cwl version`/`cwl help`/`cwl <unknown>` and `codex-native --version` | all three resolve in both shells; `cwl` exit `0` on a real subcommand and `2` on an unknown one (arguments forwarded verbatim); `codex-native --version` prints `codex-cli 0.172.0`; `cwl install --check` six PASS after the repair. The cwl launcher was the gap: PATH holds only `bin` while `cwl.exe` lives in the install root, so before this slice `cwl` was not a command at all in a new shell |
| P3 | PATH precedence | `[Environment]::GetEnvironmentVariable('PATH','User')` | cwl `bin` is first, the stale `%APPDATA%\Programs\cwl\bin` is gone; without prepending, the OpenAI `bin` would win and `codex` would run the native binary |
| P4 | Recursion guard | `codex --version` from a shim-first PATH | `Discover` found cwl's own `codex.cmd`; it now skips its own `bin` and uses the recorded native path |
| P5 | Real Codex turn | `cwl codex launch exec --skip-git-repo-check "Ghi done.txt mot dong: cwl e2e ok"` in `D:\Code\cwl-e2e` | task registered with that workspace; three defects found and fixed (see P6) |
| P6 | Defects found by the live turn | `engine.go`, `jobs.go` | harness calls were echoed to Codex as `cwl_write_file` (`unsupported call`) → provider now runs them itself; per-response text index went negative after a tool round (`slice bounds out of range [1:0]` panic) → `Texts` marks delivered; `EnsureProvider` made `codex --version` block → skipped for meta commands |
| P7 | Round trip proof | `cwl web push <id> --json '{"kind":"tool_call",…write_file…}'`, then `--text …`, `cwl web finish <id>` | `done.txt` = 11 bytes in the project directory, tool result back in the next prompt, `exit=0`, no `Reconnecting`, no panic |
| P8 | Dashboard in a real browser | Chromium tab on `127.0.0.1:8799` | overview/ settings/ logs render, policy radio round-trips to the provider state, trusted root `D:\Code` listed, launcher `đã cài`, no console error |
| P9 | Gates | `gofmt -l .`, `go mod tidy -diff`, `go mod verify`, `go vet ./...`, `go test -count=1 ./...`, `CGO_ENABLED=1 go test -race ./internal/{app,localapi,harness}`, `FuzzPatchPaths` 5 s, `FuzzReadWindow` 5 s, `CGO_ENABLED=0` builds for linux/amd64 and darwin/arm64, `go build -trimpath -ldflags="-s -w"` | clean; `bin\cwl.exe` 11,168,768 bytes, SHA-256 `35ad5c02…d5e167` |

## Execution log (PROVIDER-3: ChatGPT Web handoff provider, this session)

| # | Action | Command | Result |
|---|---|---|---|
| R1 | Delete the account-signed route | `git rm internal/localapi/siwc.go`, `rm internal/localapi/provider_test.go`, `rm internal/app/account.go` | OAuth client, JWKS, refresh, hosted-API forward and its tests are gone; `grep -ri siwc` over `internal`/`cmd` is empty |
| R2 | Task board | `TestTextHandoffRoundTrip`, `TestPushAfterFinishIsRefused`, `TestParsePieceRejectsEmptyAndMultiCall` | one turn ⇒ one task ⇒ one answer; a finished task refuses later pushes; an empty turn is not an answer |
| R3 | Tool round trip | `TestToolCallBecomesAFunctionCall` | `tool_call` from the conversation becomes a native `function_call` item; the second turn's prompt carries `[tool result from my machine]` |
| R4 | Honesty | `TestEmptyAnswerFailsLoudly`, `TestUnknownModelIsRefusedWithTheList`, `TestHealthzReportsNoInference`, `TestEveryRouteNeedsTheProviderBearer` | empty answer ⇒ 503 naming the reason; unknown model ⇒ 400 naming a usable slug; `inference:"none"`; 401 without the bearer |
| R5 | Full Harness broker | `TestBrokerServesTheNativeTools`, `TestCapabilityIsTheGate`, `TestUnadvertisedToolIsRefused`, `TestWritesNeedTheOperator` | 19 tools reachable under a capability; unknown/released capability refused; unadvertised tool refused; write refused until the operator answers, then runs once |
| R6 | Formatting / vet / tests | `gofmt -l .` (empty), `go vet ./...`, `go test -count=1 ./...` | 0 |
| R7 | Dashboard | Provider page rewritten (task queue, claim, emergency stop, harness switches); `internal/dashboard/server_test.go` updated | no sign-in button remains; the page carries no token |

## Execution log (PROVIDER-1, this session)

| # | Action | Command | Exit / result |
|---|---|---|---|
| P1 | gofmt | `gofmt -l .` | 0 — empty after formatting `internal/cli/ui.go` |
| P2 | Tidy | `go mod tidy -diff` | 0 — no diff, still one module |
| P3 | Verify | `go mod verify` | 0 |
| P4 | Vet | `go vet ./...` | 0 |
| P5 | Tests | `go test -count=1 ./...` | 0 — 13 packages `ok` |
| P6 | Race | `CGO_ENABLED=1 CC=…gcc.exe go test -race -count=1 ./internal/{localapi,integration,app,dashboard,config}` | 0 |
| P7 | Fuzz parsers | `go test -run=NONE -fuzz=Fuzz{PatchPaths,ReadFileWindow} -fuzztime=5s ./internal/workspace/` | 0 — no crasher |
| P8 | Cross-builds | `CGO_ENABLED=0 GOOS={linux,darwin,windows} GOARCH=…` | 0 — linux/amd64, darwin/arm64, windows/arm64 |
| P9 | Release build | `go build -trimpath -ldflags="-s -w" -o bin/cwl.exe ./cmd/cwl` | 0 — 10 882 560 bytes |
| P10 | Provider auth | `curl /v1/models` without/with bearer | 401 / 200; dashboard Test reports `401 → 200 · OK` |
| P11 | Codex install | `cwl codex install` (isolated `CODEX_HOME`) | 0 — `cwl.config.toml` + catalog only; `config.toml`, `auth.json` untouched |
| P12 | Real Codex text turn | `codex -p cwl exec 'say hi'` | 0 — `tokens used 220`, provider streamed `response.completed` |
| P13 | Real Codex tool round trip | `codex -p cwl exec 'run the echo test'` | 0 — Codex ran PowerShell `echo CWL_E2E_OK` (930 ms) and re-streamed the output; 2.05 s wall |
| P14 | No-backend honesty | `cwl codex install` with nothing on `:1234`/`:11434` | 1 — exact dial error, no profile written |
| P15 | Dashboard E2E | Playwright against `127.0.0.1:8790` | PASS — Provider tab: Start, Test (`401 → 200 · OK`), model table, Save; Codex tab: detect `0.171.0-alpha.13.2`, Remove (dialog), Install |
| P16 | Layout fix | card spans + button row measured in the browser | 2-line endpoint card → single line, `Save` row spans the grid |
| P17 | Latency | 5×`/v1/responses`, 10×`/v1/models` | 2.5 ms min text turn, 2.2 ms tool turn, 0.5 ms models |
| P18 | Real local model | `curl 127.0.0.1:1234/api/v0/models`, `:11434/api/tags` | BLOCKED — nothing installed/listening |

## Execution log (MCP-2, this session)

| # | Action | Command | Exit / result |
|---|---|---|---|
| 1 | Format | `go fmt ./...` | 0 — no files left unformatted |
| 2 | Tidy | `go mod tidy -diff` | 0 — no diff |
| 3 | Verify modules | `go mod verify` | 0 — all modules verified |
| 4 | Vet | `go vet ./...` | 0 |
| 5 | Tests | `go test -count=1 ./...` | 0 — 7 packages `ok` (cli, config, mcpserver, security, tunnel, workspace; proc has no tests; cmd has none) |
| 6 | Race | `CGO_ENABLED=1 CC=…gcc.exe go test -race -count=1 ./internal/...` | 0 — all packages `ok` |
| 7 | Fuzz patch parser | `go test -run=NONE -fuzz=FuzzPatchPaths -fuzztime=10s ./internal/workspace/` | 0 — 1 726 413 execs, 121 entries, no crasher |
| 8 | Fuzz read window | `go test -run=NONE -fuzz=FuzzReadFileWindow -fuzztime=10s ./internal/workspace/` | 0 — 320 951 execs, no crasher |
| 9 | Cross-build linux | `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o .xbuild/cwl-linux ./cmd/cwl` | 0 |
| 10 | Cross-build darwin | `CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -o .xbuild/cwl-darwin ./cmd/cwl` | 0 |
| 11 | Build host | `go build -trimpath -o bin/cwl.exe ./cmd/cwl` | 0 |
| 12 | Dependency proof | `go list -deps ./cmd/cwl \| grep codex-web-lite` | 8 packages, none of `auth/session/rpc/codex`; the banned-grep count is 0 |
| 13 | Probe | `bin/cwl.exe mcp-probe --invoke workspace_status` | 0 — "19 tools (14 read-only)", inline `workspace_status` JSON |
| 14 | HTTP smoke | `bin/cwl.exe mcp --transport http --addr 127.0.0.1:8791` + curl | `/healthz` 200 with `{ok,server,version,health}`; unauthenticated `POST /mcp` 401 |
| 15 | Bench | `go test -run=NONE -bench=BenchmarkResolve -benchmem -count=3 ./internal/workspace/` | 165–193 ns/op, 24 B/op, 2 allocs/op |
| 16 | Startup | 15 × `bin/cwl.exe version` | min 11.5 ms, median 12.5 ms, max 18.9 ms |
| 17 | Live ChatGPT | not run | BLOCKED — needs an eligible account |
| 18 | Live tunnel | not run | BLOCKED — needs a Platform org, tunnel id and runtime key |
| 19 | Linux/macOS runtime | not run | BLOCKED — no runner on this host |

## Blocked rows (never reported as PASS)

| # | Step | Needs |
|---|---|---|
| 1 | Add the server in `chatgpt.com/plugins` | an account whose plan permits custom MCP |
| 2 | Confirm ChatGPT lists 19 tools | step 1 |
| 3 | Confirm the host renders the approval dialog and it is honoured | step 1 + a write-capable plan |
| 4 | `run_tests` end to end from a chat | step 1 + `--allow-exec` + a usable Codex sandbox (local proof: `TestSandboxBuildsAndTests`) |
| 5 | Secure MCP Tunnel end to end | Platform org, tunnel id, runtime API key, installed `tunnel-client` |
| 6 | Progress notifications received | a host that sends a `progressToken` |
| 7 | Automatic Web backend (send the prompt into chatgpt.com and read the answer back) | a legal non-manual mechanism; refused by design, reported `AUTOMATIC_WEB_BACKEND_BLOCKED` |
| 8 | Real Codex turn through the handoff on this host (`codex -p cwl exec`) | the Codex binary on PATH (not found here) + the operator pasting into their own chat |
| 9 | Full Harness round trip in a live chat | steps 8 plus the operator's `/harness/approval` answers |

## Known gaps

- Containment comes from the operator's Codex CLI (`codex sandbox -c
  windows.sandbox="unelevated"`), not from cwl. It bounds writes (workspace and
  `.cwl-cache` only), network (blocked) and children, and a trusted root runs a
  contained command unattended. It does **not** bound reads: `unelevated`
  accepts `deny_read` without enforcing it, so a contained command can still read
  this install's state. That needs the `elevated` backend (admin, untested here).
  No usable Codex ⇒ no containment ⇒ commands ask a human, fail closed.
- The supervisor is proven against a fake client and against the real v0.0.21
  flag surface (verified by `run --help`), but no live control-plane poll has
  been observed: that needs the operator's tunnel id and runtime key.
- Fuzz runs are short (5–10 s each), not a proof.
- The handoff provider needs a human in the loop by construction: cwl cannot
  send the prompt or read the answer itself. Every inference claim is therefore
  about the routing, never about the model.
- The real Codex turn was driven by hand (`cwl web claim`/`push`/`finish` in a
  terminal). The dashboard buttons call the same control routes, but no browser
  turn was played against a live ChatGPT conversation.
- Start-at-login is a saved setting (`Provider.Autostart`) with no scheduled task
  created by cwl; a tray icon does not exist. Both are reported NOT SUPPORTED
  rather than faked.
- Local approval is a process-level gate, not an OS one: a program running as
  the same user can type `y <id>` into the console or read the bearer token.
  `ponytail:` upgrade path — require the console answer from a separate Windows
  session or a hardware token when the operator account itself is untrusted.
- Approval prompts are plain console text: a terminal that closes mid-request
  turns into an expiry, which the model sees as a refusal.

## MCP-3 execution log (live-connection preparation, this session)

| # | Action | Command | Exit / result |
|---|---|---|---|
| 1 | Build | `go build -trimpath -o bin/cwl.exe ./cmd/cwl` | 0 |
| 2 | Vet + CLI tests | `go vet ./...`; `go test -count=1 ./internal/cli/` | 0 — `ok` |
| 3 | Checksum | `sha256sum tunnel-client-v0.0.21-windows-amd64.zip` vs `SHA256SUMS.txt` | match `2faf80ae…c575a` |
| 4 | Client version | `tunnel-client --version` | `0.0.21+714f2d6…` |
| 5 | Client flags | `tunnel-client run --help` | every flag `internal/tunnel.Build` emits exists (`--control-plane.tunnel-id`, `--control-plane.api-key`, `--mcp.server-url`, `--mcp.extra-headers`, `--mcp.discovery-extra-headers`, `--mcp.oauth-discovery`, `--mcp.startup-wait-timeout`, `--health.listen-addr`) |
| 6 | Doctor (clean env) | `bin/cwl.exe doctor --root %LOCALAPPDATA%\cwl-testws` | 0 — tunnel-client pass; tunnel id and key correctly `warn` (bug fixed below) |
| 7 | Client doctor | `tunnel-client doctor --explain --control-plane.tunnel-id=dummy…` | 0 — rejects a malformed id with the real grammar `tunnel_<32>` |
| 8 | Probe | `bin/cwl.exe mcp-probe --root %LOCALAPPDATA%\cwl-testws --invoke workspace_status` | 0 — 19 tools (14 read-only), `write:false exec:false inference:none credentials:none` |
| 9 | HTTP smoke | `cwl mcp --transport http --addr 127.0.0.1:8765` (read-only) | `/healthz` 200, unauthenticated `POST /mcp` 401 |
| 10 | Tunnel dry run (fake key) | `cwl tunnel --root %LOCALAPPDATA%\cwl-testws` + `tunnel_0123…`/`sk-fake…` | client starts; `/healthz` 200 `live`, `/readyz` 200 but `tunnel-client health --require-control-plane-poll` FAILs (`startup catalog failed`) — a fake key cannot poll |
| 11 | Full tests | `go test -count=1 ./internal/...` | 0 — 6 packages ok |
| 12 | Live tunnel | not run | BLOCKED — operator enters a real tunnel id + runtime key |

Fixed this session:

1. `cwl doctor` reported `pass tunnel id`/`pass runtime api key` with both
   variables unset (`firstEnv` returned `filepath.Base("")` = `"."`).
   Regression test: `TestDoctorReportsUnsetTunnelIdentity`.
2. `cwl tunnel --doctor` printed nothing and returned 0 on failure: the client
   writes its report to **stdout** while the supervisor read only stderr.
   One-shot capture now returns both streams redacted and propagates the exit
   code (`TestDoctorReportsStdoutAndExitStatus`).
3. Supervisor readiness was tautological: `/readyz` answers 200 as soon as the
   daemon is up, so `tunnel ready: control-plane polling confirmed` was logged
   with an invalid key. Readiness now requires
   `commands_poll_last_successful_timestamp_seconds > 0` from the client's own
   `/metrics` (`TestCheckUsesHealthEndpoints`), and every state transition is
   published to `/healthz`, so an unpolled tunnel shows `starting`, never
   `ready`.

## MCP-4 live discovery failure (root cause, this session)

ChatGPT answered "The server could not complete MCP setup" while the tunnel
was healthy. Root cause is not the tunnel: the local listener ran the SDK's
**stateful** Streamable HTTP handler, and `tunnel-client` v0.0.21 forwards each
control-plane command as its own POST without replaying `Mcp-Session-Id`.

Evidence, `tunnel-client source @714f2d6` + live `tunnel-client dev proxy` with
the real dispatcher against the real listener (read-only test workspace):

| Probe | Stateful (before) | Stateless (after) |
|---|---|---|
| `server/discover`, `Mcp-Protocol-Version: 2026-07-28` | HTTP 400 `-32022 protocol version "2026-07-28" is not supported by this server` | 200, `supportedVersions` includes `2026-07-28` |
| sessionless `tools/list` | 200 with `{"code":0,"message":"method \"tools/list\" is invalid during session initialization"}` | 200, 19 tools |
| `tools/call read_file` over a self-contained POST | not reachable | 200, file text returned |
| legacy `initialize` (2025-06-18) | 200 + `Mcp-Session-Id` (session dies before the next command) | 200, no session id |
| bogus `Mcp-Session-Id` | 404 | n/a |

Why the diagnostic said `unsupported_transport`: `internal/mcpserver`'s
observation channel only records same-child evidence for stdio, so any HTTP
main channel stays `not_observed` — it never meant "Streamable HTTP is
unsupported". `protocol_observation.go:86-92` is the whole reason.

Fixed:

1. `internal/mcpserver/transport.go` serves `StreamableHTTPOptions{Stateless:
   true}`; the session map in `bindings` was deleted with it (nothing depended
   on a session surviving between commands).
2. `internal/tunnel/tunnel.go` `DoctorArgs` now passes `--mcp.server-url`, so
   `cwl tunnel --doctor` validates the MCP target instead of skipping it
   (`CHECK mcp_target PASS`, `mcp_server_reachable PASS HTTP 401`).
3. Regression test `TestStatelessTunnelDiscoverySequence` replays the failing
   sequence over a real listener (discover, tools/list, sessionless legacy
   tools/list, no session id in any response).

Gates: `gofmt -l` clean, `go mod verify`, `go vet ./...`, `go test -count=1
./...`, `go test -race ./internal/...`, `go build -trimpath -o bin/cwl.exe
./cmd/cwl`, `mcp-probe --invoke workspace_status` (19 tools, 14 read-only).

Still blocked on the operator: creating the ChatGPT connector and invoking a
read-only tool from a real chat.

## MCP-5 live write failure: elicitation (root cause, this session)

Live ChatGPT Web, read-only tools verified. `write_file` failed with
`UNAVAILABLE / McpServerError: MCP input requires an elicitation-capable caller`
even after the user approved in ChatGPT.

Root cause: `confirm()` returned an `inputRequests` result unconditionally.
That is SEP-2322 elicitation, and the live caller advertises no elicitation
capability, so the tunnel/client refused the result rather than answering it.
The server had no other channel, so every write and command was unreachable
from ChatGPT Web.

Fixed:

1. `internal/approval`: local operator engine. One scan loop owns the answer
   stream, so answers cannot interleave. Requests carry a 12-hex single-use id,
   a TTL, and are retired on poll, deny, expiry or withdrawal. `Close` expires
   everything and releases the console.
2. `internal/approval/terminal_{windows,other}.go`: `CONIN$`/`CONOUT$` versus
   `/dev/tty`. Opening fails when there is no console, which is what makes a
   headless runtime fail closed instead of blocking.
3. `internal/mcpserver/approval.go`: `confirm` picks the channel from
   `session.InitializeParams().Capabilities.Elicitation`. Native path keeps
   `inputRequests` and now also sets `RequestState` to a SHA-256 digest of the
   tool name and its arguments; a retry whose state does not match is refused,
   which is the replay guard for the protocol path. Local path submits to the
   engine and polls for at most 100 s, under the tunnel's 120 s deadline.
4. `New`/`RunStdio`/`ServeHTTP`/`HTTPOptions.Approvals` thread the engine;
   `cwl mcp` and `cwl tunnel` open it whenever `--allow-write`/`--allow-exec` is
   set and refuse to start when no console is available. `mcp-probe` always
   passes nil, so probing can never approve anything.
5. `cancel_operation` reports pending approvals (id, tool, risk, target) — read
   only; no tool can decide one.

Regression tests: `internal/approval` (approve, deny, expiry, withdrawal,
duplicate id, concurrent requests, close, digest binding) and
`internal/mcpserver/approval_test.go` (local approve/deny, timeout, replay,
argument binding, concurrent separation, headless fail-closed, elicitation
decline, stale state, cancellation) plus
`TestTunnelShapedClientWithoutElicitation`, which replays the live shape: a
sessionless POST with empty client capabilities gets no `inputRequests`, waits
on the console, and runs only after `y <id>`.

Gates after the change: `gofmt -l` clean, `go mod tidy -diff` clean, `go mod
verify`, `go vet ./...`, `go test -count=1 ./...`, `CGO_ENABLED=1 go test -race
./internal/approval/ ./internal/mcpserver/`, linux/darwin `CGO_ENABLED=0`
cross-builds, `go build -trimpath -o bin/cwl.exe ./cmd/cwl`.

Still blocked on the operator: the live ChatGPT Web write/exec acceptance
(needs a running tunnel, a real tunnel id and runtime key, and a human at the
console for each write).

## MCP-6 product finalization: dashboard, keystore, saved connections

Goal: the everyday path no longer needs PowerShell, environment variables or a
memorised command line. Double-click `cwl.exe` → dashboard → pick a saved
connection → Start.

| Requirement | State | Evidence |
|---|---|---|
| Versioned persistent config | DONE | `internal/config/settings.go`: `settings.json` schema 2, atomic write, older schema migrated, newer refused, unsafe/duplicate names and relative paths pruned on load |
| Credentials in the OS keystore | DONE (Windows) | `internal/secret`: DPAPI `CryptProtectData` + app entropy on Windows (`dpapi`); off Windows an atomic `0600` file (`file`). The active backend is reported by `/api/diagnostics`, never implied away |
| Saved connections + workspaces | DONE | `Settings.Connections`/`Workspaces`, dashboard CRUD, key status only (`has_key`) — the key is never returned |
| Lifecycle manager | DONE | `internal/app`: `Start`/`Stop`/`Restart`, one run at a time, `stopped/starting/running/failed`, log ring with redaction |
| Embedded dashboard | DONE | `internal/dashboard` + `web/{index.html,app.js,style.css}` in `embed.FS`, CSP `script-src 'self'` |
| Dashboard approvals | DONE | `/api/approvals`, `/api/approvals/decide` reuse `internal/approval`: single-use, 100 s, argument-bound |
| Live status, tool registry, logs, diagnostics | DONE | SSE `/api/stream`; `/api/tools` reads a real in-memory MCP session; `/api/logs` redacted; `/api/diagnostics` reports paths, Go version, backend, tunnel state |
| First-run wizard | DONE | `/api/session` `first_run` → the page opens the connections tab and states the three steps |
| Double-click startup | DONE | no arguments runs `cwl ui`; the usage text documents it |
| Secret migration | DONE | the plaintext `profiles/`/`state.json` store was deleted, not migrated: `state.json` is renamed `state.json.v1.bak` and nothing is copied forward |

### What broke and was fixed

1. `approval.Engine.Close` hung for 30 s on Windows. `os.File.Close` on
   `CONIN$` waits for the pending `ReadConsole` to return, which only happens
   when the operator types something. `Stop` therefore timed out and the page
   reported "connection did not stop within 30s". Fixed in
   `internal/approval/terminal_windows.go`: `CancelIoEx` cancels the read and the
   input handle is left to the process. `POST /api/stop` now returns in ~1 ms.
2. `cwl` with no arguments printed usage and exited 2. It now starts the
   dashboard; `TestHelpVersionAndUsage` checks the dispatch with a cancelled
   context so no port is bound in tests.
3. `golang.org/x/sys` became a direct dependency (DPAPI, `CancelIoEx`);
   `go mod tidy` records that honestly.

### Verification (this session)

| # | Check | Result |
|---|---|---|
| 1 | `gofmt -l .` | clean |
| 2 | `go mod tidy -diff` | clean |
| 3 | `go mod verify` | all modules verified |
| 4 | `go vet ./...` | 0 |
| 5 | `go test -count=1 ./...` | 0 — 10 packages, `cmd/cwl` and `proc` have no tests |
| 6 | `go test -race` on `app`, `dashboard`, `approval`, `secret`, `config` | 0 |
| 7 | `CGO_ENABLED=0` linux/amd64 + darwin/arm64 | 0 |
| 8 | `go build -trimpath -o bin/cwl.exe ./cmd/cwl` | 0 — 15 502 848 bytes |
| 9 | `bin/cwl.exe mcp-probe --invoke workspace_status` | 0 — 19 tools, 14 read-only |
| 10 | Dashboard bootstrap `/?t=` | 303 + `cwl_session` cookie; the same link replayed ⇒ 401 |
| 11 | Dashboard `Host: evil.example:8788` | 421 |
| 12 | Dashboard POST without `X-CWL-CSRF`, or with a foreign `Origin` | 403 |
| 13 | Save workspace + connection + key through the page | 200; key file exists, plaintext absent from every file under `CWL_HOME` |
| 14 | `/api/start` then `/api/status` | `starting`, tunnel `starting`, `no successful control-plane poll yet` (fake key, honest state) |
| 15 | `write_file` from a real MCP session with bearer token | pending on `/api/approvals`; dashboard approve ⇒ `dash-approve.txt` = `DASH OK`; same id replayed ⇒ 409 |
| 16 | `/api/stop`, `/api/restart` | ~1 ms and 28 ms; state returns to `stopped`, then `starting` again |
| 17 | `/api/tools` | 19 tools from a real in-memory session |
| 18 | `/api/diagnostics` | paths, Go 1.27.4, `dpapi`, tunnel state; no key, no file content |

### Still BLOCKED

| # | Item | Needs |
|---|---|---|
| 1 | Live ChatGPT Web write/exec through a real tunnel | a Platform org, real tunnel id, real runtime key, a human to approve |
| 2 | Linux/macOS runtime | a runner; only cross-builds are proven, and off Windows the keystore backend is a `0600` file |
| 3 | OS-level sandbox | out of scope by design; documented as a limit |
## MCP-6 product finalization: dashboard, keystore, saved connections

Goal: the everyday path no longer needs PowerShell, environment variables or a
memorised command line. Double-click `cwl.exe` → dashboard → pick a saved
connection → Start.

| Requirement | State | Evidence |
|---|---|---|
| Versioned persistent config | DONE | `internal/config/settings.go`: `settings.json` schema 2, atomic write, older schema migrated, newer refused, unsafe/duplicate names and relative paths pruned on load |
| Credentials in the OS keystore | DONE (Windows) | `internal/secret`: DPAPI `CryptProtectData` + app entropy on Windows (`dpapi`); off Windows an atomic `0600` file (`file`). The active backend is reported by `/api/diagnostics`, never implied away |
| Saved connections + workspaces | DONE | `Settings.Connections`/`Workspaces`, dashboard CRUD, key status only (`has_key`) — the key is never returned |
| Lifecycle manager | DONE | `internal/app`: `Start`/`Stop`/`Restart`, one run at a time, `stopped/starting/running/failed`, log ring with redaction |
| Embedded dashboard | DONE | `internal/dashboard` + `web/{index.html,app.js,style.css}` in `embed.FS`, CSP `script-src 'self'` |
| Dashboard approvals | DONE | `/api/approvals`, `/api/approvals/decide` reuse `internal/approval`: single-use, 100 s, argument-bound |
| Live status, tool registry, logs, diagnostics | DONE | SSE `/api/stream`; `/api/tools` reads a real in-memory MCP session; `/api/logs` redacted; `/api/diagnostics` reports paths, Go version, backend, tunnel state |
| First-run wizard | DONE | `/api/session` `first_run` → the page opens the connections tab and states the three steps |
| Double-click startup | DONE | no arguments runs `cwl ui`; the usage text documents it |
| Secret migration | DONE | the plaintext `profiles/`/`state.json` store was deleted, not migrated: `state.json` is renamed `state.json.v1.bak` and nothing is copied forward |

### What broke and was fixed

1. `approval.Engine.Close` hung for 30 s on Windows. `os.File.Close` on
   `CONIN$` waits for the pending `ReadConsole` to return, which only happens
   when the operator types something. `Stop` therefore timed out and the page
   reported "connection did not stop within 30s". Fixed in
   `internal/approval/terminal_windows.go`: `CancelIoEx` cancels the read and the
   input handle is left to the process. `POST /api/stop` now returns in ~1 ms.
2. `cwl` with no arguments printed usage and exited 2. It now starts the
   dashboard; `TestHelpVersionAndUsage` checks the dispatch with a cancelled
   context so no port is bound in tests.
3. `golang.org/x/sys` became a direct dependency (DPAPI, `CancelIoEx`);
   `go mod tidy` records that honestly.

### Verification (this session)

| # | Check | Result |
|---|---|---|
| 1 | `gofmt -l .` | clean |
| 2 | `go mod tidy -diff` | clean |
| 3 | `go mod verify` | all modules verified |
| 4 | `go vet ./...` | 0 |
| 5 | `go test -count=1 ./...` | 0 — 10 packages, `cmd/cwl` and `proc` have no tests |
| 6 | `go test -race` on `app`, `dashboard`, `approval`, `secret`, `config` | 0 |
| 7 | `CGO_ENABLED=0` linux/amd64 + darwin/arm64 | 0 |
| 8 | `go build -trimpath -o bin/cwl.exe ./cmd/cwl` | 0 — 15 502 848 bytes |
| 9 | `bin/cwl.exe mcp-probe --invoke workspace_status` | 0 — 19 tools, 14 read-only |
| 10 | Dashboard bootstrap `/?t=` | 303 + `cwl_session` cookie; the same link replayed ⇒ 401 |
| 11 | Dashboard `Host: evil.example:8788` | 421 |
| 12 | Dashboard POST without `X-CWL-CSRF`, or with a foreign `Origin` | 403 |
| 13 | Save workspace + connection + key through the page | 200; key file exists, plaintext absent from every file under `CWL_HOME` |
| 14 | `/api/start` then `/api/status` | `starting`, tunnel `starting`, `no successful control-plane poll yet` (fake key, honest state) |
| 15 | `write_file` from a real MCP session with bearer token | pending on `/api/approvals`; dashboard approve ⇒ `dash-approve.txt` = `DASH OK`; same id replayed ⇒ 409 |
| 16 | `/api/stop`, `/api/restart` | ~1 ms and 28 ms; state returns to `stopped`, then `starting` again |
| 17 | `/api/tools` | 19 tools from a real in-memory session |
| 18 | `/api/diagnostics` | paths, Go 1.27.4, `dpapi`, tunnel state; no key, no file content |

### Still BLOCKED

| # | Item | Needs |
|---|---|---|
| 1 | Live ChatGPT Web write/exec through a real tunnel | a Platform org, real tunnel id, real runtime key, a human to approve |
| 2 | Linux/macOS runtime | a runner; only cross-builds are proven, and off Windows the keystore backend is a `0600` file |
| 3 | OS-level sandbox | out of scope by design; documented as a limit |

## MCP-7 — audit cycle 2026-11-29

Full audit of the double-click product path: automatic first-run setup, real
browser end-to-end of the dashboard, defect fixing, security and performance
measurement, docs, release.

### Defects found and fixed

| # | Defect | Root cause | Fix | Evidence |
|---|---|---|---|---|
| D1 | First run died with `Cannot read properties of undefined (reading '0')` | `/api/settings` omits empty slices, so `settings.connections` was undefined | `renderSettings` assigns the shape it consumes | fresh `CWL_HOME`, Chromium console clean |
| D2 | `decide()` lost its `async function` header during an edit | scripted edit deleted the line; syntax gate caught it | restored; `node -e new Function(app.js)` is now the gate | JS parses |
| D3 | `saveConnection` answered two JSON bodies on a validation error | `return` inside a `switch` case instead of after it | one `msg` + single `badRequest` | duplicate-connection POST returns one body |
| D4 | Wizard could not be completed from the page | derived state lived in the wrong place | wizard derives from real missing pieces (workspace/connection/key); `Settings.SetupDone` persisted when a connection saves | wizard hides after the key arrives |
| D5 | Workspace delete silently deleted nothing | wrong request field | `{name}` accepted, refused while a running connection uses it, never touches files | 409 `stop the running connection before removing its workspace` |
| D6 | `/api/reconnect` hung for 45 s | wait deadline above the client's own 30 s startup wait | 20 s bound | measured 20.0 s worst case, 200 with honest `starting` |
| D7 | **Orphaned `tunnel-client` after a crash; token file left in `%TEMP%`** | `JOBOBJECT_EXTENDED_LIMIT_INFORMATION` had a 16-byte `IO_COUNTERS` instead of 48, so `SetInformationJobObject` failed, `attachTree` returned an error that was discarded, and kill-on-close was never armed | correct struct; make the failure visible; close the handle on wait too | `TestJobObjectKillsTreeWhenHandleCloses`; hard-kill run leaves no client, ports free |
| D8 | Bearer token written to a world-readable-ish `%TEMP%` file per run | `file:` header reference was the only documented shape | the client resolves `env:` header values; token now travels by environment only; `WriteTokenFile` deleted | stub server captured `Authorization: Bearer <token>` from `env:`; no temp file |
| D9 | `cwl doctor` printed `(-rw-rw-rw-)` for the token file | Windows synthesizes `0666` from the read-only bit | report the profile ACL on Windows, real POSIX mode elsewhere | doctor row now `owner-only by the profile ACL` |
| D10 | Dashboard page widened to 428 px in a 390 px viewport | `<select>`/labels had no `max-width` | `max-width:100%; min-width:0` on form controls | 390 px, `scrollWidth == clientWidth` |

### Gates (all after the last edit)

| # | Command | Result |
|---|---|---|
| 1 | `gofmt -l .` | clean |
| 2 | `go mod tidy -diff` | clean |
| 3 | `go mod verify` | all modules verified |
| 4 | `go vet ./...` | 0 |
| 5 | `go test -count=1 ./...` | 0 — 11 packages |
| 6 | `go test -race ./internal/...` (mingw gcc) | 0 |
| 7 | `CGO_ENABLED=0` linux/amd64, darwin/arm64, windows/arm64 | 0 |
| 8 | `go build -trimpath -ldflags="-s -w" -o bin/cwl.exe` | 0 — 10 678 272 bytes, SHA-256 `1d9c53575b0d3485b92b998e30510b4a1281df7a0d82486b68ee1ac468197639` |
| 9 | `bin/cwl.exe doctor` | 0 — ACL-truthful token row |
| 10 | `bin/cwl.exe mcp-probe -invoke workspace_status` | 0 — 19 tools, 14 read-only |
| 11 | MCP latency over Streamable HTTP | `tools/list` 1.27 ms, `workspace_status` 0.91 ms, `list_files` 0.89 ms |
| 12 | Dashboard latency | `/api/status` 0.68 ms, `/api/tools` 4.9 ms, `/api/diagnostics` 12.3 ms |
| 13 | Cold start / stop | 92 ms to `/healthz`, 13–15 ms to stop |
| 14 | Approval round trip | approve ⇒ file written; deny ⇒ `declined by the operator`, no file; stale id ⇒ 409 |
| 15 | Secret sweep | canary key absent from `CWL_HOME`, logs, DOM, `localStorage`, argv |
| 16 | `#log-copy` | `navigator.clipboard.writeText` spied: 26 lines, 1 416 chars, head `saved workspace proj` |
| 17 | `#log-export` | click appends one anchor, `download="cwl-logs.txt"`, `href` a live `blob:` URL |
| 18 | `/api/reconnect` / `/api/stop` on a running instance | reconnect 200 after 20.0 s with honest `starting`; stop 200 in 4 ms, state `stopped` |

### Still BLOCKED

| # | Item | Needs |
|---|---|---|
| 1 | Live ChatGPT Web write/exec through a real tunnel | a runtime API key in the vault (the tunnel id is already configured), then a human to approve in the dashboard |
| 2 | Linux/macOS runtime | a runner; only cross-builds are proven, and off Windows the keystore backend is a `0600` file |
| 3 | OS-level sandbox | out of scope by design; documented as a limit |
| 4 | Native folder picker (`/api/workspaces/pick`) | NOT TESTED: an OS modal cannot be driven from a headless tab; only the non-Windows 501 path is code-verified |

## PROVIDER-4 — native Codex loop on Windows, multi-root, autonomous policy (2026-11-30)

Target: the operator's daily loop — per-user install on any drive, `cwl-codex`,
Codex `-p cwl`, `/model` shows `cwl-web`, one coding turn through their own
ChatGPT Web conversation, answer back in the same task.

### What changed

| Area | Change |
|---|---|
| Credentials | two bearers: model bearer (Codex's `CWL_LOCAL_TOKEN`) opens only `/v1/*`; control bearer (keystore only) opens `/control/*`, `/prompt/`, `/harness/*`. `?token=` removed. |
| Workspace | resolved from Codex's own turn data (`<cwd>` in environment context, then `thread_id` table, then turn metadata `workspaces`), never from model arguments. |
| Harness | `Options.Roots []string`; `AcquireIn(ctx, session, dir)`; `resolveRoot` accepts a trusted root or any directory under it (case-insensitive), refuses everything else naming the roots. |
| Policy | `read-only` / `manual` / `autonomous` in `settings.json` v4; trusted root + autonomous ⇒ no per-call question, at both gates (`mcpserver.confirm` and `workspace.Policy.Approve`); OS sandbox untouched. |
| Install | `cwl codex install --global`: marked block appended to `config.toml` (never replacing it), `.cwl-backup` kept, `cwl-codex.cmd` in `%LOCALAPPDATA%\Programs\cwl\bin`, HKCU `Environment\Path`; `uninstall` removes exactly those, `restore` returns the original file. |
| Discovery | a shell whose PATH predates the Codex install still finds it: `LOCALAPPDATA\Programs\OpenAI\Codex\bin\codex.exe` is probed after `CWL_CODEX_BIN`/`PATH`. |
| Status | `GET /status` (control bearer) reports version, uptime, harness, policy, roots, write, exec, tasks, sessions, `inference:"none"`; the dashboard shows it live. |
| Dashboard | Trusted roots table + add/remove, policy radio; both refuse relative paths, files and drive roots. |

### Defects found and fixed

| # | Defect | Root cause | Fix | Evidence |
|---|---|---|---|---|
| D1 | Autonomous write still blocked with `was not approved ... in time` | the trusted early-return had been patched into `server.go`, but `confirm` lives in `approval.go`, so the patch silently no-op'd | early return at the top of `confirm` | `write_file notes.txt` through `/harness/invoke` wrote the file, no prompt |
| D2 | Same write also waited 100 s | second gate: `workspace.Policy.Approve` was the silent dashboard engine, which never answers | nil approver (documented unattended behaviour) when the root is trusted | write completed in <1 s |
| D3 | `cwl codex launch` failed with "stdin is not a terminal" | the launcher ran before the profile was installed in the isolated `CODEX_HOME`, so the child exited on a missing profile | not a defect: the profile install precedes the launch; re-run with the profile installed succeeds | `codex install` then `codex launch`, exit 0 |
| D4 | `curl -d "$VAR"` sent ids with a trailing `\r` | Windows shell quoting | payload built by a program into a file, `--data-binary @file` | push/finish accepted |

### Gates (all after the last edit)

| # | Command | Result |
|---|---|---|
| 1 | `gofmt -l internal cmd` | clean |
| 2 | `go mod tidy -diff` / `go mod verify` | clean / all modules verified |
| 3 | `go vet ./...` | 0 |
| 4 | `go test -count=1 ./...` | 0 — 12 packages |
| 5 | `go test -race -count=1 ./internal/{localapi,harness,dashboard,config,app}` (mingw gcc) | 0 |
| 6 | `go test -fuzz FuzzPatchPaths -fuzztime 10s` / `FuzzReadFileWindow` 8 s | 1 686 037 / 138 162 execs, no crash |
| 7 | `CGO_ENABLED=0` linux/amd64, windows/arm64 | 0 |
| 8 | `go build -trimpath -o bin/cwl.exe` | 0 — 14 872 064 bytes |
| 9 | `cwl codex diagnose` | `profile on`, catalog 2 slugs (`cwl-web`, `cwl-web-thinks`) from Codex itself |
| 10 | `cwl mcp-probe --root . --invoke workspace_status` | 19 tools (14 read-only), `ok:` output |
| 11 | `/v1/models` with model bearer | `["cwl-web","cwl-web-thinks"]`; `/healthz` 200 |
| 12 | Cross-bearer matrix | model→`/control/tasks` 401, control→`/v1/models` 401, `?token=` 401, no bearer 401 |
| 13 | Real Codex turn (0.172.0) from `D:\.tools\t1` | task registered with `session` and `workspace`, push+finish ⇒ Codex streamed the text, `exit=0`, zero `Reconnecting` |
| 14 | `/harness/acquire` matrix | second drive 200 with that root; `D:\Code`, `C:\Windows` 503 naming the trusted roots |
| 15 | Autonomous `write_file` then `run_command` through the broker | file written, command output `autonomous write ok`, no approval; `../../Windows/win.ini` refused as outside the root |
| 16 | `manual` policy | write blocked, no file, no pending approval left behind |
| 17 | `cwl codex install --global` (sandbox `CODEX_HOME` + `CWL_BIN_DIR`) | launcher written, HKCU `Path` gained the entry, marker appended, backup kept |
| 18 | `cwl codex uninstall` | launcher gone, `Path` back to its previous value, marker removed, `config.toml` byte-identical to the original |
| 19 | Dashboard (Chromium, signed-in) | Provider page shows policy `hỏi từng lần`, live status `từ tiến trình đang chạy`, roots table with both drives; policy radio saved and re-rendered |
| 20 | `TestConfigMarkerIsReversible`, `TestRestoreConfigPutsTheOriginalBack`, `TestLauncherRunsTheOperatorsCodex` | PASS |

### Still BLOCKED

| # | Item | Needs |
|---|---|---|
| 1 | Live ChatGPT Web conversation driven by the automatic path | `AUTOMATIC_WEB_BACKEND_BLOCKED` by design; the operator pastes and returns the answer |
| 2 | `cwl codex uninstall` on the operator's real `config.toml` | it was proven on a sandbox home; touching the real file is the operator's call |
| 3 | Linux/macOS runtime | only cross-builds are proven |
| 4 | Start-at-login / tray | field exists (`Autostart`), not wired; unchanged |

## TURN-1 — the conversation finishes its own turn (2026-11-30)

Goal: remove the last manual step after the answer. The operator still pastes
the prompt into their own ChatGPT Web conversation (submission stays
`AUTOMATIC_WEB_BACKEND_BLOCKED`: no DOM automation, no cookies), but the
conversation now reads the exact turn and returns its answer itself — no
`cwl web claim`, `cwl web push` or `cwl web finish`.

### What changed

| Area | Change |
|---|---|
| Tool surface | `internal/mcpserver/bridge.go`: `TaskBridge` (`TaskContext`, `TaskDeliver`) and the two tools `task_context` / `task_deliver`, registered only in a turn's own session — a generic `cwl mcp` client still sees 19 tools and is never offered one that would fail. |
| Turn binding | `internal/mcpserver/turn.go` + `internal/harness/task.go`: one **capability** per waiting turn — token, task, resolved root, policy, 15-minute expiry. `Broker.MintTurn(task, dir)` mints it; `Endpoint.Server(ctx, bearer)` resolves the session from the caller's own bearer. The task identity comes from that bearer alone, so no tool argument can name another turn, and a token whose task already ended binds nothing. |
| Workspace | The capability's root, never "the first configured root": `Endpoint` opens one `workspace.Open` per live turn. Two Codex sessions in two projects get two tokens, two roots and no shared file handle (`TestTwoTurnsNeverCross`). |
| Delivery | `internal/localapi/turn.go`: `Provider.TaskPrompt` (handoff prompt + mirrored tool results), `Provider.Deliver` (push + finish), `Provider.Ready` (the turn-liveness the capability checks), and `Board.SetCapability`, which writes the token and the endpoint paragraph into **that turn's** prompt. A round with nothing queued no longer ends an automatic turn — only `task_deliver` or the operator's finish does. |
| Endpoint | `internal/app/mcp.go`: `mcpserver.NewEndpoint` behind `mcpserver.Handler` on `providerAddr+1` (8767 by default). The shared bearer (`mcpserver.LoadOrCreateToken()`) gets a read-only shared root; every capability bearer gets its own turn. Loopback enforced by `mcpserver.LoopbackListenAddr`. `LaunchCodex` exports `CWL_MCP_URL`. |
| Tunnel | `Manager.serveTunnel`: the saved connection (`Active`, else the first) forwards `http://<8767>/mcp` through the official `tunnel-client`, so the ChatGPT Web connector reaches the same capabilities. Best effort and logged; provider state carries `tools_url`, `tunnel`, `tunnel_detail`. |
| Transport | `internal/mcpserver/transport.go`: `HTTPOptions.Endpoint` wins over `Server`; `bearerE` accepts the shared token or any token that binds to a live turn, and answers the same static 401 otherwise. |

### Gates (after the last edit)

| # | Check | Result |
|---|---|---|
| 1 | `go build ./...`, `go vet ./...`, `gofmt -l internal cmd` | clean |
| 2 | `go test -count=1 ./internal/{app,harness,localapi,mcpserver,cli,dashboard}` | PASS |
| 3 | `TestToolServerCannotReachTheModelProvider` | PASS (no `internal/localapi` dependency in `mcpserver`/`workspace`/`tunnel`/`proc`) |
| 4 | `TestCapabilityAnswersOnlyItsOwnTurn`, `TestTwoTurnsNeverCross` | PASS — a capability's `tools/list` carries `task_context`+`task_deliver`; the token reads and delivers only its own turn; after delivery it binds nothing; two concurrent turns wrote into their own roots only, delivered only their own task, and neither ended the other |
| 4b | `TestProviderTurnCapabilityEndToEnd` | PASS — real provider process wiring: `/v1/responses` → minted capability written into the turn's prompt → that bearer's `tools/list`, `write_file` into its own project, `task_deliver` → Codex receives the delivered text; the shared bearer carries no task tool |
| 5 | `TestTaskDeliverCompletesTheCodexTurn` | PASS — `Deliver` ends a live `/v1/responses`; Codex receives exactly the delivered text; task state `delivered` |
| 6 | `TestTaskPromptCarriesTheToolResults` | PASS |
| 7 | Live smoke on 8767: real Codex 0.172.0 turn + a simulated conversation (Go MCP client, SDK `StreamableClientTransport`) — `task_context`, `write_file` (autonomous, file created), `task_deliver` | PASS — task `delivered`, `auto.txt` = 11 bytes, `codex exec` printed the delivered answer, `exit=0`, no `cwl web push`/`finish` |
| 8 | Submission of the prompt into chatgpt.com | `AUTOMATIC_WEB_BACKEND_BLOCKED` (unchanged, by design) |

Residual: a late tool call can no longer answer a newer turn — it presents the
older turn's capability, which binds nothing once that turn ended. The connector
still caches `tools/list` per token, so a conversation that reuses a stale token
must be re-listed; the token is written into each turn's prompt for that reason.
`cwl web` still works as the labelled manual fallback.

## STABILIZE-1 — one identity, one task per turn, honest containment (2026-11-30)

| Area | Change |
|---|---|
| Install identity | `integration.ReleaseHash` was self-referential: `-X` writes the hash into the bytes it hashes, so the embedded value could never equal the final file. Removed; `install --check` now hashes the installed file and the running binary (`integration.SelfHash`) and compares them, which needs no build-time self-reference. `notTestBinary` keeps the name/`go-build` refusal. |
| Test isolation | `internal/cli/isolate_test.go` points `CWL_HOME`, `CWL_INSTALL_DIR`, `CODEX_HOME`, `USERPROFILE`, `HOME` at a temp dir for every CLI test; before this, `TestHelpVersionAndUsage` wrote a temp catalog path into the operator's real `~/.codex/cwl.config.toml`, which then failed every real `codex` launch. |
| Bare `cwl` | opens the dashboard; only `cwl install` installs. Removed the self-installing path that let `go test` overwrite `cwl.exe`. |
| Task identity | `TurnView.Key` from Codex's `x-codex-turn-metadata` (`turn_id`/`call_id`/`request_id`/`response_id`); `Board.Register` returns `(id, created, err)` and reuses a live turn, and replays a finished turn that has an answer or failed. A retried request no longer queues a second paste and no longer loops on an empty reply. |
| Lifecycle | `sink.drive`: `done` with no undelivered text falls back to `task.Answer`; `delivered` re-emits the recorded answer instead of nothing. |
| Claim | `dashboard.providerTaskClaim` decodes the JSON `{id}` body the dashboard actually POSTs (query fallback), instead of reading a query parameter it never got. |
| Tunnel | `Settings.Tunnel` feeds `StatusReport.Tunnel`/`TunnelWhy` (`tunnel`, `tunnel_detail`); `Manager.Status` probes a provider owned by another process (`/healthz`, `/status`, 2 s) instead of reporting zeros. |
| Containment | `proc.Sandbox` measures two halves, `Detect()` and `ReadIsolated()`, from one backend probe (`mxc` first, `legacy` fallback). With `Deny` roots (`CODEX_HOME`, this install's state) the `mxc` profile refuses those reads, so `ReadIsolated` is true on this host and `workspace_status.confinement` says so. |
| Prompt | `renderPrompt(in, harness)` describes one protocol: the MCP connector in harness mode, a labelled "no tool connector" fallback otherwise. |

### Gates (after the last edit)

| # | Check | Result |
|---|---|---|
| 1 | `gofmt -l ./cmd ./internal`, `go mod tidy -diff`, `go mod verify`, `go vet ./...` | clean |
| 2 | `go test -count=1 ./...` | PASS (all packages) |
| 3 | `CGO_ENABLED=1 go test -race -count=1 ./internal/{app,harness,proc,dashboard,mcpserver,integration,localapi}` | PASS |
| 4 | `TestTextHandoffRoundTrip`, `TestRetriedTurnReturnsTheRecordedAnswer`, `TestRegister*`, `TestDeliveredAnswerSurvivesAReplay` | PASS — a retried turn returns the recorded answer and stays one task |
| 5 | `FuzzPatchPaths` 15 s (2.54 M execs), `FuzzReadFileWindow` | PASS, no crasher |
| 6 | `CGO_ENABLED=0` cross-builds `linux/amd64`, `darwin/arm64` | PASS |
| 7 | `cwl mcp-probe --invoke workspace_status` | PASS — 19 tools, 14 read-only, `exec: false` |
| 8 | `cwl install --check` after repairing the installed exe | PASS 7/7 (exe sha256 matches the running binary) |
| 9 | Provider smoke, isolated `CWL_HOME=D:\tmp\cwlx`/`CODEX_HOME=D:\tmp\codexx`: real `codex-cli 0.172.0` turn → harness capability → native `read_file` → answer pushed+finished → `codex exec` printed `github.com/laivannha0202/codex-web-lite`, `exit=0` | PASS |
| 10 | `TestSandboxConfinesACommand` (3.1 s), `TestSandboxBuildsAndTests` (12.0 s) under `unelevated` | PASS — write inside allowed, outside denied (`Access is denied.`), network denied |

### Residual

- Read isolation: **PASS on `mxc`** (2026-12-01). `mxc` with a profile that
  denies `~/.codex` and `%APPDATA%\cwl` refuses those reads (measured by
  `TestSandboxConfinesACommand`), and the probe reports `read_isolated: true`.
  The legacy `unelevated` fallback accepts `deny_read` and does not enforce it,
  and `elevated` cannot be reached from `codex sandbox` 0.172 here
  (`requires effective ':root' read access`), so a host without `mxc` still
  reports reads as unconfined rather than claiming containment it cannot measure.
- Dashboard Claim is covered by the handler test; the browser path (cookie +
  CSRF) was not exercised live in this slice.
- Approval asked once per kind, but the answer was never remembered:
  `awaitLocal`'s withdraw defer ran before the remember defer and polled the
  request it had just removed, so `b.trust.Remember` never fired and a 40-file
  refactor asked 40 times. Now a local `approved` flag decides both. Caught by
  `TestManualApprovalIsAskedOncePerToolKind` (new).
- Acceptance report: `docs/BAO-CAO.md` (Vietnamese, per-section PASS/FAIL/PARTIAL/
  BLOCKED/NOT TESTED with the command that proves each row).

## EVENTS-1 — automatic dispatch through MCP Events (2026-11-30)

The user's goal was `cd project → codex → prompt → answer`, with no paste in the
middle. That is now the documented route, proven end to end on this host.

| Area | Change |
|---|---|
| Root cause: duplicate tasks | Codex 0.172 sends `client_metadata.turn_id` flat **and** the same id inside `client_metadata["x-codex-turn-metadata"]`; `turnKey` read only the nested copy, so every retry registered a new task. Captured a real request with a throwaway server before changing it. `turnKey` now reads the flat keys first. |
| Root cause: retry after failure | A failed turn's retry carries a **fresh `turn` handle** in the prompt, so prompt text is not identity. `Board.Register` replays a failed turn by Codex turn id whatever the prompt says, and replays a finished turn only for the same prompt. `TestOneCodexTurnIsOneTaskAcrossRetries` pins it. |
| Root cause: "tunnel degraded" | `settings.json` stores the health listener as `127.0.0.1:8790` (no scheme); used verbatim it built an unparseable URL, so every probe failed while `curl /healthz` answered `live`. `tunnel.healthURL` normalises it in `NewSupervisor`; `TestHealthURLNormalisesSavedAddress` pins it. |
| Root cause: empty session table | `renderOverview` printed the **task** count under "sessions" and `renderSessions` read only `p.live.sessions`. New `sessionDirs(p)` merges both shapes, a task card was added, and a provider owned by this process now reports `StatusReport.Live`. For a provider in another process the tunnel fields are folded from its own `/status`. |
| New package | `internal/events`: `events/list`, `events/subscribe`, `events/unsubscribe`; signed challenge verification; Standard Webhooks `v1,` HMAC delivery; workspace filter; event-id dedupe; durable outbox (`events.json`, 5 attempts, backoff to 30 s) surviving restart; secrets in the OS keystore as `eventsub-<subid>`. |
| Discovery | go-sdk v1.8.0 has no Events type, so `events.Wrap` splices `"events":{}` into `capabilities` for both `initialize` and `server/discover`, and intercepts only the three `events/*` methods. `ponytail:` delete the shim when the SDK ships Events. |
| Task state machine | `Phase()`: `CREATED/QUEUED/EVENT_SENT/PROCESSING/DELIVERED/COMPLETED/CANCELLED/FAILED/EXPIRED`, exported as `phase`. `PROCESSING` comes from a real `task_context`, never from a 2xx webhook. |
| Fail fast | A turn nobody announced waits `manualDispatchGrace` (60 s) and then returns 503 naming the blocker and `cwl web claim`; it no longer hangs for the full claim window. |
| CLI | `cwl events show|list|remove` prints the endpoint, the stored subscriptions, and the one-time instruction to paste into a Work chat. |
| Test seam | Production refuses non-public callback destinations. `CWL_EVENTS_LOCAL_CALLBACK=1` relaxes that for a labelled local self-test only; it is unset in every shipped install. |

### Gates (after the last edit)

| # | Check | Result |
|---|---|---|
| 1 | `gofmt -l .`, `go vet ./...`, `go mod tidy -diff`, `go mod verify` | clean |
| 2 | `go test -count=1 ./...` | PASS (all packages) |
| 3 | `CGO_ENABLED=1 go test -race -count=3 ./internal/{events,localapi,app}` | PASS |
| 4 | `FuzzPatchPaths` / `FuzzReadFileWindow` 5 s each | PASS, no crasher |
| 5 | `GOOS=linux CGO_ENABLED=0 go build`, `-ldflags -H windowsgui` | PASS |
| 6 | `cwl mcp-probe --invoke workspace_status` | PASS — 19 tools, `exec: false`, `inference: none` |
| 7 | Live discovery: `initialize` and `server/discover` both list `capabilities.events`; `events/list` returns `task.ready` with input and payload schemas | PASS |
| 8 | Acceptance driver (plays the ChatGPT side, throwaway `.tmp/accept/driver.py`): verified subscription (`whsec_`, signed challenge) → one signed `task.ready` for `D:\Code` → `task_context` → `task_deliver` → real `codex-cli 0.172.0` printed `CWL_WEB_TEST_OK`, one task, phase `DELIVERED` | PASS |
| 9 | Duplicate-task root cause: a real `codex exec` retried the turn (`Reconnecting…`), and the turn stayed **one** task | PASS |

### Residual

- The subscription itself is granted inside ChatGPT (one Work chat, pasted once).
  cwl cannot create it: that would need the account and DOM automation, both
  refused. `cwl events show` prints the exact instruction.
- Delivery is an event, not API streaming: latency is the webhook hop plus the
  chat's own turn, typically seconds.
- Windows read isolation: **PASS** on the `mxc` backend (see STABILIZE-2); the legacy `unelevated` fallback still reports it unconfined.

## EVENTS-2 — the defects between "advertised" and "usable" (2026-12-01)

The MCP Events surface answered the documented methods but a real Work chat
still could not act: the endpoint leaked the discovery surface unauthenticated,
a `task.ready` payload named a task without authorizing it, unsubscribe did not
accept the documented request shape, and the connector catalog did not carry the
gate the harness already had. Each item below is a defect read off the spec
(https://developers.openai.com/plugins/build/mcp-events), not a preference.

| Area | Fix |
|---|---|
| Authentication order | `events.Wrap` now runs **inside** the bearer (`mcpserver.Authenticated(tok, events.Wrap(tools, srv))`). Discovery, `events/list`, `events/subscribe` and `events/unsubscribe` all require the machine bearer; an unauthenticated caller gets 401 and creates no subscription. `TestEventsRideBehindTheBearer` pins it. |
| Authorization of a task | A delivery carries a **capability**, never the raw `turn` handle: `cwlcap_` + 32 random bytes, stored only as SHA-256, bound to owner, subscription id, callback URL, task, workspace, policy and a 10-minute TTL. `capabilities.Tool` resolves it through `mcpserver.CapabilityResolver`; the turn it names must still report the same root. Rejected when expired, revoked, task ended, unsubscribed, or minted for another workspace. Tests: `TestTaskReadyCarriesTheTasksOwnGrant`, `TestCapabilityIsBoundOneShotAndRevocable`, `TestEventCapabilityDrivesOneTask`, `TestCapabilityForAForeignWorkspaceIsRefused`. |
| Tool argument | `turn` and `authorization` are both accepted; a call from an event passes `authorization`, and the first tool that consumes it revokes it (one-shot). The connector instructions say so in the model's own words. |
| Unsubscribe | Accepts `id` **or** the documented `{name, arguments, delivery.url}` identity, deletes the stored subscription, its queued deliveries and its capabilities, and is idempotent (`{}` twice). `TestUnsubscribeIsIdempotentAndSpecShaped`. |
| Standing consent in the connector | `NewConnServer` takes `mcpserver.Trust{Remembered, Remember}` from the broker, so the operator's "manual approval" answer for a tool kind covers every later turn instead of asking per file; commands without OS containment still ask (`Contained` gates it). |
| Diagnostics | A bounded ring (`events.Server.Diagnostics`, 64 lines, method/code/subscription only, no arguments) records what the host actually sent. `cwl connector` and `ProviderStatus.events.observed` print it, so "ChatGPT found Events" is evidence rather than a claim. |
| Operator commands | `cwl connector [--json]` lists the live catalog (18 tools), whether `task.ready` is advertised, the tunnel and the saved tunnel id, against this runtime's own bearer. `cwl autostart on|off|status` registers `"<install>\cwl.exe" provider` under `HKCU\...\Run` — one value, replaced in place, removed cleanly. |
| Layout | `internal/mcpserver` now imports `internal/events` for the grant type (`CapabilityResolver`); `internal/events` does not import the endpoint, so the bearer order stays owned by the server. Capability mints carry the task's policy as a description; the resolved turn still opens its workspace with that turn's own policy, so nothing widens. |

### Gates (after the last edit)

| # | Check | Result |
|---|---|---|
| 1 | `gofmt -l internal cmd`, `go vet ./...`, `go mod tidy -diff`, `go mod verify` | clean |
| 2 | `go test -count=1 ./...` | PASS (all packages) |
| 3 | `CGO_ENABLED=1 go test -race ./internal/{events,mcpserver}` | PASS |
| 4 | `FuzzReadFileWindow` 5 s | PASS, no crasher |
| 5 | `CGO_ENABLED=0 go build ./...`, `go build -trimpath ./cmd/cwl` | PASS |
| 6 | `cwl connector` against the installed runtime | PASS — 18 tools, `task.ready advertised`, saved tunnel id printed |
| 7 | `cwl autostart` | PASS — reports off, writes nothing until asked |
| 8 | Live Work-chat subscription and an end-to-end `CWL_WEB_TEST_OK` | BLOCKED — needs the operator's own ChatGPT account; see `docs/BAO-CAO.md` |

### Residual

- The capability TTL (10 min) is renewable only by a new event; a chat that
  stalls past it must wait for the next turn. Deliberate: a long-lived token in
  a conversation is the credential this design removes.
- The plugin catalog is cached by ChatGPT; a changed tool list needs the operator
  to rescan the plugin (the connector command prints that reminder).

## CWL 0.6.1 -- FIX REAL MCP EVENTS INTEGRATION END TO END

Implemented against the official MCP Events spec (https://developers.openai.com/plugins/build/mcp-events, protocol 2026-07-28, mcp-events/2026-07-28):

- FIX 1 real protocol discovery: capabilities.events, initialize, server/discover (esultType=complete, supportedVersions), events/list returns 	ask.ready, events/subscribe, events/unsubscribe, correct Content-Type/sessionless Streamable HTTP (JSON + SSE), callback verification + Standard Webhooks signing + SSRF; sanitized diagnostics ring (initialize, server/discover, 	ools/list, events/list, events/subscribe, events/unsubscribe, events capability add), no payload/secret; cwl connector + connector_status + cwl events.
- FIX 2 event?task authorization: secure short-lived (10m) task-bound uthorization capability minted per authenticated subscriber + subscription + callback, bound to workspace + task + permission policy snapshot; rejects expired/cancelled/replayed/cross-subscriber/cross-workspace; raw 	urn handle never sent in events; task id alone never authorizes; 	urn validation NOT removed; connector instructions + 	ask.ready schema updated.
- FIX 3 authentication: mcpserver.Authenticated applied before events.Wrap and all dispatch; constant-time bearer; principal-derived owner; deterministic subscription id from authenticated principal + callback + name + canonical args; ownership on subscribe/unsubscribe/cancel; regression tests for unauthenticated discovery/subscription/cancellation + cross-owner; callback verification + webhook signing + SSRF preserved.
- FIX 4 connector catalog: connector_status (read-only, no active turn, no secret); cwl connector (live tools + events + tunnel + tunnel id match); stale-catalog + mismatched-connector detection; ToolCatalogVersion.
- FIX 5 automatic runtime: EnsureProvider + spawnProvider, serveTunnel + 	unnel.Supervisor restart-with-backoff + outer reconnect loop, cwl provider, native codex launcher, cwl autostart on (opt-in HKCU logon start with operator consent).
- FIX 6 approvals: mcpserver.Trust, contained+trusted autonomous policy removes redundant CWL confirmations; RememberedTool per-kind; mandatory host confirmations preserved; pprovalSource; not claiming unrestricted safe autonomy while protected reads may be unconfined.

REAL ACCEPTANCE: protocol-level tests prove the chain 	ask.ready ? uthorization ? 	ask_context ? workspace_status ? 	ask_deliver. Full live acceptance against an actual ChatGPT Work host + Secure MCP Tunnel cannot run here (no ChatGPT account / no tunnel credentials on this host); exactly where discovery would fail and the protocol evidence are in the final report. Baseline host gates unrelated to this change remain (short-name 8.3 temp, Windows sandbox read confinement, long integration suite).

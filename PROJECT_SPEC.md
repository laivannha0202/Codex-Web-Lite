# Codex Web Lite — implementation specification

Version: 2.0 Go-only design baseline | 2026-11-27 | Status: specification, no implementation yet

## 1. Goals and product boundaries

Build a local, cross-platform GPT-only coding client using Go and the official Codex executable. Keep the native tool loop, sandbox, approvals, history, context and skills in Codex. The user wants the practical capabilities of Codex with their eligible ChatGPT plan and less launcher overhead than `miuuyy/codex-chatgpt-web`.

The reference repository uses a local Responses bridge, Electron browser automation, task-bound tool brokerage, MCP and context handoff. Those patterns are useful for studying reliability, but this project chooses a different, supported transport: official Sign in with ChatGPT (SIWC) + Codex app-server + public Responses API. This avoids needing to translate UI-rendered prose into SSE or tunnel native model tool calls back from a web page. It also means the product is not a clone of that project's web-model picker or Codex desktop GUI, and does not reuse the user's existing ChatGPT conversations. The exact model availability, usage limits, credit use and supported features must come from the official account/runtime; no claim of unlimited or free usage. SIWC eligibility and preview behavior are account-dependent; consult current documentation before implementation.

Modes:
- `chatgpt-plan` (primary): official OAuth consent; eligible inference via public Responses endpoint; native app-server.
- `openai-api` (optional): explicit user selection and API credentials, separate API billing. No automatic fallback. Use documented Codex provider configuration and validate capabilities separately.
- `web-mcp` (optional, independent): user opens ChatGPT Web and manually interacts with an authorized MCP app. Implement only after the core is validated; keep this in scope as a distinct optional mode, and report blocked account-dependent capabilities. It is not the native model backend; the user-facing chat stays in the browser. Read/write eligibility and tunnel setup depend on account and admin policy. No automatic reading or sending of website messages. Clearly distinguish its tools from native Codex tools.
- `mock` (tests only): deterministic fake auth/app-server/transport. Never available as a production success path.

Non-goals: browser scraping/automation, private endpoints, extracting session cookies, bypassing quotas or approval, replacing the Codex harness, custom shell execution for native tasks, cloning Electron GUI, multi-provider Gemini/Claude, remote SaaS, public unauthenticated MCP, RAG/vector database, Docker/Redis required, custom multi-agent framework. Oh My Pi is the developer agent, not a product runtime dependency.

## 2. Native-first architecture

```text
User CLI (cwl) ─── Local auth/profile manager ─── system browser (OAuth consent only)
     │                           │
     │                     protected credentials
     │                           │
     └── NDJSON JSON-RPC ─── Codex app-server (official executable)
                               │                 │
                         local native tools      │ HTTPS Responses + SSE
                         sandbox / approval      ▼
                         session / skills     api.openai.com/v1
                         child agents         eligible ChatGPT plan

Optional, separate: ChatGPT Web ↔ Secure MCP Tunnel ↔ private scoped MCP tools
```

No loopback Responses proxy is needed in the main path. No second agent planner, tokenizer, tool broker or SSE re-encoder unless pinned upstream evidence shows a necessary gap and an approved design addresses it. The only required listener is the temporary localhost OAuth callback. App-server stdio is private; no public server is started by default. For any required compatibility adapter, preserve original IDs, errors, order, and permissions rather than approximate them. Do not modify built-in Codex config globally; use per-process documented provider overrides. Keep original Codex available unchanged.

## 3. Target repository tree

This is a target layout, not a requirement to create empty files. Merge small modules where clear; do not create duplicate abstractions. The starter package contains only Markdown; implementation must generate the rest.

```text
codex-web-lite/
├── AGENTS.md
├── BUILD_PROMPT.md
├── PROJECT_SPEC.md
├── MIGRATION.md
├── README.md
├── LICENSE
├── THIRD_PARTY_NOTICES.md
├── go.mod
├── go.sum                       # if external dependencies exist
├── .gitignore
├── cmd/
│   ├── cwl/main.go              # executable entry point
│   └── cwl-bench/main.go        # optional developer benchmark tool
├── internal/
│   ├── cli/                     # commands, flags, terminal I/O
│   ├── config/                  # validated settings and OS paths
│   ├── auth/                    # SIWC registration, PKCE, profiles, refresh
│   ├── provider/                # model discovery and explicit provider config
│   ├── codex/                   # executable discovery and process ownership
│   ├── rpc/                     # bounded NDJSON transport and typed protocol
│   ├── session/                 # native thread identity, approvals, event routing
│   ├── state/                   # atomic minimal metadata, locking, retention
│   ├── security/                # redaction, credential isolation, path policy
│   ├── diagnostics/             # doctor, health, typed errors
│   └── mcp/                     # optional manual Web connector; not core path
├── integration/                 # integration and opt-in live Go tests
├── testdata/                    # synthetic protocol fixtures, no secrets
├── docs/
│   ├── UPSTREAM.md
│   ├── PROGRESS.md
│   ├── COMPATIBILITY.md
│   ├── SECURITY.md
│   ├── BENCHMARK.md
│   └── INSTALL.md
└── .github/workflows/ci.yml
```

All new application code, tests, generators and benchmark helpers must be Go. Use Go standard library first: `net/http`, `encoding/json`, `bufio`, `io`, `os/exec`, `context`, `sync`, `crypto/rand`, `testing`, `net/http/httptest`. Use bounded goroutines/channels, explicit ownership and cancellation. Avoid generic frameworks, cgo by default, background daemons and unnecessary abstraction. Use `golang.org/x/oauth2` and a maintained OIDC/JWT validation library only where compatible and justified by official authentication contracts. Never implement custom cryptography. The official SIWC examples may be TypeScript; use them as reference, implement the documented flow in Go. If a mandatory SDK or undocumented contract prevents a supported Go-only solution, mark it BLOCKED; do not add a Node/Bun sidecar or invent an endpoint. Go MCP SDK is `github.com/modelcontextprotocol/go-sdk/mcp`. Pin verified Go toolchain, dependencies and Codex release; use `go.mod` and `go.sum`, no `go get @latest` in reproducible builds. Prefer a single Go executable plus the existing native Codex binary and optional official tunnel binary. Codex and the OS browser are external dependencies, not application source languages. YAML CI, Markdown docs, JSON fixtures and OS install instructions are allowed; no JS/TS/Python/Rust application implementation. No empty directories or placeholder features.

Go engineering gates: `gofmt` (check changed Go files), `go mod tidy` (review diff), `go mod verify`, `go vet ./...`, `go test ./...`, `go test -race ./...` where supported, `go build -trimpath -o bin/cwl ./cmd/cwl` (use `.exe` on Windows). Add bounded fuzz tests for JSON-RPC and input parsing, benchmark hot paths with `go test -bench=. -benchmem`, and verify CGO-disabled builds where supported. Race tests may need cgo on the testing host; this does not make cgo a release dependency. Check native platform execution separately from cross-compilation. Use `context.Context` and timers for cancellation, not sleeping polling loops. Protect pending RPC state and never let renderer backpressure deadlock approval handling. Use OS-specific build-tagged Go files only where needed for secure permissions/process cleanup. Do not load entire transcripts just to display a delta.

## 4. CLI contract (proposed names)

| Command | Expected behavior |
|---|---|
| `cwl --help` | Offline help, no network calls |
| `cwl doctor` | Check Go/Codex version, config, profile state, local capabilities without transmitting code |
| `cwl doctor --live` | Explicit small live diagnostic; warn about usage first |
| `cwl login` | Interactive official browser consent, no scraping; clearly display account/grant |
| `cwl account status` | Redacted selected account/workspace, mode, grant, token expiry |
| `cwl account switch` | Explicit account selection, refresh model list; no ongoing turn migration |
| `cwl logout` | Remove only selected credentials with confirmation; documented remote revoke/management link |
| `cwl models` | Actual account-aware model catalog, not hardcoded access claims |
| `cwl chat --cwd <path> --model <slug>` | Native agent session, streaming text and native approvals |
| `cwl run --cwd <path> --model <slug> <prompt>` | Single native task, truthful exit status; no auto approval |
| `cwl sessions` | Minimal thread index, no fabricated transcripts |
| `cwl resume <local-session-id>` | Validate account, workspace, provider and native thread identity before resuming |
| `cwl usage` | Open official usage/account controls; never guess remaining usage |
| `cwl uninstall` | Explain and remove only owned files/config if explicitly approved; preserve user Codex config |

Final names can change if documented. Prefer `go run ./cmd/cwl` until a tested executable/wrapper exists. `--provider openai-api` must require explicit choice and clear separate-billing indication. Prefer safe defaults: workspace-write only where authorized, native approval policy, no unsandboxed command execution; verify actual flags with pinned schema. Noninteractive run must fail with a clear approval-required result if a user decision is needed, not approve automatically. `--cwd` always canonicalized; reject inaccessible or unapproved workspace. Make Ctrl+C interrupt native turn, with a second explicit termination path if needed, and propagate non-zero exit codes on failure/interrupt.

## 5. Official SIWC and API contract

Consult official docs in `docs/UPSTREAM.md` and recheck version/eligibility before implementation. Register local application with actual stable name; choose persistent per-host opaque ID before first consent. Implement OAuth in Go using a maintained compatible library and the documented registration/PKCE/state/nonce flow (verify exact requirements), verify identity and required grant, securely persist issued client registration (not the dynamic registration placeholder) and associated account/workspace. Validate exact callback origin/state, reject replay, expire callback, close listener. Never import or scrape cookies or reuse other apps' credentials. User must choose account/consent. Login success alone is not proof of inference entitlement. Do not require API key for eligible plan mode. Protect refresh and access tokens; refresh only within authorized profile and single-flight. Do not log or pass secrets in argv; pass token only to the app-server child environment (do not mutate global process env), redact nested errors, and sanitize inherited unrelated secrets. Provide safe logout and official account management/usage links.

Account model listing must use the official public endpoint with the same authorized token used for inference. Keep server ordering and visible entries. The native app-server model catalog may be bundled/cached and is not entitlement proof. Validate selection with successful authorized inference and report unsupported models rather than silently switch model. Use account-supported effort values; do not advertise Web-exclusive Pro/Instant/Extra High unless actually supported by this path. Display plan vs API billing mode at login, model choice and before live request. Respect limits, denied consent, revocation, errors and credits. No alternate accounts/providers on 429/403.

Preview constraints to reverify: public `https://api.openai.com/v1` endpoint; HTTP Responses inference uses streaming, no server-side persistent response storage, input history supplied by client; no HTTP previous-response chaining. Supported local function/custom tool calls differ from hosted tools. Image generation, hosted file search, hosted MCP, code interpreter, native computer-use and Responses `tool_search` are not supported on this route in the reviewed preview docs. Input media and reasoning depend on model. Disable only by supported native configuration; if required protocol cannot be met, mark incompatible. Do not strip or alter native requests in a way that changes security or semantics. Avoid promising compaction parity; validate native compaction and recovery empirically. Direct Responses smoke only if needed, with explicit opt-in; do not reimplement app-server streaming in the product.

## 6. Codex app-server integration

Use `codex app-server --listen stdio://` with documented per-process provider overrides. Official documentation describes a custom `openai_chatgpt_plan` Responses provider, `ACCESS_TOKEN` in the child environment, base URL `https://api.openai.com/v1`, and disabling WebSockets for HTTP. Validate current configuration keys, schema and version against the pinned release. Never modify the official binary or use a private route. The product should invoke the installed official Codex rather than bundle it unless a separate license/version design warrants packaging.

Protocol requirements:
- Spawn executable with argument array (no shell string interpolation), chosen workspace, private pipes, sanitized child env. Treat stdout as framed protocol and stderr as redacted diagnostics. Use UTF-8 streaming decoder, bounded line size and pending requests, handle partial lines, multiple lines, invalid JSON, disconnect, process error and backpressure.
- Send `initialize` with stable app identity matching OAuth attribution, wait for success, then `initialized`. Verify current upstream RPC types including server-initiated requests and notifications; generate or validate schema using supported upstream tooling where available. Do not assume guessed fields.
- Start thread with supported model, approved cwd, sandbox and approval configuration. Persist native thread ID and minimal ownership metadata atomically. Start turn with actual user input (including supported image attachments). Route all events by thread/turn/item identity; render native deltas. Preserve ordering and terminal status. `turn/completed` must be inspected for actual status; interrupted/failed is not success. Do not replay a turn after an ambiguous transport failure; recover status/resume instead.
- Handle server requests for command/file approvals, permissions and user input using exact upstream schemas. Display commands/paths/scope/impact, await explicit decision, deny or fail closed for unknown request types; never auto-grant broad permissions. Handle disconnect and SIGINT without authorizing pending requests. Verify native controls remain enforced.
- Keep native tool execution in app-server. Do not invent a parallel `exec` or `apply_patch` implementation for native tasks. Local native MCP tools, AGENTS.md, skills, Git, build/test and subagents are validated through native behavior. Use only documented configurations for optional capabilities; report unsupported features.
- For expiring tokens: refresh before a new turn where possible; with environment-key setup, restart app-server with renewed child credentials at a safe boundary, initialize again and resume the same thread. Do not restart/replay an active command silently. On mid-turn auth failure, explain recovery and require explicit retry if side effects are uncertain. Never migrate a thread across account/workspace implicitly.

## 7. Session, context and reliability

App-server owns conversation state, context and native compaction. Wrapper index includes local ID, native thread ID, selected provider/account reference, canonical workspace, model, timestamps and terminal status; do not store entire transcripts or raw tool output by default. Use atomic writes and bounded retention; avoid a database unless a measured need appears. Provide clear retention/delete options. No global automatic session reuse. Independent sessions have isolated identities and pending approvals. Limit concurrency to a documented configurable cap (default one active native process in initial release); handle extra requests clearly. Do not use subagent concurrency to evade limits.

Timeouts and cancellation: bounded initialization/RPC waits, signal native interrupt, wait for terminal status and clean exit with bounded escalation. Preserve peer sessions. Avoid idle busy polling. Do not kill processes not owned by this client. Use monotonic timing, typed error categories, bounded retries only for safe idempotent operations, respect Retry-After, no automatic replay of tool side effects. Handle stream truncation, failed/incomplete, unknown event types, broken pipes and refresh races without falsely reporting success. Never print private reasoning or fabricate reasoning traces; display only official exposed summaries/events.

## 8. Optional manual Web MCP mode

Implement this separate optional mode after core acceptance, with its own security and account eligibility gates. Use the current official Go MCP SDK and OpenAI Secure MCP Tunnel, with user-created authorized connector. Validate protocol versions; choose one supported SDK line and pin it. Use SDK-supported stdio or Streamable HTTP; no inbound public port. Expose minimal scoped read-only tools first; user explicitly enables write tools with native or equivalent reviewed approval and enforceable workspace restrictions. Do not expose arbitrary shell by default. Any command execution requires actual sandbox/permission enforcement; path checks alone are not a sandbox. Do not forward unverified requests to arbitrary active Codex sessions. Bind access to authorized workspace, session, expiration and allowed operation; prevent path traversal/symlink escapes, unauthorized cross-task requests and replay. If secure enforcement is not achievable, omit that write/exec feature and report why. Do not claim manual Web mode inherits Codex approvals automatically. No browser automation, DOM extraction, private APIs or automated pasting/sending. Keep this package out of the main startup path. Document connector eligibility and secrets; provide explicit setup/stop, no auto-publication.

## 9. Security and privacy acceptance

Threat model: malicious repository instructions, unsafe model-proposed tool actions, compromised or stale session tokens, account confusion, cross-session RPC mixup, untrusted tool output, path traversal/symlink races, command injection, local callback abuse, unexpected network access, sensitive logs. Respect native sandbox and user approvals; fail closed. Use OS-private auth storage outside source workspace, least privilege, file permissions/ACL, atomic updates and locks; prefer secure OS storage where available and document residual limitations. Avoid raw tokens in logs, test fixtures, command args, Git, telemetry or URL reporting. No hidden telemetry. Clearly tell users that authorized model calls may send selected code/context to OpenAI; do not send project contents in offline diagnostics. Never disable OS security, native sandbox or auth controls for convenience. Report untrusted input as data, not instruction authority.

## 10. Implementation phases and exit gates

0. **Research & pin:** inspect workspace, OMP runtime, installed Codex/Go; pin reference revisions and API docs date, licensing, build platform. Write architecture decision record and compatibility matrix. Do not spend the whole run reading unrelated repo code.
1. **Foundation:** CLI/help, config, error/redaction, private state, version detection, mock process fixture, Go build/test commands, CI. Offline clean build and test pass.
2. **Auth & providers:** official login, profile isolation, model discovery, refresh, explicit API mode; mocked invalid callback/revocation/refresh tests. Create opt-in live auth smoke. Do not require a real login to complete offline phases.
3. **Native RPC & tools:** process lifecycle, framed RPC, initialize, thread/start, turn/start, native approvals, text rendering, interrupt and resume. Mock contract tests plus real Codex smoke using authorized account when provided. Test native code edit, shell, Git and build/test in a disposable fixture workspace, not a real user repo.
4. **Context & intelligence:** native AGENTS.md, Skills, history, continuation, context compaction, supported reasoning/media, subagent delegation. Verify against upstream and live fixtures; do not fake unsupported features. Test repeated turns and exact account/thread ownership; verify no duplicated execution after resume.
5. **Hardening:** cancellation races, refresh restart, backpressure, malformed events, unknown approvals, limits, security, cross-platform handling and recovery. Test failure paths and process cleanup. Add optional manual Web MCP only after core path passes offline security/contract gates; live connector test requires user consent and account access.
6. **Performance & packaging:** reproducible Go build, native Go executable, Windows/macOS/Linux CI, installation and uninstall docs, benchmark idle RSS, peak RSS, startup, latency and CPU against baseline under comparable workload. Do not promise binary portability without running actual platform jobs. Publish no release without authorization.
7. **Final verification:** clean checkout, go mod download, go mod verify, vet/test/build, smoke, license check, compatibility report, redacted logs, final diff review. Mark offline vs live results separately. No fake green checks; document any unavailable account/platform, unsupported preview feature, and exact next command.

## 11. Test and benchmark matrix

| Gate | Minimum evidence |
|---|---|
| Offline reproducibility | Clean module download, go.mod/go.sum, vet, build, unit tests; exit codes |
| OAuth | State/nonce mismatch, invalid callback, expired/revoked grants, separate accounts, concurrent refresh; no token in logs |
| RPC transport | Split UTF-8/NDJSON, coalesced messages, out-of-order responses, malformed frame, EOF, bounded buffer, unknown methods |
| Native tools | Real authorized read/edit/patch/test/Git in isolated fixture, actual diff and tool outcomes |
| Approvals | Deny command/edit, request user input, noninteractive fails closed, unknown request denied |
| Streaming | Text deltas preserved, terminal failure/interrupt handled, no fabricated success |
| Model access | Catalog visibility and actual successful inference; denied/429 stops, no silent fallback |
| Context | Multiple turns and native compaction with sentinel constraints preserved; native thread resume |
| Skills/subagents | Fixture AGENTS.md and selected skill, native delegation when supported, no cross-task context mixing |
| Recovery | Kill/disconnect, refresh at safe boundary, no duplicate command or turn, no peer cancellation |
| Security | Secret redaction, path and scope tests, account mismatch rejected, no global config tampering |
| Optional Web MCP | Correct authorization and scope, replay/expiry/revocation, tunnel private, real connector test only when eligible |
| Platform | Windows x64, Linux x64, macOS arm64 at minimum as target; record exact versions and actual CI/live status |
| Performance | Same hardware/OS/Codex/model/provider/workload where feasible, cold/warm startup, wrapper and total RSS/CPU, repeated runs, p50/p95, baseline limitations |
| Uninstall | Remove only owned state by consent; original Codex config remains unchanged |

Benchmark comparison against author may be unavailable because transport/model and feature scope differ. Report both wrapper overhead and full process tree, explicitly include browser when reference needs it, and note different backends/interaction modes. No invented RAM targets. Set budgets after measuring. Native inference speed is not wrapper speed. Exclude live cost by default; ask before live benchmark. Release report must list tests not executed and reasons; mock success never equals real compatibility.

## 12. Deliverables and finish criteria

Actual Go source + go.mod/go.sum (if dependencies exist); README with tested setup/usage/uninstall; CLI commands; tests and fixtures; threat model; upstream pins/decisions and compatibility matrix; benchmark scripts/results with conditions; progress log; license/notices; CI config. No TODO on critical happy path. Show actual command output summary and remaining blockers. A release with untested platform/live account must be labelled preview or development, not stable. Preserve all user changes. No publication/push without approval. Respond in Vietnamese. The user must be able to reproduce the build from source; provide exact commands verified on the available environment.

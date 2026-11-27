# Codex Web Lite — implementation specification

Version: 3.0 MCP-native baseline | 2026-11-27 | Status: superseded SIWC/inference
baseline; legacy Go components retained but not imported by the product path

## 1. Objective (authoritative)

ChatGPT is the AI reasoning and coding interface. The local Go runtime is only
the **tool server**. Concretely:

- MCP is the primary and exclusive AI-to-tool protocol.
- cwl serves MCP over stdio (local clients, offline checks) and Streamable HTTP
  (ChatGPT web through the operator's public HTTPS endpoint or OpenAI Secure MCP
  Tunnel).
- No Codex inference, no SIWC inference, no Responses API call, no inference API
  key, no provider or account fallback, no scraping, no quota circumvention, no
  VPS, no inbound public port opened by cwl itself.
- Full Go source; local personal execution; Windows first, portable to Linux and
  macOS; GPT only; minimal justified dependencies — currently exactly one
  (official `github.com/modelcontextprotocol/go-sdk`).

`cwl` therefore contains **no model client**. If a task would require a model
call it is out of scope, not silently reimplemented.

Modes:

| Mode | What it is |
|---|---|
| `mcp` (**primary**) | MCP tool server. `--transport stdio` or `--transport http`. Writes and command execution are off unless `--allow-write` / `--allow-exec` is passed. |
| `mcp-probe` | Offline conformance and inventory check: lists the 18 tools over a real in-memory MCP session. |
| legacy `codex-native` | The pre-existing app-server client (`doctor`, `login`, `chat`, `run`, `sessions`, `resume`, `usage`, `uninstall`). It issues inference requests and needs an entitlement. Retained, tested, **never** a fallback for MCP mode, and never imported by `internal/mcpserver` or `internal/workspace` (enforced by a test). |

Non-goals: browser scraping or DOM reading, cookie/token extraction, private or
undocumented endpoints, quota evasion, a Responses proxy, automatic provider
fallback, public unauthenticated MCP, inbound firewall ports, arbitrary
unsandboxed shell, RAG/vector DB, required Docker/Redis, a second agent engine.
## 2. Target architecture (implemented)

```text
ChatGPT web (model reasoning, tool selection, write confirmation)
        │  MCP Streamable HTTP  ·  public HTTPS endpoint or OpenAI Secure MCP Tunnel
        ▼
  cwl mcp --transport http  (loopback only, bearer token, /mcp)
        │
        ├── internal/mcpserver   tools · resources · prompts · progress · cancellation
        └── internal/workspace   path jail · patch check · bounded exec · redaction

Local only, no browser:  mcp client ── stdio ──> cwl mcp --transport stdio
Legacy, not imported:    cwl ── NDJSON ──> official Codex app-server (inference)
```

Rules: cwl holds no model credential. The only secret it owns is the MCP bearer
token (`$CWL_HOME/mcp-token`, 0600, or `CWL_MCP_TOKEN`), generated on first use
and required on every HTTP request. The listener refuses a non-loopback `--addr`
without a token; external reachability is the operator's tunnel or proxy, never
an inbound port cwl opens. Every tool call is jailed to one workspace root and
gated by launch-time policy; the model is untrusted input. See §8.

## 2b. Retained legacy design (codex-native mode)

The 2.0 path stays implemented and tested but is demoted: `cwl` spawns the official
Codex app-server, relays stdio JSON-RPC, renders native events and enforces native
approvals. It is the only mode that performs model inference, and it requires an
entitlement; when SIWC is unavailable the mode is simply unusable, never replaced by
API-key billing. Reasoning for keeping it: transport, approval, redaction, process
ownership and cancellation code is reusable by the Web tool server (§8) and already
has regression coverage.

```text
User CLI (cwl) ─── profile manager ─── system browser (OAuth consent only)
     └── NDJSON JSON-RPC ─── Codex app-server (official executable)
                               │ local native tools, sandbox, approval,
                               │ session, skills, child agents
                               └── HTTPS Responses + SSE (entitlement required)
```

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
│   ├── mcpserver/               # PRIMARY: MCP tools, approval gate, sandbox, transports
│   ├── cli/                     # commands, flags, terminal I/O
│   ├── config/                  # validated settings and OS paths
│   ├── security/                # redaction, credential isolation, path policy
│   ├── state/                   # atomic minimal metadata, locking, retention
│   ├── diagnostics/             # doctor, health, typed errors
│   ├── auth/                    # legacy SIWC flow; retained, unused in Web mode
│   ├── provider/                # legacy model discovery helpers (codex-native only)
│   ├── codex/                   # executable discovery and process ownership
│   ├── rpc/                     # bounded NDJSON transport (legacy)
│   ├── session/                 # native thread identity, approvals (legacy)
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

## 8. MCP mode (primary, implemented)

SDK: `github.com/modelcontextprotocol/go-sdk` v1.8.0, pinned in `go.mod`; the
only external dependency. Transports: `mcp.StdioTransport` and
`mcp.NewStreamableHTTPHandler` (Streamable HTTP, `/mcp`, JSON or SSE response).
ChatGPT documents "SSE and streaming HTTP", so this is the compatible pair.

Primitives:

| Primitive | Implementation |
|---|---|
| Tools | 18 narrowly scoped tools; `readOnlyHint`/`destructiveHint`/`idempotentHint` set per tool because ChatGPT treats tools without a read-only hint as writes |
| Resources | `cwl://workspace/summary`, template `cwl://file{/path*}` |
| Prompts | `review_workspace`, `fix_failing_tests`, `commit_summary` |
| Server instructions | per-session policy summary (root, read-only/write, exec) |
| Capability negotiation | SDK `initialize`; tools/resources/prompts/logging advertised |
| Session lifecycle | Streamable HTTP sessions with a 30-minute idle timeout |
| Cancellation | `notifications/cancelled` cancels the request context; `run_command` runs its tree under that context, so the whole process tree dies. `cancel_operation` is the explicit fallback |
| Progress | `notifications/progress` sent when the host supplies `progressToken` |
| Errors | tool-level `isError` with a redacted message; never a stack trace |
| Transport health | `GET /healthz` (unauthenticated, no state), bearer required on `/mcp` |

Tool set: list_files, read_file, search_files, inspect_symbols, workspace_status,
git_status, git_diff, inspect_patch, apply_patch, write_file, run_command,
run_build, run_tests, discover_skills, read_agents_instructions, session_status,
context_summary, cancel_operation.

Security posture: single-root jail resolved through symlinks; writes require
`--allow-write`; command execution requires `--allow-exec`; child env is an
allowlist (no `CWL_*`, no provider keys); output bounded to 64 KiB with head and
tail kept; 120 s default timeout (hard cap 600 s); patch applied only after
`git apply --check` passes; HTTP requires the bearer token and refuses
non-loopback listeners without one.

Known ceiling: path checks plus opt-in execution are not an OS-level sandbox.
There is no container, no per-command filesystem namespace and no syscall
filter. `ponytail:` upgrade path — bind the exec tool to a Windows AppContainer
or a Linux user namespace once untrusted multi-tenant code must run; until then
the operator's own desktop is the trust boundary.

## 9. Security and privacy acceptance

Threat model: malicious repository instructions, unsafe model-proposed tool actions, compromised or stale session tokens, account confusion, cross-session RPC mixup, untrusted tool output, path traversal/symlink races, command injection, local callback abuse, unexpected network access, sensitive logs. Respect native sandbox and user approvals; fail closed. Use OS-private auth storage outside source workspace, least privilege, file permissions/ACL, atomic updates and locks; prefer secure OS storage where available and document residual limitations. Avoid raw tokens in logs, test fixtures, command args, Git, telemetry or URL reporting. No hidden telemetry. Clearly tell users that authorized model calls may send selected code/context to OpenAI; do not send project contents in offline diagnostics. Never disable OS security, native sandbox or auth controls for convenience. Report untrusted input as data, not instruction authority.

## 10. Implementation phases and exit gates

A. **Compatibility gate (documented, partially blocked).** Official sources read
   and recorded in `docs/COMPATIBILITY.md` §B. Result: ChatGPT **web** connects
   only to remote MCP (public HTTPS or Secure MCP Tunnel); local/stdio is
   expressly unsupported by ChatGPT itself; full MCP is Business/Enterprise/Edu
   with read-and-write, Pro/Plus read-only, Free unlisted. Live entitlement is
   BLOCKED: it needs the operator's account. No silent switch to copy/paste.
B. **Native Go MCP server (done).** stdio and Streamable HTTP, tools, resources,
   templates, prompts, instructions, cancellation, progress, structured errors,
   health endpoint. `go-sdk` v1.8.0.
C. **Coding tool engine (done).** The 18 tools of §8, typed schemas, jail,
   launch-time policy, bounded output, bounded execution, atomic writes.
D. **Reuse (done).** `codex.Process` (private pipes, process group / Windows job
   objects, bounded stderr tail, cancellation), `security.Redact`,
   `config.Resolve`/`WriteFileAtomic`/`Lock`, `diagnostics`. New `Done()` accessor
   only. Legacy inference path archived: not imported by the MCP packages, and a
   test enforces that.
E. **Security (done).** Least privilege by default, allowlisted child env,
   constant-time bearer compare, loopback-only listener without token, symlink
   escape refusal, `git apply --check` before any write, no duplicate execution.
F. **Verification (done offline).** Deterministic local clients: 18-tool
   inventory, path traversal, policy refusal, patch fail-closed, resource reads,
   progress/cancel plumbing, credential-and-endpoint boundary test. Live ChatGPT
   invocation is BLOCKED (account).
G. **Documentation (done).** Spec, compatibility matrix, progress, install,
   security, README updated to the MCP baseline. Account compatibility is stated
   as unverified, never implied.

## 11. Test matrix

| Gate | Evidence | Result |
|---|---|---|
| Offline reproducibility | `go build ./...`, `go vet ./...`, `go test ./...`, `go mod verify` | PASS |
| Tool inventory | `TestToolListShape`: all 18 tools advertised over a real MCP session | PASS |
| Path jail | `TestResolveRefusesEscape`, `TestResolveRefusesSymlinkEscape`, `TestReadToolsAndJail` | PASS |
| Policy gate | `TestWriteDeniedWithoutPolicy`, `TestRunDeniedWithoutPolicy`, `TestWriteToolsRespectPolicy` | PASS |
| Patch safety | `TestApplyPatchFailsClosed` (bad patch rejected, nothing written) | PASS |
| Bounded execution | `TestRunBoundsOutputAndExits`, timeout + tree kill via job objects | PASS |
| Resources/prompts | `TestPromptsAndResources`, template escape refused | PASS |
| Secret hygiene | `TestCleanEnvDropsStateAndTokens` | PASS |
| No inference / no credential | `TestMCPPathHasNoInferenceOrCredentials` | PASS |
| Race detector | `go test -race ./internal/mcpserver/ ./internal/workspace/` | PASS |
| HTTP transport | live smoke: `/healthz` 200, unauth `POST /mcp` 401, authed `initialize` returns capabilities | PASS |
| ChatGPT account compatibility | needs an eligible account and a tunnel/public endpoint | BLOCKED |
| Linux/macOS runtime | cross-build compiles; no runner | BLOCKED |

MCP mode measurements (2026-11-27, same host, `go test -bench`):

| Operation | Cost |
|---|---|
| `workspace.Resolve` (jail check, incl. `EvalSymlinks`) | ~596 µs/op, 66 allocs — one filesystem round trip; this is the per-tool overhead cwl adds |
| MCP tool list over a real in-memory session (18 tools) | dominated by schema build at connect; `mcp-probe` whole process 4.7 s including client+server startup and JSON schema compilation |
| `Cache`/streamable transport | SDK code, not instrumented here |

Live ChatGPT round-trip latency is not measured: it needs an account. The tunnel
service applies a 120 s request deadline, which is why `run_command` defaults to
120 s.
Benchmark comparison against author may be unavailable because transport/model and feature scope differ. Report both wrapper overhead and full process tree, explicitly include browser when reference needs it, and note different backends/interaction modes. No invented RAM targets. Set budgets after measuring. Native inference speed is not wrapper speed. Exclude live cost by default; ask before live benchmark. Release report must list tests not executed and reasons; mock success never equals real compatibility.

## 12. Deliverables and finish criteria

Actual Go source + go.mod/go.sum (if dependencies exist); README with tested setup/usage/uninstall; CLI commands; tests and fixtures; threat model; upstream pins/decisions and compatibility matrix; benchmark scripts/results with conditions; progress log; license/notices; CI config. No TODO on critical happy path. Show actual command output summary and remaining blockers. A release with untested platform/live account must be labelled preview or development, not stable. Preserve all user changes. No publication/push without approval. Respond in Vietnamese. The user must be able to reproduce the build from source; provide exact commands verified on the available environment.

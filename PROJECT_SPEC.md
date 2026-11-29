# Codex Web Lite — implementation specification

Version: 5.0 MCP tool server + local model provider | 2026-11-29 | Supersedes
4.0: adds the native Codex model-provider mode (§1b). 4.0's zero-inference MCP
runtime is unchanged and still enforced by the boundary test.

## 1. Objective (authoritative)

Two halves, deliberately separate:

1. **Tool server (4.0, unchanged).** ChatGPT is the reasoning side; `cwl` only
   exposes tools over MCP. This path contains no model client and no API key.
2. **Model provider (new, opt-in).** `cwl` can also serve Codex CLI/Desktop as an
   OpenAI-compatible **Responses** endpoint whose upstream is a **local**
   inference server (LM Studio or Ollama) already running on this machine. Codex
   keeps its own harness (tools, sandbox, approvals); `cwl` only translates the
   protocol and routes to the model the operator loaded.

- MCP is the exclusive AI-to-tool protocol; the MCP binary contains no model
  client, no inference request, no API key, no provider fallback.
- The provider never calls a hosted API: no OpenAI/Anthropic/Google endpoint, no
  ChatGPT Web session, no credential extraction, no quota evasion. If no local
  backend answers, the provider says so and refuses, rather than substituting.
- `cwl` serves MCP over stdio (local clients, offline checks) and Streamable HTTP
  for ChatGPT web, reached through the operator's public HTTPS endpoint or the
  official OpenAI Secure MCP Tunnel. `cwl` never opens a public interface.
- Every side effect (file write, patch, command) needs both a launch flag and a
  per-call confirmation from the user in the host.
- Full Go source, one third-party module (official
  `github.com/modelcontextprotocol/go-sdk`). Windows first; Linux/macOS build
  from the same tree.

If a task would require a model call in the MCP path it is out of scope, not
reimplemented. Using a ChatGPT subscription as a *model* backend for Codex is
**NOT SUPPORTED**: there is no official interface for it, and the two routes
that exist (consumer-web automation, token extraction) are forbidden by §9.

## 2. Commands

| Command | What it is |
|---|---|
| `cwl mcp` | MCP server. `--transport stdio` (default) or `http` (loopback + bearer token). `--allow-write`, `--allow-exec` open the side-effect tools. |
| `cwl mcp-probe` | Offline conformance check: real in-memory MCP session, lists tools with `readOnlyHint`, optionally invokes one. No network, no account. |
| `cwl tunnel` | Serves the loopback endpoint and supervises the official `tunnel-client` (discovery, `doctor`, health/ready, restart backoff, graceful shutdown, secret-free argv). |
| `cwl doctor` | Offline prerequisite report: build, workspace, token file, tunnel client, tunnel identity, running listener. |
| `cwl provider` | Serves the loopback Responses endpoint (`127.0.0.1:8766/v1`) that Codex selects; upstream is LM Studio/Ollama discovery. |
| `cwl codex install/remove/status/launch/profile` | Writes/removes one `cwl.config.toml` plus a generated catalog in `CODEX_HOME`; launches `codex -p cwl`. Never edits `config.toml`, never reads `auth.json`, never patches a binary. |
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
  cwl provider ── internal/localapi ──► LM Studio :1234 or Ollama :11434
        │                                  (chat/completions, streamed)
        ├── discover  /api/v0/models (LM Studio), /api/tags + /api/show (Ollama)
        ├── convert   Responses ⇄ chat-completions: messages, tool defs, tool calls
        ├── catalog   codex-catalog.json: model_catalog_json Codex must parse
        └── token     DPAPI keystore, constant-time compare, 401 without it
```

- **What is advertised is what was discovered.** Aliases are `cwl-<slug>`; the
  profile pins `cwl-auto`, which resolves to the operator's default (else the
  first) discovered model. An unknown model is `400`, never a quiet redirect.
- **Flat tools only.** The catalog sets `tool_mode: "default"`, so Codex declares
  flat `function` tools; namespaced (code-mode) bundles are flattened to their
  leaf functions and `web_search` is dropped rather than faked.
- **Custom (freeform) tools** such as `apply_patch` are carried as one-string
  functions and unwrapped back to raw text.
- `store: true` is refused: the provider is stateless.
- The instructions Codex uses are its own, taken from `codex debug models
  --bundled`; a short truthful fallback is used when that command is missing.
- Failure is honest: with no backend the catalog reports the reason and requests
  fail; nothing is answered by a stub.

Rules: the only secret `cwl` owns is the MCP bearer token (`$CWL_HOME/mcp-token`,
private dir, or `CWL_MCP_TOKEN`). Tunnel identity (`CWL_TUNNEL_ID`,
`CONTROL_PLANE_API_KEY`) is read from the environment and passed to the child by
name: `env:` reference for the key, `file:` reference for the bearer token, so
neither appears in argv or logs.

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
- No OS sandbox: an approved command runs with the operator's rights.

## 7. Security acceptance

| Requirement | Where |
|---|---|
| No inference, no credential reachable from the binary | `internal/mcpserver/boundary_test.go` (imports + strings + `go list -deps ./cmd/cwl`) |
| Loopback-only listener, constant-time bearer | `internal/mcpserver/transport.go` + tests |
| Approval fails closed | `server_test.go` accept/decline/no-capability cases |
| Jail cannot be escaped | `workspace_test.go` symlink, hardlink, absolute path, credential names |
| Tunnel argv and logs carry no secret | `tunnel_test.go` |
| Token file removed when the run ends | `tunnel_test.go` |
| MCP packages cannot reach the provider package | `boundary_test.go` (`go list -deps` on four tool packages) |
| Provider refuses unknown model, `store:true`, missing/wrong bearer | `internal/localapi/provider_test.go` |
| Install touches only the profile; remove refuses foreign files | `internal/integration/integrate_test.go` |

## 8. Verification gates

`gofmt -l .` empty; `go mod tidy -diff` empty; `go mod verify`; `go vet ./...`;
`go test ./...`; `go test -race ./...` (needs a C toolchain); short fuzz on the
patch and read-window parsers; `CGO_ENABLED=0` cross-builds for linux/amd64 and
darwin/arm64; `cwl mcp-probe --invoke`; HTTP smoke (401, `/healthz`, real
`initialize`); dependency proof on `cmd/cwl`.

Plus the provider gates: converter fuzz (`FuzzBuildChat`), and a real Codex turn
against the real provider (text turn, tool round trip, `codex -p cwl exec`,
`tokens used` reported). That turn used a **stub local backend**: no LM Studio or
Ollama installation exists on this host, so *inference quality* is BLOCKED, while
the protocol is PASS.

Live gates need the operator's account and are reported `BLOCKED`, never `PASS`:
ChatGPT adding the server, plan entitlement, real tunnel, write confirmation in
the host UI, a real local model,

## 9. Non-goals

Browser scraping, cookie or token extraction, private endpoints, quota evasion,
provider fallback, unauthenticated public MCP, inbound firewall ports, an
unsandboxed arbitrary shell, RAG/vector DB, Docker/Redis as requirements, a
second agent engine, reimplementation of the tunnel protocol.

The provider is **not** a hosted-API proxy: it forwards only to a loopback
backend, never to `api.openai.com` or any subscription endpoint, and it holds no
OpenAI credential. Making ChatGPT Web reason for Codex is NOT SUPPORTED (§1).

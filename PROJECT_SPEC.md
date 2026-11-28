# Codex Web Lite — implementation specification

Version: 4.0 zero-inference MCP runtime | 2026-11-27 | Supersedes 3.0: the
legacy SIWC/inference code is gone from `main` (archived on the local branch
`legacy/siwc-inference` at `20fd67d`).

## 1. Objective (authoritative)

ChatGPT is the only model. The local Go process is only the **tool server**:

- MCP is the exclusive AI-to-tool protocol; `cwl` contains no model client, no
  inference request, no API key, no provider fallback.
- `cwl` serves MCP over stdio (local clients, offline checks) and Streamable HTTP
  for ChatGPT web, reached through the operator's public HTTPS endpoint or the
  official OpenAI Secure MCP Tunnel. `cwl` never opens a public interface.
- Every side effect (file write, patch, command) needs both a launch flag and a
  per-call confirmation from the user in the host.
- Full Go source, one third-party module (official
  `github.com/modelcontextprotocol/go-sdk`). Windows first; Linux/macOS build
  from the same tree.

If a task would require a model call it is out of scope, not reimplemented.

## 2. Commands

| Command | What it is |
|---|---|
| `cwl mcp` | MCP server. `--transport stdio` (default) or `http` (loopback + bearer token). `--allow-write`, `--allow-exec` open the side-effect tools. |
| `cwl mcp-probe` | Offline conformance check: real in-memory MCP session, lists tools with `readOnlyHint`, optionally invokes one. No network, no account. |
| `cwl tunnel` | Serves the loopback endpoint and supervises the official `tunnel-client` (discovery, `doctor`, health/ready, restart backoff, graceful shutdown, secret-free argv). |
| `cwl doctor` | Offline prerequisite report: build, workspace, token file, tunnel client, tunnel identity, running listener. |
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

## 8. Verification gates

`gofmt -l .` empty; `go mod tidy -diff` empty; `go mod verify`; `go vet ./...`;
`go test ./...`; `go test -race ./...` (needs a C toolchain); short fuzz on the
patch and read-window parsers; `CGO_ENABLED=0` cross-builds for linux/amd64 and
darwin/arm64; `cwl mcp-probe --invoke`; HTTP smoke (401, `/healthz`, real
`initialize`); dependency proof on `cmd/cwl`.

Live gates need the operator's account and are reported `BLOCKED`, never `PASS`:
ChatGPT adding the server, plan entitlement, real tunnel, write confirmation in
the host UI.

## 9. Non-goals

Browser scraping, cookie or token extraction, private endpoints, quota evasion, a
Responses proxy, provider fallback, unauthenticated public MCP, inbound firewall
ports, an unsandboxed arbitrary shell, RAG/vector DB, Docker/Redis as
requirements, a second agent engine, reimplementation of the tunnel protocol.

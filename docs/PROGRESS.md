# Implementation progress — MCP-native edition

Status: **Phase A–G executed.** The MCP tool server builds, vets, tests and
passes the race detector on Windows; the HTTP transport passed a live local
smoke. Live ChatGPT invocation is **BLOCKED on the operator's account** (see
`docs/COMPATIBILITY.md` §B). Last updated 2026-11-27.

## Resume instructions

Read `AGENTS.md`, `PROJECT_SPEC.md` (v3.0), `docs/COMPATIBILITY.md` §B, then this
file. The product path is `internal/mcpserver` + `internal/workspace`, reached by
`cwl mcp`. Everything under `internal/auth`, `internal/session`, `internal/rpc`
and the `login`/`chat`/`run` commands is the retained legacy `codex-native`
path — do not extend it, and never import it from the MCP packages.

## Phase table

| Phase | State | Evidence |
|---|---|---|
| A Compatibility gate | DONE (docs), BLOCKED (live) | Official docs read 2026-11-27 and summarised in `docs/COMPATIBILITY.md` §B: ChatGPT web takes only remote MCP (public HTTPS or Secure MCP Tunnel); local/stdio explicitly unsupported by ChatGPT; full MCP = Business/Enterprise/Edu, Pro/Plus read-only, Free unlisted. Entitlement not testable without the operator's account |
| B Native Go MCP server | DONE | `internal/mcpserver`: stdio + Streamable HTTP, 18 tools, 2 resources incl. a template, 3 prompts, server instructions, progress, cancellation, tool-level errors, `/healthz`. Go SDK v1.8.0 |
| C Coding tool engine | DONE | `internal/workspace`: root jail, line-window reads, regex search, Go symbol outline, `git apply --check` then apply, bounded exec with tree kill, allowlisted child env |
| D Reuse | DONE | `codex.Process` reused for commands (one new `Done()` accessor); `security.Redact`; `config.Resolve`/`WriteFileAtomic`; `diagnostics` untouched. Legacy inference archived behind an import boundary test |
| E Security | DONE | Defaults read-only; `--allow-write`/`--allow-exec`; constant-time bearer compare; loopback enforcement; symlink escape refusal |
| F Verification | DONE (offline) | `go build ./...`, `go vet ./...`, `go test ./...`, `go test -race` on the new packages, `mcp-probe`, live HTTP smoke |
| G Documentation | DONE | `PROJECT_SPEC.md` v3.0, `README.md`, `docs/COMPATIBILITY.md`, `docs/INSTALL.md`, `docs/SECURITY.md`, this file |

## Current environment

- OS/architecture: Windows 10.0.26100, amd64
- Go: go1.27.4 windows/amd64 at `D:\tools\go\bin\go.exe` (outside `PATH`)
- SDK: `github.com/modelcontextprotocol/go-sdk` v1.8.0 (only module)
- ChatGPT: no account action taken; `tunnel-client` not installed
- Codex CLI 0.172.0 still installed, used only by the legacy path

## Execution log

| Date | Action | Command | Result |
|---|---|---|---|
| 2026-11-27 | Module add | `go get github.com/modelcontextprotocol/go-sdk@v1.8.0`; `go mod tidy` | added; `go` directive moved to 1.25.0 (SDK floor) |
| 2026-11-27 | Static analysis | `go vet ./...` | exit 0 |
| 2026-11-27 | Unit tests | `go test -count=1 ./...` | exit 0 — 10 packages `ok` (incl. new `mcpserver`, `workspace`) |
| 2026-11-27 | Race detector | `CGO_ENABLED=1 CC='D:\tools\mingw\mingw64\bin\gcc.exe' go test -race ./internal/mcpserver/ ./internal/workspace/` | exit 0 |
| 2026-11-27 | Tool inventory | `bin/cwl.exe mcp-probe --root .` | 18 tools, 13 read-only, workspace `D:\codex-web-lite` |
| 2026-11-27 | HTTP smoke | `cwl mcp --transport http --addr 127.0.0.1:8799` then curl | `/healthz` 200; unauth `POST /mcp` → 401; authed `initialize` → capabilities tools/resources/prompts/logging |
| 2026-11-27 | Build | `go build -trimpath -o bin/cwl.exe ./cmd/cwl` | exit 0 |
| 2026-11-27 | Live ChatGPT invocation | not run | BLOCKED: needs an eligible account plus a tunnel or public HTTPS endpoint |
| 2026-11-27 | Linux/macOS runtime | cross-build only | BLOCKED: no runner on this host |

## Blocked rows (never reported as PASS)

| # | Step | Needs |
|---|---|---|
| 1 | Add the server at `chatgpt.com/plugins` | an account whose plan permits custom MCP |
| 2 | Confirm ChatGPT can list 18 tools | step 1 |
| 3 | Confirm `read_file`/`list_files` return real output | step 1 |
| 4 | Confirm write confirmation appears for `apply_patch`/`write_file` | step 1 + a plan allowing write tools |
| 5 | Confirm `run_tests` streams a bounded result | step 1 + `--allow-exec` |
| 6 | Secure MCP Tunnel end-to-end | Platform org, tunnel, `tunnel-client`, runtime key |
| 7 | Progress notifications reach the host | a host that sends a `progressToken` |

## Decisions

- ChatGPT is the only model. `cwl` never sends a prompt anywhere.
- MCP is the only AI-to-tool protocol; no custom HTTP API, no copy/paste mode.
- Read-only by default; writes and execution are explicit launch flags, because
  path checks alone are not a sandbox.
- One dependency (the official Go MCP SDK). Everything else is stdlib.
- The legacy inference path stays built and tested but is unreachable from the
  MCP product and guarded by an import test.
- Tool annotations are set explicitly: ChatGPT treats a tool without
  `readOnlyHint` as a write action.

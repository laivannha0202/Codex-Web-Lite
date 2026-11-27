# Implementation progress — zero-inference MCP runtime (MCP-2)

Status: product path is pure MCP over stdio/HTTP, with the official tunnel
supervised. All offline gates pass; live ChatGPT and live tunnel gates are
BLOCKED on the operator's account. Last updated 2026-11-27.

## Resume instructions

Read `AGENTS.md`, `PROJECT_SPEC.md` (v4.0), `docs/COMPATIBILITY.md` §B, then this
file. The product path is `cmd/cwl` → `internal/cli` → `internal/mcpserver` +
`internal/workspace` + `internal/tunnel` + `internal/proc`. The SIWC/inference
code lives only on the local branch `legacy/siwc-inference` (`20fd67d`); `main`
does not import it, and `TestProductPathHasNoInferenceOrCredentials` proves it.

## Phase table

| Phase | State | Evidence |
|---|---|---|
| MCP-1 MCP server + tool engine | DONE | `internal/mcpserver` (19 tools, 2 resources, 3 prompts), `internal/workspace` on `os.Root` |
| MCP-2a Zero inference in the binary | DONE | legacy packages `git rm`-ed from `main`; `go list -deps ./cmd/cwl` shows only `internal/{config,security,proc,workspace,mcpserver,tunnel,cli}`; boundary test green |
| MCP-2b Process extraction | DONE | `internal/proc`: tree kill (job object / process group), bounded stderr, `ChildEnv` allowlist |
| MCP-2c Per-action approval | DONE | SEP-2322 multi round-trip elicitation: first call returns `inputRequests`, retry carries the answer; decline or no capability ⇒ `isError`, no side effect |
| MCP-2d HTTP hardened | DONE | loopback-only, constant-time bearer, 16 MiB body cap, header/idle timeouts, `/healthz` without secrets |
| MCP-2e Official tunnel integration | DONE (offline) | `internal/tunnel`: discovery, secret-free argv (`env:`/`file:`), `doctor`, health/ready split, restart backoff, token file removed at exit; proven with a Go-built fake client |
| MCP-2f CLI | DONE | `mcp`, `mcp-probe`, `tunnel`, `doctor`, `version`, `help` in `internal/cli` |
| MCP-2g Verification | DONE (offline) | commands and exit codes below |
| MCP-2h Docs | DONE | this file, `PROJECT_SPEC.md` v4.0, `README.md`, `docs/{COMPATIBILITY,SECURITY,INSTALL,BENCHMARK,UPSTREAM}.md`, `THIRD_PARTY_NOTICES.md`, CI |

## Current environment

- Windows 10.0.26100 amd64; Go 1.27.4 at `D:\tools\go\bin\go.exe` (not on PATH)
- mingw-w64 gcc 16.2.0 at `D:\tools\mingw\mingw64\bin\gcc.exe` (race gate only)
- One module: `github.com/modelcontextprotocol/go-sdk` v1.8.0
- `tunnel-client`: not installed here; no Platform org/tunnel id; no ChatGPT
  account action taken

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
| 4 | `run_tests` end to end from a chat | step 1 + `--allow-exec` |
| 5 | Secure MCP Tunnel end to end | Platform org, tunnel id, runtime API key, installed `tunnel-client` |
| 6 | Progress notifications received | a host that sends a `progressToken` |

## Known gaps

- No OS sandbox: `os.Root` confines paths, not an approved command's rights.
- The tunnel supervisor is proven against a fake client that mimics
  `/healthz`+`/readyz`; the real client's flag surface is taken from its source
  and is not exercised here.
- Fuzz runs are short (10 s each), not a proof.

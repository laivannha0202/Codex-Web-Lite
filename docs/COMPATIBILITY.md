# Compatibility matrix — MCP-native runtime

Tested environment: Windows 10.0.26100, amd64, Go 1.27.4 (module `go 1.25.0`),
`github.com/modelcontextprotocol/go-sdk` v1.8.0. Upstream docs read 2026-11-27:
`developers.openai.com/plugins/deploy/connect-chatgpt`,
`developers.openai.com/api/docs/guides/custom-mcp-server`,
`developers.openai.com/api/docs/guides/secure-mcp-tunnels`,
`help.openai.com/en/articles/12584461`.

Status values: `PASS` (verified by a run in this session), `BLOCKED` (needs an
account, credential or platform I do not have), `NOT SUPPORTED` (deliberately
absent).

## A. What cwl implements (local, verified here)

| Capability | Evidence | Status |
|---|---|---|
| MCP server on stdio | `cwl mcp` + `internal/mcpserver.TestToolListShape` (18 tools over real MCP sessions) | PASS |
| MCP server on Streamable HTTP | `internal/mcpserver.ServeHTTP`; live probe: `/healthz` 200, unauthenticated `POST /mcp` 401, authorized `initialize` returned capabilities | PASS (local) |
| Tools | 18: list_files, read_file, search_files, inspect_symbols, workspace_status, git_status, git_diff, inspect_patch, apply_patch, write_file, run_command, run_build, run_tests, discover_skills, read_agents_instructions, session_status, context_summary, cancel_operation | PASS |
| Resources | `cwl://workspace/summary`, template `cwl://file{/path*}` (`TestPromptsAndResources`) | PASS |
| Prompts | `review_workspace`, `fix_failing_tests`, `commit_summary` | PASS |
| Capability negotiation | SDK handles `initialize`; capabilities advertise tools, resources, prompts, logging (curl `initialize` output) | PASS |
| Progress notifications | emitted when the host sends a `progressToken` (`progress()` in every long tool) | PASS (implementation; host delivery BLOCKED) |
| Cancellation | protocol `notifications/cancelled` → context cancel → child process tree killed (`codex.Process`); `cancel_operation` is the explicit fallback | PASS |
| Structured errors | `toolError` returns `isError` with a redacted message (policy refusals, path escapes) | PASS |
| Tool annotations | `readOnlyHint`, `destructiveHint`, `idempotentHint`, `openWorldHint` set per tool; probe prints them | PASS |
| Path jail | `workspace.Resolve` refuses `..`, absolute outside paths and symlink escapes (`TestResolveRefusesEscape`, `TestResolveRefusesSymlinkEscape`) | PASS |
| Write/exec off by default | `--allow-write` / `--allow-exec`; without them the tools return `denied by workspace policy` (`TestWriteToolsRespectPolicy`) | PASS |
| Bounded execution | 120 s default timeout (max 600), 64 KiB output with head+tail, whole process tree terminated (`TestRunBoundsOutputAndExits`, Windows job objects) | PASS |
| Secret hygiene | child env built from an allowlist, no `CWL_*` or provider keys (`TestCleanEnvDropsStateAndTokens`); results redacted | PASS |
| No inference / no credential | `internal/mcpserver/boundary_test.go` forbids imports of `internal/auth`/`internal/session` and any inference endpoint string in the MCP path | PASS |

## B. Host-side reality (not verifiable from this machine)

| Capability | Official statement | Status |
|---|---|---|
| Custom MCP server in ChatGPT **web** | Add at `chatgpt.com/plugins` → *Add custom MCP server*; public HTTPS endpoint or Secure MCP Tunnel | `BLOCKED` — needs an eligible account; not tested here |
| Transport accepted by ChatGPT | "SSE and streaming HTTP" — Streamable HTTP at `/mcp` is what cwl serves | `BLOCKED` — implementation ready, host call unverified |
| Local/stdio MCP from ChatGPT web | Not supported. "Can I connect to a local MCP server? Not directly. … use Secure MCP Tunnel." | `NOT SUPPORTED` (by OpenAI) |
| ChatGPT desktop local MCP | Desktop/Codex/IDE clients share Codex host MCP config (`learn.chatgpt.com/docs/extend/mcp`); that is the **Codex harness**, i.e. an inference path this product deliberately does not use | `NOT SUPPORTED` for this product's boundary |
| Plan entitlement | Full MCP for **Business / Enterprise / Edu**; Pro/Plus: "can connect custom MCP servers with read/fetch permissions"; Free: not listed | `BLOCKED` — account-dependent, evidence required per account |
| Write tools on Plus/Pro | Write actions are described for Business/Enterprise; read-only custom MCP for Pro | `BLOCKED` |
| Secure MCP Tunnel | Requires a `tunnel_id` from Platform tunnel settings and a runtime API key for `tunnel-client`; tunnel must be associated with the ChatGPT workspace | `BLOCKED` — needs a Platform org + API key, i.e. account setup |
| Public HTTPS endpoint alternative | A public HTTPS MCP endpoint is required for submission; dev tunnels (e.g. any HTTPS forwarder) are accepted for testing | `BLOCKED` — needs operator network setup |
| Write confirmation | ChatGPT confirms write actions; it honours `readOnlyHint`, and tools without it are treated as writes | `BLOCKED` — host behaviour, unverified |
| Progress notifications delivered to host | Optional in the spec (`progressToken`) | `BLOCKED` — ChatGPT does not document emitting one |

## C. Native Codex functionality that requires model inference

These are `NOT SUPPORTED` in MCP mode by design. They live in the retained
`codex-native` code (`internal/session`, `internal/rpc`, `internal/auth`) which
the MCP product does not import:

| Native feature | Why it needs inference |
|---|---|
| Conversation state, compaction, planning | The app-server model owns them |
| Automatic tool orchestration (model-driven multi-step edits) | The model decides the calls — in MCP mode *ChatGPT* decides instead |
| Skills/subagent delegation | Native harness runs them inside a turn |
| Streaming model deltas, reasoning summaries | Produced by the model endpoint |

## D. Manual vs automated workflow

| Workflow | Automation | Status |
|---|---|---|
| ChatGPT web → MCP → local tools | Automated tool calls; ChatGPT selects tools from the `@`-mentioned plugin | `BLOCKED` (account) |
| Operator runs `cwl mcp --transport stdio` inside an MCP-capable local client (e.g. MCP Inspector) | Automated, no account needed | PASS (can be exercised with any client; the SDK probe already drives a real session) |
| Manual copy/paste of tool results into ChatGPT | Fully manual | Available, **not** the product path and not implemented as a mode |
| Codex app-server inference (`cwl chat`, `cwl run`) | Automated but requires entitlement and issues inference requests | PASS (offline tests), BLOCKED (live) — legacy, unused by MCP |

## E. Platform

| Platform | Build | Runtime |
|---|---|---|
| Windows amd64 | PASS (`go build -trimpath -o bin/cwl.exe ./cmd/cwl`) | PASS (`mcp-probe`, HTTP smoke, race detector) |
| Linux amd64 | PASS cross-build (`GOOS=linux go build ./...`) | BLOCKED — no runner |
| macOS arm64 | PASS cross-build | BLOCKED — no runner |

## F. Not executed

Live ChatGPT tool invocation, Secure MCP Tunnel, OAuth-protected MCP, and any
Free/Plus/Pro/Business entitlement check. Each needs an account action by the
operator; none is claimed as working.

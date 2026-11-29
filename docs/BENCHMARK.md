# Benchmark methodology and results

Measured on this host; nothing extrapolated. Host: Windows 10.0.26100,
i9-8950HK, amd64, Go 1.27.4, `-trimpath -ldflags="-s -w"` build, CGO off
except for the race gate.

## What is measured and how to reproduce

| Metric | Method | Command |
|---|---|---|
| Cold start | process spawn to first `/healthz` 200, fresh `CWL_HOME` | `cwl ui --addr 127.0.0.1:8903 --open=false` + poll |
| Idle cost | RSS and handle count of the dashboard process with no connection started | `Get-Process cwl` |
| Dashboard latency | 15 sequential GETs per endpoint on a signed-in session | Python `urllib` loop against `127.0.0.1:8903` |
| MCP latency | 50 sequential Streamable HTTP calls, no session id (stateless) | Python `urllib` POST to `127.0.0.1:8765/mcp` with bearer |
| Stop latency | `/api/stop` wall clock until the port is released | timestamped POST |
| Per-call path cost | `BenchmarkResolve` | `go test -run=NONE -bench=BenchmarkResolve -benchmem ./internal/workspace/` |
| Parser robustness | `FuzzPatchPaths`, `FuzzReadFileWindow` | `go test -run=NONE -fuzz=FuzzPatchPaths -fuzztime=10s ./internal/workspace/` |
| Provider relay cost | 5 sequential `POST /v1/responses` (SSE drained) against a loopback stub standing in for the account; minimum and mean | Python `urllib` against `127.0.0.1:8766` with the bearer |
| Provider catalog cost | 10 sequential `GET /v1/models` (account list cached) | same loop |
| CLI startup | `cwl version`, `cwl codex profile` — 5 runs, minimum | `time.perf_counter` around `subprocess.run` |

## Results (2026-11-29, audit cycle)

| Metric | Value |
|---|---|
| Release binary | 10 678 272 bytes stripped (`-s -w`), 15 560 192 unstripped |
| Cold start to `/healthz` 200 | 92 ms |
| Idle dashboard process | 11.6 MB RSS, 137 handles |
| `/app.js`, `/style.css` | 0.66 / 0.77 ms |
| `/api/status`, `/api/settings` | 0.68 / 1.69 ms |
| `/api/tools` (real MCP session, 19 tools) | 4.9 ms |
| `/api/diagnostics` | 12.3 ms |
| MCP `tools/list` | 1.27 ms |
| MCP `workspace_status` | 0.91 ms |
| MCP `list_files` depth 2 | 0.89 ms |
| `/api/stop` | 13–15 ms |
| `BenchmarkResolve` | 165–193 ns/op, 24 B/op, 2 allocs/op |
| `FuzzPatchPaths` | 1 726 413 execs / 10 s, no crasher |
| `FuzzReadFileWindow` | 320 951 execs / 10 s, no crasher |
| Provider text turn (handoff, one push) | measured by `TestTextHandoffRoundTrip`; the cost is one 100 ms poll tick plus the JSON render |
| Provider tool-call turn | `TestToolCallBecomesAFunctionCall`; one poll tick, no model latency |
| Provider `GET /v1/models` | fixed two-row catalog, no I/O |
| `cwl version` / `cwl codex profile` | 12 ms / 16 ms |
| `cwl mcp-probe --invoke` | 19 ms |
| Codex turn overhead (historical: earlier local-backend build, labelled stub) | 2.05 s wall for a tool round trip, provider share ~2 ms; kept as the previous build's record, not a claim about the handoff |

## Notes

- The provider measures **routing overhead only**: cwl renders the prompt and
  polls the task board every 100 ms. Wall-clock for a real turn is dominated by
  the operator typing and sending in their own chat, which is not a cwl cost and
  is not claimed as a speed figure.

- Every MCP call is a fresh HTTP POST with no session id: stateless Streamable
  HTTP costs no handshake per call beyond `initialize` being repeated by hosts
  that need it.
- The transport cost is the SDK's; what cwl adds per call is path resolution,
  redaction and, for commands, one process spawn.
- The command budget (110 s default, 115 s cap) sits under the tunnel's 120 s
  request deadline, so a slow build is cut off by cwl before the tunnel drops
  the call.
- Not measured: tunnel overhead and a real end-to-end Codex turn through the
  handoff. Both need a live tunnel and the Codex binary on this host; no number
  is claimed.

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

## Notes

- Every MCP call is a fresh HTTP POST with no session id: stateless Streamable
  HTTP costs no handshake per call beyond `initialize` being repeated by hosts
  that need it.
- The transport cost is the SDK's; what cwl adds per call is path resolution,
  redaction and, for commands, one process spawn.
- The command budget (110 s default, 115 s cap) sits under the tunnel's 120 s
  request deadline, so a slow build is cut off by cwl before the tunnel drops
  the call.
- Not measured: real ChatGPT round-trip latency and tunnel overhead. Both need
  an eligible account and a live tunnel; no number is claimed.

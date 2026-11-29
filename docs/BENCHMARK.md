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
| Provider passthrough cost | 5 sequential `POST /v1/responses` (SSE drained) against a stub backend on the same machine; minimum and mean | Python `urllib` against `127.0.0.1:8766` with the bearer |
| Provider catalog cost | 10 sequential `GET /v1/models` (cached discovery) | same loop |
| Provider converter robustness | `FuzzBuildChat` | `go test -run=NONE -fuzz=FuzzBuildChat -fuzztime=20s ./internal/localapi/` |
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
| Provider text turn (stub backend, 2 chunks) | 2.5 ms min / 6.3 ms mean, whole SSE read |
| Provider tool-call turn | 2.2 ms min / 2.7 ms mean |
| Provider `GET /v1/models` (cache hit) | 0.5 ms min / 0.6 ms mean |
| `FuzzBuildChat` | 1 030 823 execs / 21 s, no crasher |
| `cwl version` / `cwl codex profile` | 12 ms / 16 ms |
| `cwl mcp-probe --invoke` | 19 ms |
| Codex turn overhead (real Codex, stub backend) | Codex reported `tokens used 220`; the tool round trip completed in 2.05 s wall, of which the provider contributed ~2 ms |

## Notes

- The provider numbers measure **passthrough overhead only**: the stub backend
  answers instantly, so the figures exclude real model latency. With a real LM
  Studio or Ollama model the provider's share stays in the same low-millisecond
  range; no measurement of real inference was possible on this host.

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

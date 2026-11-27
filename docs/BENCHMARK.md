# Benchmark methodology and results

Measured on this host; nothing extrapolated. Host: Windows 10.0.26100,
i9-8950HK, amd64, Go 1.27.4, `-trimpath` build, CGO off except for the race gate.

## What is measured and how to reproduce

| Metric | Method | Command |
|---|---|---|
| Cold start | 15 sequential `cwl version` runs, wall clock | `bin\cwl.exe version` in a timing loop |
| Per-call path cost | `BenchmarkResolve`: `Relative` on a temp workspace, 3 runs | `go test -run=NONE -bench=BenchmarkResolve -benchmem ./internal/workspace/` |
| Protocol round trip | `mcp-probe --invoke workspace_status` (real MCP session, in-memory transport) | `bin\cwl.exe mcp-probe --invoke workspace_status` |
| Parser robustness | `FuzzPatchPaths`, `FuzzReadFileWindow` | `go test -run=NONE -fuzz=FuzzPatchPaths -fuzztime=10s ./internal/workspace/` |

## Results (2026-11-27, MCP-2)

| Metric | Value |
|---|---|
| `cwl version` cold start | min 11.5 ms, median 12.5 ms, max 18.9 ms (15 runs) |
| `BenchmarkResolve` | 165–193 ns/op, 24 B/op, 2 allocs/op (3 runs) |
| Probe of 19 tools + 1 invocation | ~0.3 s wall clock, dominated by process start |
| `FuzzPatchPaths` | 1 726 413 execs / 10 s, 121 corpus entries, no crasher |
| `FuzzReadFileWindow` | 320 951 execs / 10 s, 14 corpus entries, no crasher |

## Notes

- The transport cost is the SDK's; what cwl adds per call is path validation,
  redaction and, for commands, one process spawn.
- The command budget (110 s default, 115 s cap) is chosen under the tunnel's
  120 s request deadline, so a slow build is cut off by cwl before the tunnel
  drops the call.
- Not measured: real ChatGPT round-trip latency and tunnel overhead; both need a
  live account and tunnel, so no number is claimed.

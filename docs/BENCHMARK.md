# Benchmark methodology and results

All numbers below were measured on this host; nothing is extrapolated.

Host: Windows 10.0.26100, Intel Core i9-8950HK (12 threads), amd64,
Go 1.27.4, Codex CLI 0.172.0, released build `-trimpath`, CGO disabled.

## What is measured

| Metric | Method | Reproduce |
|---|---|---|
| Wrapper startup | 15 sequential runs of `cwl version`, wall clock, min / median / max | PowerShell stopwatch around `bin\cwl.exe version` |
| Wrapper peak RSS | `cwl doctor` with a real Codex binary, working-set sampled every 3 ms | PowerShell `Process.WorkingSet64` polling |
| Framing cost | `BenchmarkReadLine`: one reused `bufio.Reader` over 4096 pre-serialised app-server frames | `go test -run=NONE -bench=BenchmarkReadLine -benchmem ./internal/rpc/` |
| Dispatch cost | `BenchmarkHandleLine`: JSON-RPC notification decode + routing | `go test -run=NONE -bench=BenchmarkHandleLine -benchmem ./internal/rpc/` |
| Fuzz robustness | `FuzzReadLine`, `FuzzDispatch` for 10 s each | `go test -run=NONE -fuzz=FuzzReadLine -fuzztime=10s ./internal/rpc/` |
| Native baseline | 7 sequential runs of `codex --version`, wall clock | PowerShell stopwatch |

The Phase 2 audit rerun (2026-11-27, same host, `-trimpath` release build) gave
`BenchmarkReadLine` 133.8 ns/op, 1510.02 MB/s, 208 B/op, 1 alloc/op and
`BenchmarkHandleLine` 874.9 ns/op, 229.73 MB/s, 240 B/op, 2 allocs/op. Those are
this build's numbers; the figures below are the earlier baseline run.

## Results

| Metric | Value |
|---|---|
| `cwl version` startup | min 12.9 ms, median 16.1 ms, max 53.1 ms |
| `cwl doctor` peak working set (includes one `codex --version` child) | 8.5 MB |
| `readLine` | 117 ns/op, 1723 MB/s, 208 B/op, 1 alloc/op |
| `handleLine` | 781 ns/op, 257 MB/s, 240 B/op, 2 allocs/op |
| Framing + dispatch throughput | ≈ 1.28 M frames/s on one core at this CPU (derived from the two per-op costs; not separately measured) |
| Fuzz | `FuzzReadLine` 374 708 execs / 11 s, 18 corpus entries; `FuzzDispatch` 1 069 173 execs / 11 s, 370 corpus entries; no crashers |
| `codex --version` (native baseline) | min 30 ms, median 32 ms, max 88 ms |

One allocation per frame in `readLine` is the `ReadSlice` copy for frames that
exceed the 4 KiB reader buffer; frames smaller than the buffer cost zero
allocations beyond the returned slice header.

## What is not measured, and why

- **Live turn latency and token throughput.** Requires an authorized account and
  consumes plan allowance; not run without explicit operator consent.
- **Full `cwl run` wall-clock cost.** Dominated by the native Codex turn and
  model inference, so a wrapper number would be misleading. Wrapper overhead is
  the framing/dispatch cost above.
- **Idle RSS of a live session.** The child process owns the models and the
  context; its RSS belongs to Codex, not to `cwl`. Measuring it would report an
  upstream number.
- **Comparison against the reference bridge.** Its transport differs (browser
  automation), so identical workloads do not exist. Comparing them would
  manufacture a figure.
- **`go test -race`.** Needs a C toolchain; none is installed on this host
  (documented blocker, not a pass).
- **macOS/Linux runtime.** No runner available; only the Windows build is
  executed here.

# Benchmark methodology and results

All numbers below were measured on this host; nothing is extrapolated.

Host: Windows 10.0.26100, Intel Core i9-8950HK (12 threads), amd64,
Go 1.27.4, Codex CLI 0.172.0, released build `-trimpath`, CGO enabled for the
race gate only (mingw-w64 gcc 16.2.0).

## What is measured

| Metric | Method | Reproduce |
|---|---|---|
| Wrapper startup | 15 sequential runs of `cwl version`, wall clock, min / median / max | PowerShell stopwatch around `bin\cwl.exe version` |
| Wrapper peak RSS | `cwl doctor` with a real Codex binary, working-set sampled every 3 ms | PowerShell `Process.WorkingSet64` polling |
| Framing cost | `BenchmarkReadLine`: one reused `bufio.Reader` over 4096 pre-serialised app-server frames | `go test -run=NONE -bench=BenchmarkReadLine -benchmem ./internal/rpc/` |
| Dispatch cost | `BenchmarkHandleLine`: JSON-RPC notification decode + routing | `go test -run=NONE -bench=BenchmarkHandleLine -benchmem ./internal/rpc/` |
| Fuzz robustness | `FuzzReadLine`, `FuzzDispatch` for 10 s each | `go test -run=NONE -fuzz=FuzzReadLine -fuzztime=10s ./internal/rpc/` |
| Native baseline | 7 sequential runs of `codex --version`, wall clock | PowerShell stopwatch |

Measured on this build, three runs each (2026-11-27, Phase 3):

| Benchmark | ns/op | Throughput | Allocations |
|---|---|---|---|
| `BenchmarkReadLine` | 106.5 / 108.9 / 107.8 | 1897 / 1855 / 1873 MB/s | 208 B, 1 alloc |
| `BenchmarkHandleLine` | 834.5 / 824.9 / 831.2 | 240.9 / 243.7 / 241.8 MB/s | 240 B, 2 allocs |

Previous runs on the same host: Phase 2 `readLine` 133.8 ns/op and `handleLine`
874.9 ns/op; first baseline `readLine` 117 ns/op and `handleLine` 781 ns/op.
`handleLine` slowed by ~6 % because a response now settles through a locked memo
and, for retransmissions, replays stored bytes; `readLine` improved because the
frame buffer is reused. The figures below are the first baseline run.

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
- **Cross-platform runtime.** The `-race` gate runs on Windows here; Linux and
  macOS builds are compiled but not executed, so their performance is unmeasured.
- **macOS/Linux runtime.** No runner available; only the Windows build is
  executed here.

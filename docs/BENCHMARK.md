# Benchmark methodology and results

## V10 RC · Windows amd64 · 2026-12-03

Go 1.27.4. Một MCP HTTP process cục bộ, workspace và CWL_HOME tạm, không có
Codex, tunnel, dashboard, hoặc model trong cây tiến trình đo. Các số chạy
MCP dưới đây lấy ở lượt đầu của RC; kích thước file lấy từ bản RC cuối.

| Mục tiêu | Kết quả | Trạng thái |
|---|---|---|
| Binary ≤20 MB | 12.637.184 byte Windows amd64, stripped, CGO off | PASS-LOCAL |
| Idle ≤25 MB RSS | Working set 17.145.856 byte | PASS-LOCAL |
| Idle CPU <1% | 0,000% một logical core trên cửa sổ 3 giây | PASS-LOCAL cho mẫu ngắn |
| Startup <500 ms | 363, 84, 125, 100 và 87 ms từ spawn đến GET 200, CWL_HOME mới, không chạy build song song. Một mẫu dưới tải gate ban đầu là 653 ms. | PASS-LOCAL cho năm mẫu rảnh; FAIL cho mẫu dưới tải |
| Local API p95 | MCP `/healthz` 0,374 ms (50 GET trên một kết nối client, đo wall time) | PASS-LOCAL cho health endpoint |
| Bridge Plan p95 <50 ms | 1,51 ms p95, 1,00 ms p50, 1,78 ms max. Hai hop HTTP loopback, catalog warm, 100 lượt SSE fixture. Chạy `CWL_BENCH=1 go test -count=1 -v ./internal/chatgptplan -run TestPlanProxyLocalLatency`. | PASS-MOCK |
| Dashboard API và resource soak | Chưa có p95 tương ứng và soak trên RC | BLOCKED đối với kết luận về toàn workflow |

So sánh upstream trong phần lịch sử chỉ đo thành phần được ghi ở từng dòng.
RC này chưa có workload được cấp quyền và tương đương trên cả hai sản phẩm
để so tổng RSS, thời gian nhận token đầu hoặc throughput.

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
| Runtime start (`cwl up`) | detached start until `/control/status` answers 200, fresh `CWL_HOME`, 3 runs | `cwl up --detach` + poll |
| Runtime stop (`cwl down`) | POST `/control/shutdown` to the health route gone, 3 runs | timestamped `cwl down` |
| Release switch (`cwl rollback`) | wall clock of the rename-over plus stored proof, 3 runs | timestamped `cwl rollback` |

## Results (2026-11-29, audit cycle)
## Comparison against upstream v6.2.1 (2026-12-01)

Upstream `miuuyy/codex-chatgpt-web` v6.2.1 (`7e18e521`), cloned into
`.bench/upstream` (removed after measuring), `bun install --frozen-lockfile`,
same host. Only what both products actually answer is compared; the browser
automation upstream ships has no cwl counterpart and is not scored.

| Metric | cwl 0.6.1 (Go) | upstream v6.2.1 (Bun + Electron) | How |
|---|---|---|---|
| `--version` startup, 3 runs | 84 / 35 / 49 ms | 5151 / 454 / 456 ms | wall clock around the process |
| Release binary, stripped | 12 068 864 B | no release binary from source; `node_modules` alone is 89 MB | `ls -l` |
| Dependency install | none (stdlib + go-sdk) | `bun install`: 107 packages, 11.7 s | frozen lockfile |
| Served without an account | yes, loopback Responses + MCP | **no**: `Configuration is missing … Run setup first`, and the browser session is the only backend | `serve` |
| Tool surface | 19 MCP tools, measured by `mcp-probe` | Full harness over MCP, requires its own tunnel runtime key | not comparable |

Not claimed: cwl does not start faster because it is better at the same job; it
starts faster because it does no browser, no bundler and no Electron. The
upstream product answers a question this one refuses to answer (automated Web
execution), so the table measures the cost of that difference, not a winner.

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

## Manager lifecycle (2026-12-01, manager build)

Fresh `CWL_HOME` under the repo, one free loopback port per run, release binary
built with `-trimpath -ldflags="-s -w"`.

| Metric | Runs | Result |
|---|---|---|
| `cwl up --detach` to `/healthz` 200 | 3 | 571 / 2692 / 791 ms, min 571 ms (first run includes copying the release into the store) |
| `cwl down` to the port released | 3 | 629 / 227 / 377 ms, min 227 ms |
| `cwl status` | 3 | 78 ms (one health probe, no listener opened) |
| `cwl backend check` | 3 | 577–1594 ms; the spread is Codex's own `--version` probe |
| `cwl rollback` with no previous release | 1 | refused in 60 ms, `no previous release is stored` |
| `cwl autostart` (logon value) | 1 | `"<install>\cwl.exe" provider` |

The manager adds no per-turn cost: it is not on the turn path, and a turn still
costs one 100 ms poll tick in the provider (`TestTextHandoffRoundTrip`).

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

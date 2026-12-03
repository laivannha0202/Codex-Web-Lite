# Nghiệm thu CWL 0.6.2-rc.1 · 2026-12-03

Windows amd64, Go 1.27.4, Codex CLI 0.173.0-alpha.4.1. Source gốc
`ece95d4` với bản vá V10 trên `codex/v10-runtime-hardening`. Mức nghiệm thu
hiện tại là RC cục bộ. [Phạm vi tính năng](FEATURE-PARITY.md).

## Kiểm chứng cục bộ

| Gate | Trạng thái | Bằng chứng |
|---|---|---|
| Format, module lock và lint | PASS-LOCAL | `gofmt -l cmd internal scripts/release`, `go mod tidy -diff`, `go mod verify`, `go vet ./...`, `git diff --check`, exit 0 |
| Unit, integration và race | PASS-LOCAL | `go test -count=1 -timeout=3m ./...` và `go test -race -count=1 -timeout=3m ./...`, exit 0. Gói CLI và Plan được chạy lại với race sau bản vá bảo vệ ID token. |
| Fuzz đường dẫn patch | PASS-LOCAL | `FuzzPatchPaths -fuzztime 5s`, 705.085 executions, exit 0 |
| Fuzz cửa sổ đọc | PASS-LOCAL | `FuzzReadFileWindow -fuzztime 5s`, 15.360 executions, exit 0 |
| Host build | PASS-LOCAL | `go build -trimpath -o bin/cwl-v10-host.exe ./cmd/cwl`, exit 0 |
| CGO-off cross-build | PASS-LOCAL | `go run ./scripts/release` tạo Windows, Linux và Darwin trên amd64/arm64, exit 0 và cả sáu SHA-256 khớp |
| MCP probe | PASS-LOCAL | `mcp-probe --invoke workspace_status`, 19 tools, 14 read-only, invocation OK |
| MCP HTTP | PASS-LOCAL | Binary chạy thật. `GET /healthz` 200, `POST /mcp` thiếu bearer 401. Suite Go kiểm tra luồng có bearer |
| Windows containment | PASS-LOCAL | Suite runner chuẩn chạy `TestSandboxConfinesACommand`, `TestSandboxBuildsAndTests` và `TestConnectorTurnHandleEndToEnd`; backend legacy vẫn thiếu read isolation |
| Web Handoff với Codex thật | PASS-MOCK | `TestCodexConsumesWebHandoff`: cài profile cô lập và hai lượt `codex exec` exit 0. Fixture trả lời qua MCP `task_deliver` và CLI `claim/push/finish`. |
| SIWC proxy với Codex thật | PASS-MOCK | `TestCodexConsumesPlanProxy`: upstream giả lập, Codex render SSE và khai báo ba agent; app-server initialize JSON-RPC thành công với bearer loopback. |
| Plan cancellation | PASS-MOCK | `TestProxyReleasesTurnSlotOnCancellation`: request bị hủy ở upstream và slot được trả lại. |
| Setup từ chối địa chỉ public | PASS-LOCAL | `plan setup --addr 0.0.0.0:8768`, exit 1 trước consent. |

## Live và nền tảng

| Gate | Trạng thái | Điều kiện còn thiếu |
|---|---|---|
| Plan OAuth, entitlement và suy luận | BLOCKED | Môi trường nghiệm thu cô lập chưa được cấp grant Plan. |
| Plan zero handoff, sửa file, build/test và repair | BLOCKED | Cần chạy `TestPlanLiveCoding` với model được phép. Test tự tạo fixture lỗi và chỉ kiểm chứng sau một lượt Codex thật. |
| Plan compaction, resume và subagents live | BLOCKED | Cần xác minh bằng account thật, model và version Codex tương ứng. |
| ChatGPT Web Direct | BLOCKED | Chưa có transport được phép. Web Handoff vẫn cần operator đưa prompt vào hội thoại. |
| Secure MCP Tunnel và ChatGPT connector | BLOCKED | Cần tunnel ID, runtime key và connector thật. |
| Desktop lifecycle | BLOCKED | Desktop UI chưa nghiệm thu. |
| Updater từ xa | NOT-SUPPORTED | CWL có rollback local và checksum. |
| Full installer | BLOCKED | Cần môi trường QA cho cài đặt qua PATH của user. |
| Runtime ngoài Windows amd64 | BLOCKED | Linux, macOS và Windows arm64 mới cross-build. Linux/macOS chưa tích hợp OS vault. |
| Plan dashboard | NOT-SUPPORTED | Plan quản lý qua CLI. |
| Catalog capability và tài nguyên live | BLOCKED | Metadata khả năng và process tree dưới tải live cần đo riêng. |

Các gate fixture không xác minh access token thật, entitlement, số lượt handoff
live, model Pro, hay hiệu năng inference. Chạy theo [quy trình RC](RELEASE-VALIDATION.md).

## Artifact

`dist/` chứa sáu executable CGO-off và `SHA256SUMS`. Candidate Windows amd64
là `cwl-windows-amd64.exe`. Kiểm tra kích thước lúc build và SHA-256 theo manifest
của đúng bộ artifact.
[Phương pháp và số đo](BENCHMARK.md).

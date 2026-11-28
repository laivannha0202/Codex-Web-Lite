# Codex Web Lite — MCP-native Go tool server

`cwl` là **MCP tool server cục bộ** viết bằng Go. ChatGPT là bộ suy luận; `cwl`
chỉ công bố công cụ (đọc/ghi tệp, patch, git, build, test) qua Model Context
Protocol. Không suy luận cục bộ, không gọi Codex/SIWC/Responses API, không cần API
key, không scrape trình duyệt.

Toàn bộ runtime và test là Go. Đúng **một** module bên thứ ba:
`github.com/modelcontextprotocol/go-sdk` v1.8.0.

## Trạng thái

| Hạng mục | Kết quả |
|---|---|
| gofmt / vet / test / race / fuzz / cross-build (Windows host) | PASS |
| 19 MCP tools + 2 resources + 3 prompts, probe offline | PASS |
| HTTP transport: 401 không token, `/healthz`, initialize thật qua SDK | PASS (smoke cục bộ) |
| Mỗi thao tác ghi/chạy lệnh đều hỏi xác nhận (MCP elicitation) | PASS (test 2 chiều accept/decline) |
| Supervisor `tunnel-client`: health/ready, restart backoff, shutdown, token file bị xoá | PASS (fake client) |
| `tunnel-client` v0.0.21 chính thức, cài + kiểm SHA-256 trên máy này | PASS |
| `cwl tunnel` read-only: argv khớp flag thật của client, `/healthz` 200, `/mcp` 401 khi thiếu token | PASS (cục bộ) |
| ChatGPT web gọi thật + tunnel thật (cần Platform org) | **BLOCKED** |
| Quyền lợi Free/Plus/Pro/Business | **BLOCKED** (không có tài khoản để kiểm) |

Chi tiết: `docs/COMPATIBILITY.md`. Nhật ký lệnh: `docs/PROGRESS.md`.

## Build

```bash
go mod verify && go vet ./... && go test ./...
go build -trimpath -o bin/cwl ./cmd/cwl      # Windows: -o bin/cwl.exe
```

Go ≥ 1.25 (đã kiểm với 1.27.4).

## Dùng

```bash
cwl mcp-probe --root . --invoke workspace_status   # liệt kê + gọi thử 1 tool, offline
cwl mcp --root .                                   # stdio, mặc định chỉ đọc
cwl mcp --root . --transport http --addr 127.0.0.1:8765 --allow-write --allow-exec
cwl tunnel --root . --addr 127.0.0.1:8765 --allow-write --allow-exec
cwl doctor                                         # kiểm tra máy, không gọi mạng
```

Bình thường: nhấp đúp `cwl.exe` (không tham số) → dashboard tự mở ở
`http://127.0.0.1:8788` → chọn kết nối đã lưu → **Bắt đầu**. Không cần
PowerShell, không nhập lại key, không nhớ tham số.

```bash
cwl                                                # = cwl ui: mở dashboard
cwl ui --addr 127.0.0.1:8788 --open=false          # dashboard, không tự mở trình duyệt
```

Dashboard (`internal/dashboard`, nhúng bằng `embed`) là kênh duyệt chính:

- Chỉ nghe loopback; `Host` phải đúng listener (chặn DNS rebinding), cookie
  `cwl_session` HttpOnly + SameSite=Strict lấy từ link một lần in ra console,
  mọi thao tác thay đổi cần header `X-CWL-CSRF` + `Origin` khớp, CSP chặn
  `frame-ancestors`. Dashboard **không** nằm trong tunnel MCP: tunnel chỉ
  chuyển tiếp `http://127.0.0.1:<mcp>/mcp`.
- Quản lý kết nối/workspace đã lưu (`%APPDATA%\cwl\settings.json`, không có
  secret), key lưu qua DPAPI trong `%APPDATA%\cwl\secrets\`, log đã lọc bí mật,
  registry tool đọc từ một phiên MCP thật, chẩn đoán không chứa nội dung file.
- Yêu cầu ghi/chạy lệnh hiện ở tab **Duyệt**: cho phép đúng một lần, hết hạn
  100 s, id dùng một lần; model không có tool nào tự duyệt.

- `--allow-write` mở `write_file`/`apply_patch`; `--allow-exec` mở
  `run_command`/`run_build`/`run_tests`.
- Mỗi lần ghi hoặc chạy lệnh phải có người duyệt, qua một trong ba kênh: client
  hỗ trợ elicitation trả `inputRequests` (kèm `requestState` khớp tham số),
  dashboard (`/api/approvals`), hoặc console của tiến trình (`y <id>`). Không ai
  trả lời, quá hạn hoặc huỷ ⇒ **từ chối**, không có side effect.
- HTTP bắt buộc bearer token: `CWL_MCP_TOKEN` hoặc token sinh một lần ở
  `$CWL_HOME/mcp-token`. Listener chỉ nhận địa chỉ loopback.
- `cwl tunnel` cần `CWL_TUNNEL_ID` và `CONTROL_PLANE_API_KEY`; key đi vào tiến
  trình con qua biến môi trường, token MCP qua tệp `file:` — không bao giờ nằm
  trong argv hay log. Chạy qua dashboard thì key đọc từ DPAPI, không cần biến
  môi trường.
`cwl tunnel` vẫn chạy độc lập được cho CI hoặc khi không dùng dashboard.

## Ranh giới

| Việc | Trạng thái |
|---|---|
| ChatGPT web → MCP → máy cục bộ | Chính thức, **qua Secure MCP Tunnel hoặc HTTPS công khai** |
| MCP đầy đủ (đọc + ghi) | Business / Enterprise / Edu |
| Pro / Plus | Đọc (read/fetch) theo tài liệu trợ giúp |
| Free | Không được liệt kê |
| Suy luận, compaction, subagent của Codex native | Không có; ChatGPT đảm nhiệm |

## Tài liệu

| File | Vai trò |
|---|---|
| `PROJECT_SPEC.md` | Đặc tả 4.0 (MCP-native, zero inference) |
| `AGENTS.md` | Quy tắc kỹ thuật và bảo mật |
| `docs/UPSTREAM.md` | Nguồn chính thức đã đọc, commit đã ghim |
| `docs/COMPATIBILITY.md` | Ma trận PASS/BLOCKED/NOT SUPPORTED |
| `docs/SECURITY.md` | Mô hình mối đe doạ |
| `docs/INSTALL.md` | Cài, chạy, gỡ |
| `docs/BENCHMARK.md` | Cách đo và số đo |
| `docs/PROGRESS.md` | Lệnh đã chạy, exit code, blocker |

## Giới hạn

- Không có sandbox cấp OS: `os.Root` chặn đường dẫn, nhưng lệnh đã được duyệt vẫn
  chạy bằng quyền người dùng.
- Chưa có phiên ChatGPT thật nào gọi vào server; chưa có tunnel id thật.
- Linux/macOS mới cross-build (`CGO_ENABLED=0`), chưa chạy runtime.

License MIT (`LICENSE`); bên thứ ba: `THIRD_PARTY_NOTICES.md`.

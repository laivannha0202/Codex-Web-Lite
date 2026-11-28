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

- `--allow-write` mở `write_file`/`apply_patch`; `--allow-exec` mở
  `run_command`/`run_build`/`run_tests`.
- Mỗi lần ghi hoặc chạy lệnh phải có người duyệt, qua một trong hai kênh:
  - Client hỗ trợ MCP elicitation: server trả `inputRequests`; đồng ý thì lần gọi
    được lặp lại kèm `requestState` khớp đúng tham số của thao tác.
  - Client không hỗ trợ elicitation (ChatGPT Web): yêu cầu hiện trên **console
    của máy đang chạy `cwl`** với tên tool, mức rủi ro, workspace, đường dẫn hoặc
    lệnh chính xác và nội dung/diff. Gõ `y <id>` để cho phép một lần, `n <id>`
    để từ chối; id dùng một lần và hết hạn sau 100 s.
  - Không có console (chạy nền), không ai trả lời, quá hạn hoặc huỷ ⇒ **từ chối**,
    không có side effect. Không có tool nào cho model tự duyệt.
- HTTP bắt buộc bearer token: `CWL_MCP_TOKEN` hoặc token sinh một lần ở
  `$CWL_HOME/mcp-token`. Listener chỉ nhận địa chỉ loopback.
- `cwl tunnel` cần `CWL_TUNNEL_ID` và `CONTROL_PLANE_API_KEY`; key đi vào tiến
  trình con qua biến môi trường, token MCP qua tệp `file:` — không bao giờ nằm
  trong argv hay log.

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

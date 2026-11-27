# Codex Web Lite — MCP native (Go)

`cwl` là **MCP tool server cục bộ** do Go viết. ChatGPT là giao diện suy luận và
viết code; `cwl` chỉ cung cấp công cụ (đọc/ghi tệp, patch, git, build, test) qua
Model Context Protocol. **Không** có suy luận cục bộ, **không** gọi Codex /
SIWC / Responses API, **không** cần API key, **không** scrape browser.

Toàn bộ mã runtime và test là Go. Đúng **một** module bên thứ ba:
`github.com/modelcontextprotocol/go-sdk` v1.8.0 (SDK chính thức).

## Trạng thái

| Hạng mục | Kết quả |
|---|---|
| Build / vet / test / race (Windows) | PASS |
| 18 MCP tools + resources + prompts, probe offline | PASS |
| HTTP transport: `/healthz`, bearer 401, `initialize` có capability | PASS (smoke cục bộ) |
| ChatGPT web gọi thật vào server | **BLOCKED** — cần tài khoản đủ điều kiện |

Chi tiết PASS/BLOCKED: `docs/COMPATIBILITY.md`. Nhật ký lệnh: `docs/PROGRESS.md`.

## Yêu cầu

- Go ≥ 1.25 để build (đã kiểm với Go 1.27.4).
- ChatGPT **web** + tài khoản đủ điều kiện MCP tuỳ biến (xem dưới).
- Tuỳ chọn: `tunnel-client` chính thức, hoặc một HTTPS endpoint công khai do bạn
  kiểm soát, để ChatGPT với tới máy cục bộ.

## Build

```bash
go mod verify
go vet ./...
go test ./...
go build -trimpath -o bin/cwl ./cmd/cwl     # Windows: -o bin/cwl.exe
```

## Dùng

```bash
cwl mcp-probe --root .            # liệt kê tool + readOnlyHint (offline, không mạng)
cwl mcp --root . --transport stdio              # client MCP cục bộ
cwl mcp --root . --transport http --addr 127.0.0.1:8765 \
        --allow-write --allow-exec              # cho ChatGPT qua tunnel/proxy
```

Mặc định **chỉ đọc**. `--allow-write` mở `write_file`/`apply_patch`;
`--allow-exec` mở `run_command`/`run_build`/`run_tests`. Ghi đè tệp chỉ sau khi
`git apply --check` đạt; lệnh chạy có timeout, output giới hạn, cả cây tiến trình
bị huỷ khi hết hạn hoặc bị cancel.

HTTP yêu cầu bearer token: `CWL_MCP_TOKEN`, hoặc token sinh một lần tại
`$CWL_HOME/mcp-token` (0600). Listener từ chối địa chỉ không-loopback khi không có
token.

Kết nối ChatGPT: `chatgpt.com/plugins` → **Add custom MCP server** → **Tunnel**
(hoặc URL HTTPS `/mcp`) → dán token.

## Ranh giới quan trọng

| Việc | Trạng thái |
|---|---|
| ChatGPT web → MCP → máy cục bộ | Hỗ trợ chính thức, **qua tunnel/HTTPS công khai**; ChatGPT không kết nối trực tiếp server cục bộ |
| MCP đầy đủ (đọc + ghi) | Business / Enterprise / Edu |
| Pro / Plus | Chỉ đọc (read/fetch), theo tài liệu trợ giúp |
| Free | Không được liệt kê |
| Suy luận, compaction, subagent của Codex native | **Không** có trong chế độ MCP — ChatGPT đảm nhiệm |

Các lệnh cũ `login`, `chat`, `run`, `sessions`, `resume`, `models`, `usage`,
`doctor`, `uninstall` vẫn còn trong mã (đường `codex-native`, có suy luận) nhưng
**không** được `internal/mcpserver` hay `internal/workspace` import — có test
chặn tái nhập.

## Tài liệu

| File | Vai trò |
|---|---|
| `AGENTS.md` | Quy tắc kỹ thuật Go và bảo mật |
| `PROJECT_SPEC.md` | Đặc tả 3.0 (MCP-native) |
| `docs/UPSTREAM.md` | Nguồn chính thức đã đọc, phiên bản SDK |
| `docs/COMPATIBILITY.md` | Ma trận PASS/BLOCKED/NOT SUPPORTED |
| `docs/SECURITY.md` | Mô hình mối đe doạ |
| `docs/BENCHMARK.md` | Cách đo và số đo |
| `docs/INSTALL.md` | Cài, chạy, gỡ |
| `docs/PROGRESS.md` | Tiến độ, lệnh đã chạy, blocker |

## Giới hạn

- Chưa có phiên ChatGPT thật nào gọi vào server này: cần tài khoản đủ điều kiện và
  tunnel/endpoint công khai; chưa kiểm chứng quyền lợi Free/Pro/Plus.
- Không có sandbox cấp OS: path jail + allowlist môi trường + opt-in, nhưng lệnh
  chạy vẫn cùng quyền người dùng.
- Linux/macOS mới chỉ cross-build, chưa chạy runtime.
- Hành vi giao diện ChatGPT (confirmation, progress, tool selection) chưa quan sát
  được.

License: MIT (`LICENSE`); bên thứ ba: `THIRD_PARTY_NOTICES.md`.

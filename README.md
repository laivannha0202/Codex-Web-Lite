# Codex Web Lite — MCP-native Go tool server

`cwl` là công cụ Go cục bộ có **hai nửa tách biệt**:

1. **MCP tool server** — ChatGPT là bộ suy luận; `cwl` chỉ công bố công cụ
   (đọc/ghi tệp, patch, git, build, test) qua Model Context Protocol. Không có
   model client, không API key.
2. **ChatGPT Web handoff provider cho Codex** (tuỳ chọn) — `cwl` phục vụ endpoint
   **Responses** trên loopback để Codex CLI/Desktop chọn làm nhà cung cấp model.
   Mỗi lượt của Codex thành một **task**: bạn dán prompt vào chính cuộc trò chuyện
   ChatGPT Web của mình, rồi trả câu trả lời về (`cwl web push`). Không có suy luận
   nào trong `cwl`. Với **Full Harness**, Codex nhường bộ tool cho `cwl`: cuộc trò
   chuyện ChatGPT Web gọi chính 19 tool đó, còn sandbox của Codex vẫn giữ nguyên.

Không đọc session trình duyệt, không trích cookie, không dùng API key, không gọi
endpoint model nào, không chạy model thay thế, không vá binary. Tự động gửi prompt
lên chatgpt.com rồi đọc lại câu trả lời là **AUTOMATIC_WEB_BACKEND_BLOCKED**.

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
| Dashboard end-to-end thật (Chromium): wizard, workspace, kết nối, key, duyệt, huỷ, log, chẩn đoán, dark/light, 390 px | PASS |
| Duyệt thật qua dashboard: `write_file` ghi được khi Cho phép, không ghi khi Từ chối, id cũ ⇒ 409 | PASS |
| Không rò bí mật: key canary không có trong `CWL_HOME`, log, DOM, `localStorage`, argv; token MCP không ghi ra đĩa | PASS |
| Không mồ côi tiến trình: tắt `cwl.exe` ⇒ `tunnel-client` chết theo, cổng 8765/8790 được trả | PASS |
| Nhận diện Codex CLI thật `0.171.0-alpha.13.2`, cài/gỡ profile `cwl` | PASS (máy này) |
| Codex thật → `cwl provider` → backend: lượt văn bản + vòng tool (`exec_command` chạy, `echo CWL_E2E_OK`) | PASS (backend là **stub** gắn nhãn, chạy trên bản trước khi chuyển sang route ChatGPT) |
| Provider handoff: catalog 2 slug, 401 thiếu/sai bearer, 400 model lạ, lượt văn bản, `tool_call` ⇒ `function_call`, trả lời rỗng ⇒ failed, cancel, push sau khi kết thúc ⇒ 409 | PASS (test thuần Go) |
| Full Harness: capability là cổng duy nhất, tool lạ bị từ chối, mutation lặp lại bị từ chối, ghi cần duyệt | PASS (test thuần Go) |
| Tự động gửi prompt vào chatgpt.com + đọc câu trả lời | **AUTOMATIC_WEB_BACKEND_BLOCKED** — không DOM automation, không cookie |
| Lượt Codex thật trên máy này qua handoff (`codex -p cwl exec`, Codex 0.172.0) | PASS — task vào đúng workspace, trả lời về `exit=0`, không `Reconnecting` |
| Cài theo từng người dùng: `cwl codex install --global`, `cwl-codex`, gỡ/khôi phục | PASS — launcher + PATH HKCU + marker `config.toml`, gỡ trả file byte-identical |
| Hai bearer tách biệt: model bearer ↔ `/v1/*`, control bearer ↔ `/control/*`, `/prompt/`, `/harness/*` | PASS — chéo nhau đều 401, `?token=` bị bỏ |
| Chính sách `read-only` / `manual` / `autonomous`; trusted roots nhiều ổ đĩa | PASS — autonomous không hỏi, manual treo tới hết hạn rồi từ chối, root ngoài danh sách 503 |
| Dashboard tab Provider/Codex trên Chromium thật (start, test 401→200, install/remove) | PASS |
| ChatGPT web gọi thật + tunnel thật (cần Platform org + runtime key) | **BLOCKED** |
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
PowerShell, không nhập lại key, không nhớ tham số. Dashboard cũng tự bật
provider ở `127.0.0.1:8766`.

### Dùng Codex với backend ChatGPT Web

```bash
cwl codex install --global         # profile cwl + catalog + cwl-codex.cmd + PATH (HKCU)
cwl codex diagnose                 # Codex nào, profile nào, slug nào (hỏi chính Codex)
cwl codex launch D:\path\project   # = codex -p cwl --cd <dir>, trong terminal hiện tại
cwl web status                     # provider đang chạy: policy, roots, harness, task
cwl codex uninstall                # gỡ launcher + PATH + marker
cwl codex restore                  # khôi phục config.toml từ bản backup
```

Sau khi cài, mở terminal mới và chạy `cwl-codex` trong bất kỳ thư mục dự án nào trên
bất kỳ ổ đĩa nào đã thêm vào **Trusted roots**. Model hiện trong `/model` là
`cwl-web`.

Ba khoá riêng biệt, không khoá nào thay được khoá kia:

- **model bearer** — Codex giữ (biến môi trường `CWL_LOCAL_TOKEN`), chỉ mở `/v1/*`.
- **control bearer** — chỉ trong DPAPI, chỉ mở `/control/*`, `/prompt/`, `/harness/*`.
- **dashboard session** — cookie HttpOnly từ link một lần in ra console.

**Chính sách thực thi** (tab Provider → Chính sách):

| Policy | Ghi tệp | Chạy lệnh |
|---|---|---|
| `read-only` | từ chối | từ chối |
| `manual` | hỏi ở dashboard/console, hết hạn 100 s ⇒ từ chối | như trên |
| `autonomous` | chạy ngay trong trusted root | chạy ngay trong trusted root |

`autonomous` không mở sandbox: Codex vẫn chạy `sandbox_mode = "workspace-write"`,
và `os.Root` vẫn chặn đường dẫn ra ngoài root. Thư mục ngoài trusted roots bị từ
chối ngay ở broker, không hỏi.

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
- `cwl tunnel` cần `CWL_TUNNEL_ID` và `CONTROL_PLANE_API_KEY`. Cả key lẫn token
  MCP đi vào tiến trình con **chỉ bằng biến môi trường** (`env:` trong argv),
  không ghi ra đĩa, không có trong `ps` hay log. Chạy qua dashboard thì key đọc
  từ DPAPI, không cần biến môi trường.
- Tiến trình con nằm trong job object `KILL_ON_JOB_CLOSE`: tắt `cwl.exe` là
  `tunnel-client` chết theo, không để lại cổng hay tiến trình mồ côi.
`cwl tunnel` vẫn chạy độc lập được cho CI hoặc khi không dùng dashboard.

## Ranh giới

| Việc | Trạng thái |
|---|---|
| ChatGPT web → MCP → máy cục bộ | Chính thức, **qua Secure MCP Tunnel hoặc HTTPS công khai** |
| MCP đầy đủ (đọc + ghi) | Business / Enterprise / Edu |
| Pro / Plus | Đọc (read/fetch) theo tài liệu trợ giúp |
| Free | Không được liệt kê |
| Suy luận, compaction, subagent của Codex native | Nguyên bản của Codex; `cwl provider` chỉ đổi nơi lấy model |
| Dùng gói ChatGPT làm backend suy luận cho Codex | **NOT SUPPORTED** — không có giao diện chính thức |

## Tài liệu

| File | Vai trò |
|---|---|
| `PROJECT_SPEC.md` | Đặc tả 5.0 (MCP-native + provider cục bộ cho Codex) |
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
- Chưa có phiên ChatGPT thật nào gọi vào server. Tunnel id đã có; runtime key
  chưa nằm trong vault của máy này, nên trạng thái tunnel dừng ở `starting` và
  được báo đúng như vậy, không bao giờ giả `ready`.
- Linux/macOS mới cross-build (`CGO_ENABLED=0`), chưa chạy runtime.

License MIT (`LICENSE`); bên thứ ba: `THIRD_PARTY_NOTICES.md`.

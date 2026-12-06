# Codex Web Lite — ChatGPT Web làm nguồn suy luận cho Codex native

**GPT Web Gateway cho Windows x64** dùng plugin **Codex Web Lite** qua Secure
MCP Tunnel. Mở shortcut Desktop, bấm **Open Project** rồi chọn thư mục trong
hộp thoại Windows. Gateway tìm Claude Code hoặc tải bản Windows x64 từ
Anthropic, kiểm tra chữ ký và mở một phiên tại thư mục đã chọn khi tunnel
sẵn sàng. **Open Project** và **Recent Projects** mặc định dùng
**Full Autonomous** trong đúng thư mục được chọn. Các hạn chế **Read Only**
hoặc **Manual Approval** đã lưu vẫn áp dụng. Shell, Go build và Go test chỉ
chạy qua AppContainer khi có bộ công cụ tương ứng. Có thể dừng từng dự án
hoặc dùng **Stop All Tasks** để hủy toàn bộ phiên Gateway đã mở.

Trong luồng Claude Code, gửi nguyên prompt handoff vào ChatGPT Web một lần mỗi
lượt. Prompt chứa mã lượt do Gateway cấp. Plugin lấy ngữ cảnh, gọi công cụ và
trả kết quả qua `task_deliver`. ChatGPT áp dụng quyền app riêng. Tuyến suy luận
Web tự động vẫn báo `AUTOMATIC_WEB_BACKEND_BLOCKED`.
[Hướng dẫn sử dụng](docs/V5-USER-GUIDE.md#open-project) ·
[Báo cáo nghiệm thu](docs/ACCEPTANCE-REPORT.md#gateway-v9).

Biên bản V3 ghi kết quả Claude Code thật với provider fixture và tuyến
ChatGPT Plan thử nghiệm trước đây.
[Hướng dẫn V3](docs/V3-USER-GUIDE.md) · [Nghiệm thu V3](docs/V3-ACCEPTANCE-REPORT.md)
· [Lịch sử V2](docs/GPT-WEB-GATEWAY-V2.md).

`cwl` là công cụ Go cục bộ. Hai tuyến dưới đây phục vụ MCP và Web handoff.

1. **MCP tool server** — ChatGPT là bộ suy luận; `cwl` chỉ công bố công cụ
   (đọc/ghi tệp, patch, git, build, test) qua Model Context Protocol. Không có
   model client, không API key.
2. **ChatGPT Web handoff provider cho Codex** (tuỳ chọn) — `cwl` phục vụ endpoint
   **Responses** trên loopback để Codex CLI/Desktop chọn làm nhà cung cấp model.
   Mỗi lượt của Codex thành một **task**: bạn dán prompt vào chính cuộc trò chuyện
   ChatGPT Web của mình. Không có suy luận nào trong `cwl`. Với **Full Harness**,
   Codex nhường bộ tool cho `cwl`: cuộc trò chuyện gọi chính các tool đó, đọc lại
   đúng lượt (`task_context`) và trả câu trả lời cuối về đúng task
   (`task_deliver`) — không cần `cwl web push`/`finish`; sandbox của Codex vẫn
   giữ nguyên. Connector `cwl` cài **một lần**: catalog tool và bearer cố định,
   mỗi lượt chỉ khác nhau ở tham số bí mật `turn` (in trong prompt của chính lượt
   đó), nên không phải cấu hình lại xác thực và không có bearer nào trong prompt.

Không đọc session trình duyệt, không trích cookie, không dùng API key, không gọi
endpoint model nào, không chạy model thay thế, không vá binary. Tự động gửi prompt
lên chatgpt.com rồi đọc lại câu trả lời là **AUTOMATIC_WEB_BACKEND_BLOCKED**.

Toàn bộ runtime và test là Go. MCP dùng
`github.com/modelcontextprotocol/go-sdk` v1.8.0. Các module được ghim trong `go.mod`.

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
| Dashboard ba trang trên Chromium thật: tổng quan/cài đặt/logs, chính sách, thư mục tin cậy, duyệt, wizard, dark/light | PASS |
| Duyệt thật qua dashboard: `write_file` ghi được khi Cho phép, không ghi khi Từ chối, id cũ ⇒ 409 | PASS |
| Không rò bí mật: key canary không có trong `CWL_HOME`, log, DOM, `localStorage`, argv; token MCP không ghi ra đĩa | PASS |
| Không mồ côi tiến trình: tắt `cwl.exe` ⇒ `tunnel-client` chết theo, cổng 8765/8790 được trả | PASS |
| Nhận diện Codex CLI thật `0.172.0`, cài/gỡ profile `cwl` | PASS (máy này) |
| Codex thật → `cwl provider` → backend: lượt văn bản + vòng tool (`exec_command` chạy, `echo CWL_E2E_OK`) | PASS (backend là **stub** gắn nhãn, chạy trên bản trước khi chuyển sang route ChatGPT) |
| Provider handoff: catalog 2 slug, 401 thiếu/sai bearer, 400 model lạ, lượt văn bản, `tool_call` ⇒ `function_call`, trả lời rỗng ⇒ failed, cancel, push sau khi kết thúc ⇒ 409 | PASS (test thuần Go) |
| Full Harness: capability là cổng duy nhất, tool lạ bị từ chối, mutation lặp lại bị từ chối, ghi cần duyệt | PASS (test thuần Go) |
| Full Harness chạy tool trong provider (không đẩy `function_call` về Codex) | PASS — `cwl_` prefix, kết quả quay lại task, nhiều vòng trong một lượt |
| MCP Events | **ĐÃ GỠ** — `internal/events`, `cwl events`, `cwl connector` bị xoá; server không quảng cáo `capabilities.events`; không còn đường tự động nào |
| Một lượt Codex tự động đầu-cuối trên máy này (driver đóng vai phía ChatGPT) | PASS — `codex-cli 0.172.0` in `CWL_WEB_TEST_OK`, đúng **một** task, pha `DELIVERED`, không dán gì; lượt bị Codex retry vẫn là một task |
| Tự động gửi prompt vào chatgpt.com + đọc câu trả lời (DOM/cookie) | **AUTOMATIC_WEB_BACKEND_BLOCKED** — từ chối có chủ đích |
| Cài một lần: nhấp đúp `cwl.exe` / `cwl install`; `cwl`, `codex` + `codex-native` trên PATH | PASS — chép vào `%LOCALAPPDATA%\Programs\CodexWebLite`, PATH HKCU có broadcast, gỡ trả `config.toml` byte-identical |
| `codex --version` và `codex exec` qua shim, không đệ quy | PASS — `Discover` bỏ qua shim của chính cwl; Codex gốc `codex-cli 0.172.0` |
| Lượt Codex thật trên máy này, Full Harness, tool do provider chạy | PASS — `codex exec` → task → `cwl web push` tool_call → `done.txt` ghi 11 byte → trả lời → `exit=0` |
| Hai bearer tách biệt: model bearer ↔ `/v1/*`, control bearer ↔ `/control/*`, `/prompt/`, `/harness/*` | PASS — chéo nhau đều 401, `?token=` bị bỏ |
| Một chính sách `read-only` / `manual` / `autonomous`; trusted roots nhiều ổ đĩa | PASS — manual hỏi một lần mỗi tool rồi nhớ trong phiên, autonomous không hỏi, root ngoài danh sách bị từ chối |
| ChatGPT Web gọi MCP qua Secure Tunnel | Gateway tunnel thật PASS. Plugin discovery và lượt gọi tool live **BLOCKED**. |
| Quyền lợi Free/Plus/Pro/Business | **BLOCKED** (không có tài khoản để kiểm) |

Chi tiết: `docs/COMPATIBILITY.md`. Nhật ký lệnh: `docs/PROGRESS.md`.

## Build

```bash
go mod verify && go vet ./... && go test ./...
go build -trimpath -o bin/cwl ./cmd/cwl      # Windows: -o bin/cwl.exe
```

Go ≥ 1.25 (đã kiểm với 1.27.4).

## Cài đặt (một lần)

Nhấp đúp `cwl.exe` (không tham số) hoặc chạy `cwl install`. Nó chép chính nó
vào `%LOCALAPPDATA%\Programs\CodexWebLite`, ghi profile `cwl` + model catalog
vào `CODEX_HOME`, tạo hai lệnh trong `<cài đặt>\bin`, và **thêm thư mục đó vào
đầu PATH người dùng** rồi phát `WM_SETTINGCHANGE` — nên terminal mở sau thấy
ngay, không cần khởi động lại máy.

```bat
cwl install                     :: cài hoặc sửa (chạy lại lần nữa là cách sửa)
cwl install --check             :: chỉ kiểm tra, không thay đổi gì
cwl setup                       :: mở dashboard ở trang thiết lập lần đầu
cwl uninstall                   :: gỡ lệnh, PATH, profile; [--all] xoá cwl.exe
```

Sau khi cài, **lệnh duy nhất bạn cần** là `codex`, chạy trong thư mục dự án:

| Lệnh | Việc |
|---|---|
| `codex` / `codex exec ...` | Codex native trên provider `cwl` — ChatGPT Web là nguồn suy luận |
| `codex-native` | đúng binary Codex gốc, không qua cwl (đường lùi) |
| `cwl` | chính chương trình này sau khi cài (`bin\cwl.cmd` → `cwl.exe` trong thư mục cài) |
| `cwl web tasks` | task đang chờ câu trả lời của bạn |
| `task_context` (tool, tự động) | trả lại đúng lượt Codex + mọi kết quả tool cho hội thoại |
| `task_deliver` (tool, tự động) | đưa câu trả lời cuối về đúng task Codex và kết thúc lượt |
| `cwl up` / `cwl down` | chạy và giám sát runtime / dừng runtime qua control bearer |
| `cwl status` / `cwl --json` | endpoint, backend (đã kiểm chứng), release, thư mục tin cậy |
| `cwl backend list|check|set` | backend thay thế được; id lạ bị từ chối |
| `cwl versions` / `cwl rollback` | release đã lưu (hiện tại + bản lùi) / quay lại bản trước khi nó chạy được |
| `cwl web claim <id>` | **đường thủ công** có nhãn: in prompt để dán |
| `cwl web push <id> --text "..."` | đường thủ công: trả câu trả lời về đúng task đó |
| `cwl web finish <id>` | đường thủ công: kết thúc lượt khi không còn gì để gửi |

`codex` không phải bản sao binary: nó là `.cmd` trỏ **thẳng** vào Codex gốc
(binary đã ghi nhận), chạy trong thư mục hiện tại, không qua shim; runtime
(`cwl up`) là tiến trình riêng, nên một bên chết không kéo bên kia
và mã thoát. `Discover` bỏ qua chính shim đó khi tìm Codex, nên không có đệ quy.

## Dashboard (ba trang)

`cwl` không tham số giờ là trình cài; dashboard mở bằng `cwl setup` hoặc `cwl ui`:

- **Tổng quan** — runtime, provider, ChatGPT Web (bàn giao thủ công), Codex,
  lệnh toàn cục, catalog, chính sách, tunnel, phiên đang chạy; bảng task kèm
  **Nhận** (in prompt) và **Huỷ**; hộp duyệt ghi/chạy lệnh; nút
  **Mở Codex ở đây** / **Bật provider** / **Dừng khẩn cấp**.
- **Cài đặt** — một chính sách thực thi, thư mục tin cậy, provider, tích hợp
  Codex, chẩn đoán, kết nối tunnel (tuỳ chọn).
- **Logs** — tìm, lọc mức, sao chép, xuất `.txt`; mọi dòng đã lọc bí mật.

Chỉ nghe loopback; `Host` phải đúng listener (chặn DNS rebinding), cookie
`cwl_session` HttpOnly + SameSite=Strict lấy từ link một lần in ra console,
thao tác thay đổi cần `X-CWL-CSRF` + `Origin` khớp, CSP chặn `frame-ancestors`.

## Một chính sách thực thi

Không còn hai hộp kiểm write/exec. Chính sách là nguồn duy nhất, lưu bền:

| Policy | Ghi tệp | Chạy lệnh |
|---|---|---|
| `read-only` | từ chối | từ chối |
| `manual` | hỏi **một lần cho mỗi loại tool**, sau đó cả phiên chạy theo câu trả lời đó | như trên |
| `autonomous` | chạy ngay trong trusted root | ghi: chạy ngay; lệnh: chạy ngay **trong sandbox của Codex**; máy không có Codex dùng được thì lệnh vẫn hỏi |

Thư mục tin cậy là thư mục **cha**; mọi dự án con bên trong được nhận tự động,
kể cả dự án vừa tạo. Thư mục ngoài danh sách bị từ chối ngay ở broker.
`autonomous` không tự tạo sandbox: nó dùng chính sandbox của Codex CLI đã cài
(`codex sandbox -c windows.sandbox="unelevated" -c sandbox_mode="workspace-write"`).
Đo trên máy này: ghi trong workspace được, ghi ra ngoài `Access is denied.`, mạng
bị chặn, tiến trình con bị giữ trong cùng giới hạn, `go build`/`go test` chạy được
khi `GOCACHE`/`GOTMPDIR` trỏ vào `<root>\.cwl-cache`. Quyền chạy unattended đi
theo containment chứ không theo trust: trusted root + sandbox ⇒ chạy ngay; không
có sandbox ⇒ lệnh (`run_command`, `run_build`, `run_tests`) vẫn hỏi người, fail closed.

Trong phiên Full Harness, `cwl` chạy tool call thay Codex: kết quả tool quay lại
chính task Web ở lượt sau, nên một lượt Codex đi được nhiều vòng đọc/ghi/test.
Tool đã được gọi từng có duyệt theo chính sách; văn bản kèm một `tool_call` được
bỏ để lượt sau không lặp lại.

## Ba đường giao thức

- **Provider Responses** (`cwl provider`, mặc định `127.0.0.1:8766`) — Codex
  chọn `cwl-web`; mỗi lượt thành một task bàn giao cho hội thoại Web của bạn.
- **MCP tool server** (`cwl mcp`, `cwl tunnel`) — đường MCP trực tiếp cho
  ChatGPT khi bạn có Secure MCP Tunnel; độc lập với provider.
- **ChatGPT Plan** (`cwl plan`, proxy mặc định `127.0.0.1:8768`) — OAuth chính
  thức (SIWC), model thật của tài khoản, Codex native giữ nguyên harness,
  sandbox, approval và subagent.

Ba khoá riêng biệt, không khoá nào thay được khoá kia:

- **model bearer** — Codex giữ (biến môi trường `CWL_LOCAL_TOKEN`), chỉ mở `/v1/*`.
- **control bearer** — chỉ trong DPAPI, chỉ mở `/control/*`, `/prompt/`, `/harness/*`.
- **dashboard session** — cookie HttpOnly từ link một lần in ra console.

```bat
cwl mcp-probe --root .                    :: liệt kê + gọi thử 1 tool, offline
cwl mcp --root .                          :: stdio, mặc định chỉ đọc
cwl tunnel --root . --addr 127.0.0.1:8765 :: tunnel chính thức, tuỳ chọn
cwl doctor                                :: kiểm tra máy, không gọi mạng
```

Khi chạy `cwl tunnel`, key lẫn token MCP chỉ đi vào tiến trình con bằng biến môi
trường; tiến trình con nằm trong job object `KILL_ON_JOB_CLOSE`, nên tắt
`cwl.exe` là `tunnel-client` chết theo. Runtime API key có thể lưu trong keystore
của tài khoản đang đăng nhập:

```bat
cwl tunnel key set       :: đọc key từ stdin, không đưa lên argv
cwl tunnel key status    :: chỉ in nguồn key, không in giá trị
cwl tunnel key forget
```

## ChatGPT Plan (SIWC)

Đây là đường **chính thức** để dùng quyền lợi ChatGPT Plan làm nguồn suy luận cho
Codex, không phải điều khiển chatgpt.com. `cwl` đăng ký OAuth động + PKCE, xác
minh ID token bằng JWKS/issuer/audience/nonce/subject, lưu grant theo từng tài
khoản trong keystore HĐH, tự refresh trước khi hết hạn và thu hồi qua
`revocation_endpoint` khi đăng xuất.

```bat
cwl plan setup                 :: cấp quyền, ghi profile và chạy một lượt smoke có sử dụng plan
cwl plan login                 :: mở trình duyệt hệ thống để bạn tự đồng ý
cwl plan status                :: tài khoản, model, proxy, profile (không in token)
cwl plan models                :: danh sách model thật của tài khoản
cwl plan install               :: ghi profile cwl-plan + catalog + 3 subagent
cwl plan codex                 :: chạy Codex native qua proxy loopback
cwl plan infer MODEL < prompt.txt
cwl plan logout                :: thu hồi từ xa rồi xoá credential cục bộ
```

Codex CLI và `cwl plan app-server` chỉ nhận bearer loopback
`CWL_PLAN_LOCAL_TOKEN`. Access token, refresh token và ID token nằm trong
CWL và kho credential. Profile loại bearer loopback khỏi môi trường tool shell.
Catalog được ghép với catalog bundled của Codex để giữ `multi_agent_version` và
harness subagent, thay vì tự bịa khả năng của model. Nếu tài khoản thiếu scope
`chatgpt.tokens.use.direct`, đăng nhập vẫn hợp lệ nhưng mọi suy luận bị từ chối
cho tới khi bạn cấp quyền lại. Không có API key, cookie, private endpoint, xoay
tài khoản, né quota hay fallback sang model/billing khác.

Xem [kiến trúc](docs/ARCHITECTURE.md), [ma trận tính năng](docs/FEATURE-PARITY.md)
và [báo cáo RC](docs/ACCEPTANCE-REPORT.md). Tạo binary và SHA-256 với
`go run ./scripts/release`.

Trạng thái trên máy này: luồng OAuth/PKCE/OIDC, refresh, proxy, catalog, profile,
subagent và tunnel key đã có test; **đăng nhập thật, entitlement, `/models` thật,
suy luận thật, subagent thật và tunnel thật cần tài khoản của bạn nên đang
`BLOCKED`**, không được báo PASS.

## Ranh giới

| Việc | Trạng thái |
|---|---|
| ChatGPT web → MCP → máy cục bộ | Secure MCP Tunnel hoặc HTTPS công khai. Trạng thái live của Gateway theo báo cáo nghiệm thu. |
| MCP đầy đủ (đọc + ghi) | Business / Enterprise / Edu |
| Pro / Plus | Đọc (read/fetch) theo tài liệu trợ giúp |
| Free | Không được liệt kê |
| Suy luận, compaction, subagent của Codex native | Nguyên bản của Codex; `cwl provider`/`cwl plan` chỉ đổi nơi lấy model |
| Dùng gói ChatGPT làm backend qua **SIWC OAuth chính thức** | **PASS phần mã nguồn/test**; live entitlement `BLOCKED` — cần tài khoản |
| Điều khiển chatgpt.com bằng DOM/cookie để lấy suy luận | **NOT SUPPORTED** — `AUTOMATIC_WEB_BACKEND_BLOCKED` |

## Tài liệu

| File | Vai trò |
|---|---|
| `PROJECT_SPEC.md` | Đặc tả 10.0 (MCP-native + Web handoff + ChatGPT Plan SIWC) |
| `AGENTS.md` | Quy tắc kỹ thuật và bảo mật |
| `docs/UPSTREAM.md` | Nguồn chính thức đã đọc, commit đã ghim |
| `docs/COMPATIBILITY.md` | Ma trận PASS/BLOCKED/NOT SUPPORTED |
| `docs/SECURITY.md` | Mô hình mối đe doạ |
| `docs/INSTALL.md` | Cài, chạy, gỡ |
| `docs/BENCHMARK.md` | Cách đo và số đo |
| `docs/PROGRESS.md` | Lệnh đã chạy, exit code, blocker |

## Giới hạn

- Containment là sandbox của Codex, không phải của cwl, và nó chỉ chặn **ghi** và
  **mạng**: backend `unelevated` nhận `deny_read` nhưng không thực thi, nên lệnh
  trong sandbox vẫn đọc được file của người dùng (kể cả state của cwl). Cách đọc
  bị chặn cần backend `elevated` — cần quyền admin một lần và chưa được kiểm chứng.
  Không có Codex dùng được ⇒ không có containment ⇒ không có lệnh unattended.
- Không có đường tự động: MCP Events đã bị gỡ, và việc tự động dán vào
  chatgpt.com vẫn bị từ chối (`AUTOMATIC_WEB_BACKEND_BLOCKED`). Mỗi lượt là bàn
  giao có nhãn — bật harness thì hội thoại tự gọi `task_context`/`task_deliver`,
  không thì `cwl web claim|push|finish`.
- Quản lý phiên bản chỉ lùi **một** bản (`state.json.previous`); rollback chỉ xảy
  ra khi bản mới đã qua kiểm chứng khởi động thất bại hoặc runtime lỗi ba lần.
- Chưa có phiên ChatGPT thật nào gọi vào server từ máy này. Tunnel id đã có;
  runtime key chưa nằm trong vault, nên trạng thái tunnel dừng ở `starting` và
  được báo đúng như vậy, không bao giờ giả `ready`.
- Linux/macOS mới cross-build (`CGO_ENABLED=0`), chưa chạy runtime.

License MIT (`LICENSE`); bên thứ ba: `THIRD_PARTY_NOTICES.md`.

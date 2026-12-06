# Nghiệm thu CWL 0.6.2-rc.1 · 2026-12-03

## Gateway V9

Windows x64, Go 1.27.4, baseline `e1df2a4`. Bản V9 là preview. Kết quả
fixture không chứng minh ChatGPT Web inference, không thay bằng kết quả SIWC
và không kế thừa PASS-LIVE từ V8. [Nguồn và blocker](UPSTREAM.md#gateway-v9).

- `go mod tidy -diff`, `go mod verify`, `go vet ./...`, suite Go chuẩn
  và suite race chuẩn đạt trên Windows. Fuzz `FuzzPatchPaths` chạy 10.167
  lượt trong khoảng 3 giây và `FuzzReadFileWindow` chạy 26.209 lượt trong
  10 giây. `cwl mcp-probe --invoke workspace_status` thấy 19 tool, 14
  read-only. Smoke HTTP trong suite kiểm health và từ chối thiếu bearer.
- `go run ./scripts/release -gateway-only` tạo EXE Windows x64 và
  `SHA256SUMS`; hash đo trực tiếp khớp manifest. EXE trả HTTP 200 ở health,
  503 ở readiness và 401 ở models khi thiếu credential. Shortcut Desktop
  và Explorer đều đã trỏ đúng đường dẫn EXE, nên giữ nguyên tham số và dữ
  liệu người dùng. Mẫu chạy không trình duyệt, tunnel hay Claude Code ghi
  nhận 205 ms từ lúc launcher trả handle đến health và working set 14,3 MiB.
  Đây là một mẫu cục bộ, không phải benchmark toàn cây hay so sánh upstream.
- Coverage fixture theo statement là 40,3% ở gói cmd Gateway, 68,3% ở
  `internal/gateway` và 37,9% ở `internal/proc`. Không giả định độ bao phủ
  nhánh từ Go coverprofile.
- Codex CLI 0.172.0 hoàn tất cả `TestCodexConsumesPlanProxy` và
  `TestCodexConsumesWebHandoff`. Handoff dùng `cwl install --profile-only`
  trong hai home cô lập, qua `task_deliver` và qua CLI fallback. Hai đường
  này là `PASS-MOCK`, không dùng tài khoản thật hay thay cho Automatic Web.

| Mục | Trạng thái V9 | Bằng chứng hoặc giới hạn |
|---|---|---|
| T01 · Cài Claude Code trên máy sạch | PARTIAL | Endpoint manifest giả lập và từ chối checksum sai đã được test. Binary đã cài có chữ ký thật được kiểm. Chưa tải/cài lại từ máy sạch ở V9. |
| T02 · Cấu hình Claude Code | PASS-MOCK | `TestManagedClaudeProfileUsesLocalMessages` dùng Claude Code 2.1.332 có chữ ký với Messages SSE fixture và profile riêng. |
| T03, T21, T22 · Local credential tự cấp, khác nhau, thu hồi | PASS-LOCAL | `TestOpenProjectsKeepIndependentKeysTurnsAndRecentState` kiểm hai khóa, hủy, từ chối khóa cũ và mở lại với khóa mới. |
| T04–T06 · Không vào Settings, mặc định Full Autonomous, không cấp quyền riêng | PASS-LOCAL | Cùng test mở từ picker giả lập và launcher có xác thực mà không lưu policy hay cấp quyền riêng. `TestOpenProjectPreservesExplicitRestrictions` kiểm chính sách hạn chế, khả năng ghi/chạy đã cấp và workspace khác phạm vi. |
| T07 · Ổ C | NOT-TESTED | Chưa mở dự án thật trên C: lại với V9. V8 có bằng chứng riêng. |
| T08, T10, T11 · Ổ D, thư mục trống, không Git | PASS-LOCAL | Hai thư mục D: cô lập chưa có Git được mở qua handler với client fixture. |
| T09 · Ổ khác | NOT-TESTED | Chưa có lần thử thêm ổ đĩa. |
| T12, T13 · Tiếng Việt và khoảng trắng | PASS-LOCAL | Dùng thư mục Windows thật `Dự án A` và `Project B` qua picker giả lập và POST launcher. Chưa thao tác UI picker thật ở V9. |
| T14, T15, T17 · Đồng thời, tách workspace, Recent Projects | PASS-LOCAL | Hai dự án được cấp lượt MCP riêng, file mang nội dung riêng và Recent được lưu qua restart. |
| T16, T18 · Explorer và kéo thả | PARTIAL | Giữ handler Windows và route positional/`-project`. Kiểm đường dẫn tích hợp không thay cho thao tác click/kéo thả trong Explorer. |
| T19 · Tunnel tự kết nối lại | PARTIAL | Kiểm supervisor và fixture local. Chưa nghiệm thu polling hosted lại trên V9. |
| T20 · Tự kiểm tra MCP | PASS-MOCK | Kiểm liveness, readiness, polling và discovery độc lập trong fixture Secure Tunnel. |
| T23–T26 · Read, create, write và patch | PASS-LOCAL | MCP HTTP với ingress giả lập dùng file thật. Kiểm quyền write, create mặc định trên project V9 và apply patch trong fixture Git. Chưa có PASS-LIVE từ ChatGPT trên V9. |
| T27 · Shell | PASS-LOCAL | AppContainer Windows thật và shell qua EXE thử. |
| T28, T29 · Go build và test | PASS-LOCAL | `TestPackagedGatewayAppContainer` đạt trong 112,12 giây khi chạy riêng, gồm Go build, test cố ý lỗi, cập nhật source và test lại thành công. Lượt chạy cùng nhiều gate từng timeout, chưa chứng minh thời hạn 120 giây qua tunnel hosted. |
| T30–T35 · Không queue với đủ quyền, ngoài scope, replay, expiry, hủy, Stop All | PASS-LOCAL | MCP từ chối traversal, replay và lượt fixture hết hạn. Stop Project thu hồi đúng lượt, Stop All hủy phần còn lại. |
| T36 · Không orphan | PASS-LOCAL | Job Object dọn cây tiến trình trong AppContainer fixture Windows. |
| T37 · Không rò credential | PASS-LOCAL | Kiểm canary trong runner và kiểm không đưa runtime key vào state HTML/JSON. Không đọc bí mật người dùng. |
| T38–T42 · Resume, compaction, subagents, song song, streaming | PARTIAL | Claude Code 2.1.336 hoàn tất coding fixture, resume, compaction và foreground Agent qua loopback `PASS-MOCK`. Fixture rộng với 2.1.332 không ổn định. Managed profile không bật native tools hay slash commands ngoài harness. Không có stream suy luận Web hoặc nghiệm thu live tương ứng. |
| T43, T44 · Model discovery Web và reasoning effort | BLOCKED | Chưa có contract hoặc quyền cung cấp catalog theo tài khoản Web. |
| T45, T46 · Không fallback API trả phí/Claude | PASS-LOCAL | Tuyến Web là handoff hoặc trả trạng thái blocked. Managed launcher định tuyến loopback và không dùng API key Anthropic hay profile cá nhân. |
| T47–T49 · Prompt transfer tự động, Web inference thật, Golden Live | BLOCKED | Thiếu tích hợp được OpenAI cấp quyền cho Gateway gửi và nhận lượt ChatGPT Web, stream, tool round-trip và cancellation. Anthropic không hỗ trợ cấu hình với model ngoài Claude. |
| T50 · Restart dùng lại cấu hình | PARTIAL | State, recent, mode, khóa thu hồi được kiểm local. Chưa restart instance người dùng với live tunnel trên V9. |

**Giới hạn riêng.** Build/test chuyên dụng vẫn chỉ hỗ trợ Go ngoại tuyến.
Chưa có artifact export từ AppContainer, cập nhật qua kênh phát hành tự động,
kéo vào Dashboard, benchmark toàn cây đồng tải hay so sánh với upstream.
Mốc hosted còn mở là chạy `write_file`, `create_file`, `apply_patch`,
`run_command`, `run_build`, `run_tests` từ plugin ChatGPT hiện có, đối chiếu
file và exit code trong cùng lượt. App permissions của ChatGPT vẫn áp dụng.

## Gateway Full Autonomous

Windows x64, Go 1.27.4. Dashboard tiếp tục dùng phiên localhost có CSRF và
lưu Runtime API Key của tunnel trong DPAPI. Handoff đưa mã lượt vào nguyên
prompt và chuyển kết quả về client qua `task_deliver`.

### Kiểm tra local và fixture

| Hạng mục | Trạng thái | Bằng chứng |
|---|---|---|
| Manual Approval, Full Autonomous và nhiều lời gọi ghi liên tiếp qua Secure MCP | PASS | `TestSecureTunnelFixtureRequiresTunnelAndChatGPTProof` dùng MCP HTTP với ingress giả lập, ghi và patch file thật, từ chối replay, path vượt scope và lượt hết hạn. Full Autonomous hoàn tất thao tác mà không cần quyết định Dashboard. |
| Khôi phục, dừng tác vụ và thu hồi quyền | PASS | `TestDashboardRestoresAndRevokesTrustedWorkspace` lưu rồi mở lại state, từ chối POST khác origin, kiểm tra key theo scope và thu hồi lượt. Cấp lại cùng path không khôi phục key cũ. |
| Kiểm tra module, vet và regression | PASS | `go mod tidy -diff`, `go mod verify`, `go vet ./...`, `go test -count=1 ./...` và `go test -race -count=1 ./...`. |
| Fuzz parser | PASS | Fuzz 3 giây cho cả `FuzzPatchPaths` và `FuzzReadFileWindow` trên Windows. |
| Release và cross-build | PASS | `go run ./scripts/release`, sau đó phát hành lại Gateway bằng `-gateway-only`. `go build -trimpath ./...` với CGO=0 đạt trên Windows, Linux và Darwin cho amd64/arm64. Runtime chỉ kiểm trên Windows x64. |
| EXE và shortcut Desktop | PASS | Shortcut hiện có mở EXE, giữ đường dẫn dữ liệu và đối số. `GET /health` trả 200 và `AUTOMATIC_WEB_BACKEND_BLOCKED`. SHA-256 khớp manifest, `1aa03a5bbce0be38e05c0f8f385d44b5e11846930e6c2e5ad9964e70ed4677ac`. |
| Coding loop trong EXE Windows x64 | PASS | `TestPackagedGatewayAppContainer` chạy bản EXE phát hành trong 107,49 giây. Manual yêu cầu quyết định Dashboard. Full Autonomous chạy write, create, patch, shell, Go build, test thất bại do lỗi fixture, sửa file rồi test lại thành công. Không có POST phê duyệt cho chuỗi tự động. |
| Cách ly, credential và dọn tiến trình | PASS | Cùng test EXE dùng canary cho file ngoài scope và biến bí mật, junction, hardlink, loopback và process con. Xác minh workspace gốc giữ nguyên trước các ghi từ shell, replay bị từ chối, hủy và timeout dọn process. |
| MCP tool server độc lập | PASS | `go build -trimpath ./cmd/cwl`, `cwl mcp-probe --invoke workspace_status` trả 19 tool và 14 read-only. Suite HTTP kiểm health, bearer và biên import với model provider. |
| Plan và Web handoff | PASS-MOCK | Codex CLI thật với services fixture. `TestCodexConsumesPlanProxy` và `TestCodexConsumesWebHandoff` đều exit 0. Web handoff nghiệm thu cả `task_deliver` và CLI fallback. |
| Coverage | Dưới 95% | Go đo statement coverage. Lượt thử theo package đo Gateway 64,0% và MCP server 42,2%. Không có số branch coverage từ Go coverprofile. |

### Tài khoản và công cụ thật

| Hạng mục | Trạng thái | Bằng chứng hoặc điều kiện |
|---|---|---|
| Tunnel tự kết nối khi mở shortcut | PASS | Bản Windows đang bàn giao dùng cấu hình và key DPAPI hiện có. Official tunnel-client trả liveness 200, readiness 200 và metric về poll thành công gần nhất. Đây là bằng chứng transport. |
| `read_file`, `workspace_status`, `list_files`, `search_files`, `git_status` | PASS theo báo cáo của người vận hành | Kết quả của phiên bản trước. Chưa chạy lại trong phiên nghiệm thu này. |
| `write_file`, `create_file`, `apply_patch`, `run_command`, `run_build`, `run_tests` | BLOCKED | Cần chạy plugin Codex Web Lite trong cuộc chat của người vận hành, với fixture Full Autonomous và đối chiếu nội dung thực, exit code, output. |
| ChatGPT app cho phép thực thi thường trực | BLOCKED | Tùy loại tài khoản, quyền kết nối và quản trị workspace. Full Autonomous áp dụng cho hàng chờ của Gateway. |
| Automatic Web Inference và Golden Live | BLOCKED | Cần tích hợp Web được cấp quyền cho việc gửi prompt tự động và một lượt coding thật. Web handoff hiện cần người vận hành gửi nguyên prompt. |
| Browser auto-click, sandbox toàn máy, chuyển sang paid API | NOT SUPPORTED | Hành vi thực thi dùng MCP và AppContainer. Gateway báo `AUTOMATIC_WEB_BACKEND_BLOCKED` với tuyến Web tự động. |

[Quy trình nghiệm thu live](V5-USER-GUIDE.md#mcp--secure-tunnel) ·
[Checkpoint](V5-RESUME.md).

## Gateway P0 Secure MCP Tunnel

Gateway V6 trên Windows x64, Go 1.27.4. Mốc hosted ghi ở `0582aa0`. Bản sửa
tiếp theo tập trung vào thời hạn fixture, discovery và xác nhận từng tool.
[Hướng dẫn vận hành](V5-USER-GUIDE.md#mcp--secure-tunnel).

### Kiểm tra trước bản sửa tại `0582aa0`

| Gate | Kết quả | Bằng chứng |
|---|---|---|
| Binary chính thức Windows x64 | PASS | `TestInstallOfficialWindowsClient` tải bản v0.0.22 qua mã Go, kiểm SHA-256 của ZIP và EXE và chạy `--version`. Đã kiểm `help quickstart`, `run --help` và `doctor --help`. |
| Liveness, readiness, active polling và tools/list | PASS | `TestOfficialManagedClientPollsFixture` chạy binary OpenAI thật với control plane loopback giả lập, kiểm hai bearer riêng, kênh poll `main` và kết quả discovery trả lại qua queue. |
| Discovery, receipt và phê duyệt của Secure Harness | PASS | `TestSecureTunnelFixtureRequiresTunnelAndChatGPTProof` xác minh probe loopback không tạo bằng chứng từ tunnel, kết quả đọc cần khớp thử thách và thao tác ghi cần phê duyệt Dashboard. |
| Bảo vệ key và xác thực Dashboard | PASS | `TestSecureTunnelDashboardKeepsRuntimeKeyOutOfStateAndHTML` xác minh endpoint cần phiên quản trị, từ chối binary bị thay và không render hoặc ghi key vào JSON. `internal/secret` kiểm tra DPAPI trong suite Windows. |
| EXE và HTTP smoke | PASS | Build bằng `go run ./scripts/release`. SHA-256 của Gateway đã chạy là `fc154183fde4a8dbdca148e379625987672c19d7997179674d05249c6a5bef88`. Dashboard tại `127.0.0.1:8787` dùng hồ sơ Edge hiện có. `GET /health` trả `ok` và `AUTOMATIC_WEB_BACKEND_BLOCKED`. CWL đóng gói trả 200 ở `/healthz` và 401 với POST `/mcp` thiếu bearer. |
| Mở Gateway từ Desktop | PASS | Dừng phiên trước qua Dashboard, mở shortcut `GPT Web Gateway - Codex Web Lite`, nhận PID mới và health 200 từ EXE đóng gói. Shortcut dùng thư mục dữ liệu của hồ sơ Edge hiện có. |
| Ghi, shell, Go build và Go test qua bản EXE | PASS | `TestPackagedGatewayAppContainer` xác minh phê duyệt Dashboard và cách ly workspace của EXE bằng fixture. |
| Kiểm tra không cần tài khoản | PASS | `go mod tidy -diff`, `go mod verify`, `go vet ./...`, `go test ./...`, `go test -race ./...`, fuzz 3 giây cho hai parser, cross-build CGO=0, `go build -trimpath ./cmd/cwl` và `cwl mcp-probe --invoke workspace_status`. Codex SIWC smoke dùng upstream mock. |
| Provider Web handoff | PASS | Codex thật, `cwl install --profile-only` với hai home cô lập. `TestCodexConsumesWebHandoff` hoàn thành một lượt fixture qua MCP `task_deliver` và một lượt qua `claim` / `push` / `finish`. |

### Kiểm tra bản sửa trên fixture Windows x64

| Gate | Kết quả | Bằng chứng |
|---|---|---|
| Verify Runtime và thu hồi `turn` | PASS | `TestSecureTunnelFixtureRequiresTunnelAndChatGPTProof` kiểm hạn 30 phút, giữ fixture còn hạn, thay workspace và challenge sau khi hủy context mô phỏng hết hạn, dọn thư mục cũ, từ chối mã cũ, form cũ và phê duyệt còn chờ. |
| Phân biệt các mốc và duyệt ghi | PASS | Cùng test xác minh polling, catalog loopback và `server/discover` chưa đủ để ghi nhận catalog qua tunnel. Chỉ `tools/list` trả công cụ mới đánh dấu discovery. Lượt đọc với catalog cached chứng minh Full Harness. Dòng thử thách phải khớp để xác nhận. Ghi cần duyệt Dashboard. Kiểm tra diff với `apply: false` không tạo kết quả ghi. |
| Bảo vệ key | PASS | `TestSecureTunnelDashboardKeepsRuntimeKeyOutOfStateAndHTML` trên Windows. |
| Regression Go và cross-build | PASS | `go mod tidy -diff`, `go mod verify`, `go vet ./...`, unit/integration và race trên Windows amd64. Fuzz `FuzzPatchPaths` và `FuzzReadFileWindow` trong 3 giây. CWL CGO=0 build trên Windows, Linux và Darwin cho amd64/arm64. |
| MCP HTTP và binary tunnel chính thức | PASS | `mcp-probe --invoke workspace_status` trả 19 tool, 14 read-only. `TestHTTPListenerRequiresTokenAndAnswersHealth` và `TestToolServerCannotReachTheModelProvider` đạt. `TestOfficialManagedClientPollsFixture` dùng binary thật với control plane giả lập. |
| EXE thử và AppContainer | PASS | `go build -trimpath` tạo `bin/GPT-Web-Gateway-mcp-verify.exe` với SHA-256 `8355c23106bf10bf669d69eecd6079f588126b1a9551847f1bfa028bd1d463e9`. `TestPackagedGatewayAppContainer` chạy shell, Go build và Go test qua EXE này với phê duyệt Dashboard và kiểm cách ly, đạt trong lượt chạy riêng 74 giây. Lần chạy cùng các cross-build hết thời gian ở bước Go test. |
| Plan smoke sẵn có | PASS-MOCK | `TestCodexConsumesPlanProxy` chạy Codex CLI thật với upstream loopback giả lập. |
| Web Handoff smoke sẵn có | FAIL | `TestCodexConsumesWebHandoff` hết thời gian trước khi Codex đưa yêu cầu vào hàng đợi. Kiểm duyệt tự động chặn chạy lại vì nằm ngoài phạm vi nghiệm thu tunnel. |

### Tài khoản, plugin và công cụ thật

| Gate | Kết quả | Điều kiện nghiệm thu |
|---|---|---|
| Secure Tunnel Connected, Tunnels Read + Use | PASS | Runtime key đã lưu bằng DPAPI và đã bật khôi phục kết nối. Dashboard ghi nhận Tunnels Read, Tunnels Use, liveness, readiness và active polling. `/health/control-plane` của tunnel-client thật trả trạng thái `polling` và `ok`. |
| Plugin, workspace association và schema đã lưu | BLOCKED | Cấu hình Gateway từ shortcut có tên Codex Web Lite và Tunnel ID hợp lệ. Trường Organization và ChatGPT Workspace tùy chọn đang trống. Cần đối chiếu phía plugin trong workspace đích, gồm Tunnel ID, Authorization, Tool Inventory và các action được bật. |
| Plugin Discovery | BLOCKED | Fixture trả catalog qua tunnel giả lập. Mốc hosted `0582aa0` chưa quan sát discovery. Chờ `tools/list` do phía ChatGPT chuyển xuống và đối chiếu catalog phía plugin. |
| MCP Full Harness Connected | BLOCKED | Chờ Gateway trả kết quả đọc khớp thử thách qua tunnel thật. |
| Live Tool Verified · `read_file` | BLOCKED | Chờ kết quả đọc qua tunnel thật và người vận hành đối chiếu dòng trong ChatGPT Web. |
| Live tool sau `read_file` · `write_file`, `apply_patch`, `run_command`, `run_build`, `run_tests` | BLOCKED | Cần kết quả và xác nhận riêng từng tool trên fixture. Ghi và lệnh cần Dashboard phê duyệt từng lần. |
| Live tool đọc bổ sung · `workspace_status`, `list_files`, `search_files`, `git_status` | BLOCKED | Chờ lượt gọi và đối chiếu riêng trong ChatGPT Web. |
| Automatic Web Inference và Golden Live | BLOCKED | Secure Tunnel là transport MCP. Gateway tiếp tục báo `AUTOMATIC_WEB_BACKEND_BLOCKED`. |

## Nghiệm thu riêng của GPT Web Gateway V6 · 2026-12-06

Đã chạy EXE Windows x64, dashboard launcher, HTTP smoke và fixture Claude
Code. Golden Web Live `BLOCKED`. [Nghiệm thu V6](V5-ACCEPTANCE-REPORT.md) ·
[Ma trận parity](V5-FEATURE-PARITY.md).

## Nghiệm thu riêng của GPT Web Gateway V2 · 2026-12-04

Baseline `e39082589e0f5d0259b7ff766c167477b9e6e53b`, Windows amd64,
Go 1.27.4. [Đặc tả và ma trận V2](GPT-WEB-GATEWAY-V2.md).

| Gate | Trạng thái | Bằng chứng |
|---|---|---|
| Claude Code chính thức | PASS-LOCAL | `2.1.336 (Claude Code)`; SHA-256 theo manifest chính thức và chữ ký Authenticode hợp lệ của Anthropic. |
| Kết nối và coding loop | PASS-MOCK | `TestClaudeCodeFixtureCodingTask` dùng Claude Code thật và fixture loopback, không có Claude OAuth hay Anthropic API key. Catalog GET và bốn lượt Messages SSE, tool results tăng 0 → 2 → 3 → 4. Hai Read, một Write và Bash; file Go đã sửa, suite Go fixture PASS và CLI trả session ID. |
| Tính tương thích đã quan sát | PASS-MOCK | `anthropic-version: 2023-06-01`, beta `claude-code-20250219`, `interleaved-thinking-2025-05-14`, `effort-2025-11-24`; system blocks, metadata, output_config, 3 tool schema và `max_tokens: 32000`. Khi không hỗ trợ thinking, fixture đặt `MAX_THINKING_TOKENS=0`. |
| MCP discovery | PASS-LOCAL | `TestMCPManagerDiscoversStandaloneCatalog` dùng MCP SDK client và Streamable HTTP test server. |
| Gateway Read Harness | PASS-LOCAL | `TestGatewayReadHarnessBindsToolsAndDeliveryToTurn` chạy MCP HTTP thật, kiểm tra bearer tách biệt, file read, path traversal, cách ly hai lượt, trả kết quả một lần và thu hồi capability sau hủy. |
| Persistence | PASS-LOCAL | `TestPersistentKeysAndInterruptedTurn` tạo, đổi tên, xoay, thu hồi khóa, reload từ đĩa và chuyển Running thành Interrupted. |
| Runtime và giao diện Windows | PASS-LOCAL | `TestRuntimeOwnsInstanceOnLoopback` kiểm thử listener, health, instance proof và graceful shutdown. Binary không đối số với APPDATA cô lập mở tab Web Admin trong Edge và hộp thoại bootstrap. Lượt mở thứ hai kết thúc với exit 0 trong khi instance đầu vẫn giữ cổng. Chưa thao tác double-click trong Explorer. |
| HTTP smoke từ artifact Windows | PASS-LOCAL | Hai lần chạy binary đóng gói với cùng thư mục fixture. Health 200, API thiếu key 401, key cũ còn hoạt động, catalog và số token có nhãn estimated đúng, POST dừng admin trả 202 và cả hai tiến trình exit 0. |
| Release | PASS-LOCAL | `go run ./scripts/release` tạo sáu binary Gateway CGO=0 tại `dist/gateway/`. SHA-256 khớp manifest. CWL có artifact và manifest riêng. Runtime ngoài Windows amd64 chưa chạy. |
| CWL connector containment | PARTIAL | `TestConnectorTurnHandleEndToEnd/native_containment` xác nhận từ chối trước side effect, kể cả sau fixture elicitation đúng yêu cầu, do host thiếu read isolation. |
| Go suite và race | PASS-LOCAL | `go test -count=1 ./...` gồm Claude fixture và `go test -race -count=1 ./...` chạy thành công trên Windows với thư mục tạm ngoài cây Git. |
| Fuzz parsers | PASS-LOCAL | 3 giây mỗi parser. `FuzzPatchPaths` 33.253 lượt, `FuzzReadFileWindow` 6.341 lượt. |
| CWL MCP probe | PASS-LOCAL | `cwl mcp-probe --invoke workspace_status` tìm 19 tool, 14 read-only, và invoke thành công. |
| CWL Plan và Handoff smoke | PASS-MOCK | Hai bài `TestCodexConsumesPlanProxy` và `TestCodexConsumesWebHandoff` chạy Codex thật với fixture trong cấu hình cô lập. |
| Live Gateway inference chỉ qua ChatGPT Web tự động | BLOCKED | `AUTOMATIC_WEB_BACKEND_BLOCKED`. Chưa xác minh được giao diện công khai cho Gateway gửi lượt từ Claude Code vào chat Web thường và nhận streaming inference qua cùng một luồng. Chưa chạy bài coding với model thật. |

### Xác minh quyền cho luồng ChatGPT Web tự động

- ChatGPT gọi các tool của plugin MCP. Quyền cài plugin, quyền workspace
  và phê duyệt tool chỉ cấp quyền cho các thao tác đó. Chúng không cấp
  quyền inference từ Claude Code qua một cuộc chat Web.
  [Kết nối MCP trong ChatGPT](https://help.openai.com/en/articles/12584461-connecting-custom-mcp-servers-in-chatgpt).
- OpenAI có `ui/message` cho UI plugin. Phạm vi Web của đặc tả Extended
  Message Sending là Work, loại trừ ChatGPT cổ điển. Tài liệu đã kiểm tra
  không xác nhận một hợp đồng inference và SSE cho Gateway bên ngoài.
  [Đặc tả OpenAI MCP Extensions](https://github.com/openai/mcp-extensions/blob/main/docs/spec.md#platform-support).
- Sign in with ChatGPT có thể cấp `chatgpt.tokens.use.direct` qua OAuth
  cho yêu cầu Responses API đủ điều kiện. Grant này không cấp quyền truy
  cập chat Web và nằm ngoài phạm vi nghiệm thu chỉ dùng Web chat.
  [OpenAI SIWC](https://developers.openai.com/siwc/token-sharing-open-source).
- Anthropic công bố không hỗ trợ dùng model ngoài Claude qua Claude Code.
  OpenAI hạn chế việc tự động trích xuất output từ dịch vụ người dùng.
  [Anthropic gateway](https://code.claude.com/docs/en/llm-gateway)
  · [OpenAI Terms of Use](https://openai.com/policies/terms-of-use/).

Không có OAuth consent hoặc credential nào cần yêu cầu người dùng cung
cấp cho luồng hiện tại. Điều kiện mở lại nghiệm thu là một giao diện được
OpenAI công bố hoặc cấp quyền rõ cho lượt Web chat khởi phát từ Gateway
và trả kết quả theo request. Lần xác minh này chưa gọi inference hay bật
billing và không thay đổi kết quả fixture.

### Phạm vi file của Gateway V2

- Launcher và kiểm thử Windows trong `cmd/gpt-web-gateway/{main.go,main_test.go,instance.go,instance_windows.go,instance_nonwindows.go}`.
- Provider, Messages, OpenAI, Web Admin, MCP Manager, persistence và các
  bài kiểm thử trong `internal/gateway/{admin.go,claude_test.go,harness.go,harness_test.go,manual.go,mcp.go,mcp_test.go,messages.go,openai.go,provider.go,provider_test.go,server.go,server_test.go,state.go,state_test.go}`.
- Tái sử dụng cấu hình thư mục riêng trong `internal/config/config.go`.
  Fixture approval và fail-closed trong `internal/app/conn_e2e_test.go`.
- Release và CI trong `scripts/release/{main.go,gateway.go}` và
  `.github/workflows/ci.yml`.
- Hướng dẫn, đặc tả và sổ nghiệm thu trong `README.md`, `PROJECT_SPEC.md`
  và `docs/{GPT-WEB-GATEWAY.md,GPT-WEB-GATEWAY-V2.md,ACCEPTANCE-REPORT.md,FEATURE-PARITY.md,PROGRESS.md,UPSTREAM.md}`.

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

## GPT Web Gateway độc lập · 2026-12-04

Go 1.27.4, Windows amd64. Base
`b13c481be36821b8d0228f82bce6386cf84c81e0` trên working tree có sẵn thay
đổi. [Hướng dẫn chạy](GPT-WEB-GATEWAY.md) · [Đối chiếu tính năng](FEATURE-PARITY.md).

### Fixture và build

| Gate | Trạng thái | Bằng chứng |
|---|---|---|
| Gateway protocol, bảo mật và cách ly | PASS | `go test -race -count=1 ./internal/gateway ./cmd/gpt-web-gateway`; kiểm tra SSE, vòng tool fixture, timeout, hủy, request riêng biệt, khóa thu hồi và admin. |
| HTTP thật trên Windows với nội dung fixture | PASS | Khởi chạy `dist/GPT-Web-Gateway.exe` trên một cổng loopback tạm. Health, đăng nhập, cấp khóa, list và HTTP 504 chạy qua TCP. Smoke trên binary cuối xác nhận phản hồi từ Web Admin đến các sự kiện kết thúc của Messages, Chat Completions và Responses SSE. |
| Build, cross-build và graph | PASS | `go run ./scripts/release` tạo binary CWL Windows. Gateway build `-trimpath` trên Windows amd64, CGO-off cross-build Linux amd64 và macOS arm64. `go list -deps` chỉ thấy `internal/gateway` và `internal/loopnet` trong repo. |
| Module, lint và MCP probe | PASS | `go mod tidy -diff`, `go mod verify`, `go vet ./...`; `cwl mcp-probe --invoke workspace_status` phát hiện 19 tool, gọi tool thành công. |
| Fuzz CWL | PASS | `FuzzPatchPaths` 19.166 lượt, `FuzzReadFileWindow` 9.145 lượt, mỗi parser 3 giây, exit 0. |
| Plan và Web Handoff của CWL | PASS | `TestCodexConsumesPlanProxy` và `TestCodexConsumesWebHandoff` dùng Codex thật, thư mục tạm và nội dung fixture. Cả hai exit 0 sau khi được cấp quyền chạy HTTP loopback. |
| Baseline trong sandbox Windows | FAIL | `go test ./...` trước khi thêm gateway gặp lỗi ACL thư mục tạm, loopback, rename và runtime. Không dùng báo cáo RC cũ thay cho kết quả phiên này. |
| Suite repo ngoài sandbox mạng | FAIL | `go test -count=1 -timeout=3m ./...` và bản `-race` đều exit 1 ở `TestConnectorTurnHandleEndToEnd/native_containment`. Test bị từ chối thực thi vì cần approval và phiên kiểm thử không có terminal phê duyệt. Các package khác, gồm gateway, pass ở cả hai lượt. |

### Live và packaging

| Gate | Trạng thái | Điều kiện hoặc giới hạn |
|---|---|---|
| Web inference, tài khoản và model live | BLOCKED | Không có tích hợp Web Direct được cấp quyền. Handoff trực tiếp với nhà cung cấp chưa chạy trong phiên này. |
| Claude Code thật, native approval, sửa file và subagent | BLOCKED | Không tìm thấy binary Claude Code. Anthropic loại trừ các model ngoài Claude khỏi phạm vi hỗ trợ. Fixture chỉ xác nhận phần giao thức. |
| Gateway-owned Full Harness, MCP manager, compaction và đếm token | NOT SUPPORTED | Gateway giữ chế độ client-owned tools và lịch sử do client gửi. |
| Installer/one-click, recovery và QA máy sạch | NOT SUPPORTED | Có binary Windows chạy được từ PowerShell. Chưa có installer hay wizard riêng cho Gateway. |

### Kịch bản nghiệm thu trong yêu cầu Gateway

| # | Kịch bản | Trạng thái |
|---|---|---|
| 01 | One-click startup | NOT SUPPORTED · có CLI và HTTP smoke. |
| 02 | Đăng nhập và cấp quyền tài khoản | BLOCKED · cần đường tích hợp và người vận hành cấp quyền. |
| 03 | Khám phá model tài khoản | BLOCKED · chỉ có định danh tuyến thủ công trong API. |
| 04 | Tạo và thu hồi API key | PASS · fixture xác nhận key thu hồi bị HTTP 401. |
| 05 | Suy luận text thật | BLOCKED · chưa kiểm chứng với tài khoản thật. |
| 06 | Streaming | PASS · fixtures Anthropic và OpenAI, SSE qua Windows HTTP đã được kiểm chứng. |
| 07–09 | Claude Code thật, dùng tool và sửa dự án | BLOCKED · thiếu Claude Code CLI và chưa có nghiệm thu với model thật. |
| 10 | Full Harness do gateway sở hữu | NOT SUPPORTED · fixture kiểm chứng tool handoff do client sở hữu. |
| 11 | MCP trong Gateway | NOT SUPPORTED · MCP probe của binary CWL riêng đã pass. |
| 12 | Subagents | BLOCKED cho Claude Code thật, NOT SUPPORTED cho gateway-managed. |
| 13 | Concurrent sessions | PASS cho request isolation qua fixture, NOT SUPPORTED cho vòng đời session có lưu trữ. |
| 14 | Long context | NOT SUPPORTED · body quá lớn bị từ chối, chưa xử lý giới hạn token hoặc compaction. |
| 15 | Cancellation | PASS · fixture hủy một request và từ chối kết quả gửi trễ. |
| 16 | Provider failure | PASS với fixture timeout và lỗi cuối stream; không có backend dự phòng. |
| 17 | Security | PASS cho kiểm tra key, admin, Host và Origin; Gateway không mở workspace. |
| 18 | Restart/recovery | NOT SUPPORTED cho phục hồi trạng thái; khóa và tác vụ hết hiệu lực khi dừng. |
| 19 | Zero Codex dependency | PASS cho graph và smoke của binary độc lập; QA máy sạch vẫn chưa chạy. |
| 20 | Release installation | NOT SUPPORTED · artifact preview chưa có installer. |

Artifact thử nghiệm `dist/GPT-Web-Gateway.exe`, 13.714.432 byte.
SHA-256 `63fe1196c28d0f61991161ca7db828b2fba2ade3cdd2f3939a3ddfd8a7971310`.

## GPT Web Gateway V3 Windows x64 · 2026-12-05

Bản preview mới nằm tại `dist/gateway/GPT-Web-Gateway.exe`. Bằng chứng native
Windows, fixture, các cổng live và trạng thái T01–T60 được ghi riêng trong
[V3 acceptance report](V3-ACCEPTANCE-REPORT.md).
# Gateway V8

Nghiệm thu Windows 10/11 x64 ngày 2026-12-06, dùng Go `1.27.4`.
`PASS` luôn đi kèm phạm vi máy cục bộ hoặc fixture. Việc cài client thật và
loopback hoạt động không xác nhận suy luận GPT live.

| Ca | Kết quả | Bằng chứng |
|---|---|---|
| T01–T03 | PASS · Windows | Installer dùng thư mục Gateway mới. Tải bản stable `2.1.332` từ Anthropic, xác minh SHA-256 theo manifest, PE amd64, Authenticode và `claude --version`. PATH, vị trí native và WinGet là các nguồn tìm bản đã cài. |
| T04–T05 | PASS · fixture với Claude Code thật | `TestManagedClaudeProfileUsesLocalMessages` chạy Claude Code qua `/v1/messages` loopback, model `chatgpt-web-manual` và key Gateway. Fixture nhận SSE, không nhận native tool nào. `TestOpenProjectsKeepIndependentKeysTurnsAndRecentState` chứng minh key được cấp tự động và chỉ tồn tại trong phiên. |
| T06 | PASS · Windows | Nút Open Project mở hộp thoại Select Folder của Windows. Chọn thư mục fixture trên D: trả về Dashboard và tạo profile phiên Claude Code riêng. |
| T07–T11 | PASS · Windows và fixture | EXE mở đồng thời hai console Claude Code `2.1.332` cho thư mục trống, không có Git trên C: và D:. Fixture đối chiếu working directory, khóa và file ghi cho từng turn. Bài kiểm Windows console xác minh stdin/stdout/stderr và working directory ở tiến trình con. |
| T12 | PASS · tích hợp Windows cục bộ | Menu `Open with GPT Web Gateway` đã đăng ký trong HKCU với `-project "%1"`. Lệnh native dùng data directory đã lưu, và instance đang chạy tiếp nhận hai yêu cầu mở thư mục trên ổ C: và D:. Chưa kiểm thao tác chuột phải bằng tay. |
| T13–T16 | PASS · Windows và fixture | Recent Projects mở lại thư mục C: trong Claude Code thật. Hai console dùng policy Full Autonomous đã lưu. Fixture đối chiếu khóa mới, hai turn ghi kết quả riêng và restart giữ metadata mà khóa cũ nhận 401. |
| T17 | PASS · tunnel thật | Gateway mở từ shortcut dùng lại cấu hình hiện tại và báo active polling. Khả năng tự cài lại tunnel-client khi bị thiếu chưa đo với tunnel thật. |
| T18–T22 | PASS · fixture | Workspace harness đo quyền đọc, ghi, từ chối traversal và loại trừ đường dẫn credential. `TestPackagedGatewayAppContainer` kiểm shell, Go build/test, credential, mạng và cây tiến trình. Lời gọi Full Autonomous đủ policy hoàn tất trước thời hạn của hàng chờ. |
| T23 | PASS · Windows và fixture | Stop All Tasks đóng console thật khởi chạy từ Folder Picker và Recent Projects. Fixture thu hồi turn đồng thời và hủy các request. Bài kiểm console Windows xác minh hủy Job Object. |
| T24–T25 | PASS · fixture | Claude Code thật dùng route Messages loopback và trả marker từ provider fixture. Tuyến Web thực thi handoff tới cuộc trò chuyện do người vận hành chọn và không có provider thay thế. |
| T26–T28 | PASS · fixture | Vào Open Project một lần cho mỗi thư mục, tự chọn lại policy đã lưu, cấu hình process riêng và cấp key tự động. |
| T29 | PASS · Windows | Shortcut Desktop giữ tham số hiện có và mở Dashboard V8 sau khi Gateway cũ dừng. Trang loopback có Open Project và báo `AUTOMATIC_WEB_BACKEND_BLOCKED`. |
| T30 | BLOCKED · Golden Live | Chưa có tích hợp Web inference tự động được cấp quyền và xác minh. Bài kiểm Claude Code dùng phản hồi fixture, và bài kiểm tunnel chỉ xác nhận transport. |

Kéo thả thư mục lên EXE hoặc shortcut dùng cùng đường dẫn native với
`-project`. Kéo thả vào trang Dashboard đang mở và subagents native trong
phiên Web handoff hiện là **NOT SUPPORTED**. Trạng thái tài khoản ChatGPT
được xem trong hồ sơ trình duyệt người dùng.

### Kiểm tra Go và release

- `go mod tidy -diff`, `go mod verify`, `go vet ./...`, `go test ./...` và
  `go test -race ./...` trên Windows. Hai fuzz target `FuzzPatchPaths` và
  `FuzzReadFileWindow` chạy 3 giây mỗi target.
- `CGO_ENABLED=0 go build -trimpath ./...` trên Windows, Linux và macOS cho
  amd64/arm64. `go run ./scripts/release` tạo `dist/gateway/GPT-Web-Gateway.exe`
  và SHA-256 kiểm khớp `dist/gateway/SHA256SUMS`.
- `cwl mcp-probe --invoke workspace_status` trả đủ 19 tools và HTTP smoke
  xác minh health cùng yêu cầu bearer. `TestCodexConsumesPlanProxy` và
  `TestCodexConsumesWebHandoff` chạy Codex thật với provider fixture, gồm giao
  `task_deliver` qua MCP và phương án CLI. Hai kết quả không xác minh tài
  khoản Plan live.
- Go coverage đo statements. Package `cmd/gpt-web-gateway` đạt 37,6% và
  `internal/gateway` đạt 68,5%. Coverage của `projects.go` đạt 65,5%, và
  `claude_install.go` đạt 51,0%. Folder Picker chưa được đo tự động. Mục
  tiêu 95% của kỹ năng `coverage-check` chưa đạt. Go coverprofile không cung
  cấp số đo branch coverage riêng.
## Launcher Claude Code 2.1.337 trên Windows · 2026-12-06

EXE Windows x64 được build lại qua `go run ./scripts/release -gateway-only`.
`dist/gateway/GPT-Web-Gateway.exe` khớp `SHA256SUMS` với SHA-256
`a530dc294ca6d8a4dccd7212309a5e2839a6457dd1222ab73093f3c19bf22842`.

| Hạng mục | Trạng thái và bằng chứng |
|---|---|
| Dùng lại Claude Code và launcher Windows | PASS · Bản cài `2.1.337 (Claude Code)` có Authenticode `Valid`, signer `Anthropic, PBC`. Đã bật `-claude-launcher enable`, đọc lại PATH registry, và kiểm tra PowerShell cùng CMD phân giải tới launcher. Không tải hoặc ghi đè EXE gốc. VS Code đã mở cần khởi động lại để kế thừa PATH. |
| Xác thực và thư mục hiện tại | PASS · Kiểm tra PowerShell đến màn hình trust, sau đó chạy `claude` từ CMD trong project trống ngoài repo. Sau hướng dẫn và xác nhận người dùng của Claude, CLI đi tới ô nhập mà không hiển thị đăng nhập. Dashboard thấy project chính xác chạy `autonomous` và lượt thử từ Claude Code. Client chỉ nhận Bearer loopback dùng theo phiên. Nhãn `API Usage Billing` của Claude Code vẫn hiện nhưng Gateway không gửi lượt tới Anthropic. |
| Tự khởi động Gateway và Secure MCP Tunnel | PASS · Sau khi đóng Gateway cũ đang rảnh, launcher chủ động chạy tiến trình Gateway mới và `tunnel-client` bằng cấu hình/DPAPI đã lưu. Dashboard đo polling thành công và MCP discovery. `/ready` trả HTTP 200 cho `manual_handoff`, với `web_automation=AUTOMATIC_WEB_BACKEND_BLOCKED`. Native session endpoint từ chối yêu cầu thiếu khóa (HTTP 401). |
| Full Autonomous và sandbox | PASS · `TestPackagedGatewayAppContainer` chạy EXE mới, xác minh `run_command`, `run_build`, `run_tests`, giới hạn workspace, truy cập mạng, đường dẫn nhạy cảm và dọn cây tiến trình. `TestTerminalProjectLease` xác minh khóa riêng, thu hồi khi đóng kết nối, Dashboard stop và chế độ Read Only đã lưu. Không bật tool native trên Windows. |
| Trả câu trả lời về đúng phiên | PASS · Fixture `TestManagedClaudeProfileUsesLocalMessages` dùng binary 2.1.337 thật, model catalog, Bearer không có Anthropic API key, không gửi native tools, phản hồi SSE. `TestOpenProjectsKeepIndependentKeysTurnsAndRecentState` kiểm MCP `task_deliver` vào đúng luồng Messages SSE bằng hai project riêng. Đây là fixture, không phải phản hồi ChatGPT thật. |
| ChatGPT connector hoàn tất một lượt thật | BLOCKED · Prompt thử đã tới Dashboard, nhưng người vận hành phải chuyển prompt sang cuộc trò chuyện ChatGPT có app MCP. Chưa có biên nhận `task_deliver` live cho lượt này. |
| Automatic Web inference | BLOCKED · `AUTOMATIC_WEB_BACKEND_BLOCKED`. Không có đường suy luận Web tự động được xác minh và không có fallback tài khoản/API. Anthropic không hỗ trợ dùng model ngoài Claude qua client. [Phạm vi hỗ trợ](https://code.claude.com/docs/en/llm-gateway). |

`go mod tidy -diff`, `go mod verify`, `go vet ./...`, `go test ./...`,
`go test -race ./...` trên Windows và fuzz 3 giây cho `FuzzPatchPaths` cùng
`FuzzReadFileWindow` đã qua. Cross-build `CGO_ENABLED=0` đạt trên Windows,
Linux và macOS cho cả amd64 và arm64. Đã chạy `cwl mcp-probe --invoke
workspace_status` và smoke HTTP MCP. Codex Plan và Codex Web Handoff đã qua
với Codex thật và upstream fixture, không kiểm chứng tài khoản SIWC hoặc
suy luận live.

## P0 · Launcher Windows và migration · 2026-12-06

Bản Windows x64 cài tại `%LOCALAPPDATA%\Programs\GPTWebGateway`.
EXE trong `dist\gateway`, EXE cài đặt và shim có cùng SHA-256
`1945c770c31efd68d112132a1652ce3a4f4ccff78334ec567d6dea012b473ea4`.

### Kiểm tra trên Windows thật

| Hạng mục | Kết quả |
|---|---|
| User PATH và phân giải lệnh | **PASS** · PowerShell 5.1.26100.9818, PowerShell 7.7.0 và CMD tìm thấy shim trước Claude Code native khi dùng PATH Windows mới. `claude --version` in `2.1.337 (Claude Code)`. |
| Dự án trên C, D và source repo | **PASS** · `claude` trong CMD trên ổ C, PowerShell 5.1 trên dự án ổ D và PowerShell tại `D:\codex-web-lite` đều mở Claude Code bản ký chính thức. Gateway ghi nhận đúng ba workspace. Hai dự án thử không có Git. |
| Folder Picker | **PASS** · Khởi chạy launcher tại thư mục người dùng và quan sát hộp thoại Windows **Chọn thư mục dự án** mở. Hủy lựa chọn đóng hộp thoại. |
| Cold start, tunnel và MCP | **PASS** · Lần thử đầu hết hạn 30 giây. Với giới hạn mới 75 giây, PowerShell từ ổ D tự khởi động Gateway, khôi phục tunnel và kiểm tra MCP trước khi mở Claude Code. Gateway báo `autonomous` và nhận lượt Web handoff thật ở localhost. |
| Credential và định tuyến | **PASS** · Claude Code thật qua CMD gửi marker `-p` vào Web handoff bằng khóa Gateway, không hiện đăng nhập. Quan sát lúc lượt chờ thấy một kết nối loopback và không thấy kết nối ngoài máy từ các tiến trình Claude do Gateway chạy. Phiên tương tác tới màn hình chọn giao diện và thông báo bảo mật của Claude. Các xác nhận gốc vẫn do người dùng thực hiện. |
| Bản cài, shortcut và dữ liệu | **PASS** · Migration xác minh backup và đích bằng SHA-256, giữ năm Recent Projects, khôi phục tunnel bằng vault DPAPI, và cập nhật shim, User PATH, shortcut Desktop và menu Explorer. Dữ liệu chạy ở `%LOCALAPPDATA%\GPT Web Gateway`. Nguồn cũ được lưu ngoài repo với ACL cũ. |
| VS Code Integrated Terminal | **BLOCKED** · Đã thoát và mở lại VS Code với PATH mới, rồi mở Integrated Terminal PowerShell. Prompt hiển thị `D:\codex-web-lite`. Chưa chạy `claude` trực tiếp trong Integrated Terminal. [Môi trường VS Code](https://code.visualstudio.com/docs/terminal/advanced#_process-environment). |
| Windows Terminal | **PASS** · Bản portable Windows Terminal 1.25.3131.0 x64 có chữ ký Microsoft và khớp SHA-256 bản phát hành. Tab CMD chạy `claude --version` trả `2.1.337 (Claude Code)` và lệnh `claude` đi qua shim. [Bản phát hành Microsoft](https://github.com/microsoft/terminal/releases/tag/v1.25.3131.0). |
| Đăng nhập ChatGPT trong Edge và trả kết quả qua app live | **BLOCKED** · Hồ sơ Edge đã được sao chép và đối chiếu. Chưa xác minh trạng thái đăng nhập bằng giao diện ChatGPT sau migration, và chưa có biên nhận `task_deliver` từ app live. |
| Automatic Web inference | **BLOCKED** · `AUTOMATIC_WEB_BACKEND_BLOCKED`. Tuyến đã chạy là Web handoff thủ công. |

### Kiểm thử và fixture

- `go mod tidy -diff`, `go mod verify`, `go vet ./...`, `go test ./...`, `go test -race ./...` và hai fuzz test `FuzzPatchPaths`, `FuzzReadFileWindow` chạy trên Windows. Cross-build `CGO_ENABLED=0` đạt trên Windows, Linux và macOS cho amd64 và arm64.
- `cwl mcp-probe --invoke workspace_status` và HTTP MCP smoke đạt. Native Codex Plan và Provider smoke đạt với upstream fixture. Provider smoke hoàn tất qua `task_deliver` trên MCP và qua `cwl web claim`/`push`/`finish` trong hai lượt riêng. Không dùng grant Plan live.
- Fixture dùng đúng Claude Code ký số kiểm tra model, Bearer loopback và Messages SSE. Test giữ phạm vi thư mục con, thu hẹp quyền đã lưu, bảo vệ dữ liệu Gateway và xử lý launcher update lỗi. EXE đóng gói chạy đạt `TestPackagedGatewayAppContainer` với `run_command`, `run_build` và `run_tests`.
- Coverage có file dưới 95%. Go coverprofile đo statement và không cung cấp số liệu branch riêng.

## P0 · Gateway ChatGPT Web hai chiều · 2026-12-06

### Kiểm tra cục bộ

| Hạng mục | Kết quả |
|---|---|
| Nhận request Claude Code và định tuyến đúng session | **PASS · fixture**. `TestOpenProjectsKeepIndependentKeysTurnsAndRecentState` dùng hai key riêng, hai request Messages SSE và hai capability. Giao kết quả cho một request không kết thúc request kia. |
| Context, workspace MCP, tool results và final | **PASS · fixture**. Cùng turn gọi `task_context`, `create_file`, `read_file` và `task_deliver` qua ingress tunnel cục bộ. Test xác minh nội dung từ tool result và `message_stop` trên SSE. |
| Timeout, cancellation và retry | **PASS · fixture**. Test từ chối giao khi workspace call đang chờ, chấp nhận xác nhận lại cùng câu trả lời, từ chối nội dung khác và capability cũ trên workspace. `TestManualTurnCloseWakesIndependentWaiter` kiểm tra đóng lượt đánh thức `Run`. |
| Inference delta từ ChatGPT Web | **BLOCKED**. SSE của Gateway gửi ping và câu trả lời cuối từ `task_deliver`. Chưa có stream delta từ Web. |

Go 1.27.4 trên Windows đã chạy `go mod tidy -diff`, `go mod verify`,
`go vet ./...`, bộ Go test đầy đủ với Claude Code thật trong fixture,
`go test -race ./...`, hai fuzz target `FuzzPatchPaths`, `FuzzReadFileWindow`
và build `-trimpath`. `cwl mcp-probe --invoke workspace_status` và HTTP MCP
smoke đạt. Native Codex Plan và Codex Web Handoff smoke dùng Codex thật cùng
upstream fixture. Smoke Web kiểm cả `task_deliver` lẫn CLI copyback.
Cross-build `CGO_ENABLED=0` đạt trên Windows, Linux và macOS amd64/arm64.
`TestPackagedGatewayAppContainer` xác minh EXE chạy `run_command`, `run_build`
và `run_tests` trong AppContainer với workspace fixture.
Coverage theo statement của các file runtime đã sửa nằm trong khoảng 43,8–88,7%,
chưa đạt mục tiêu 95%. Go coverprofile không báo phần trăm branch riêng.

### Tài khoản ChatGPT thật

| Hạng mục | Kết quả |
|---|---|
| Claude Code → `task_context` → MCP Full Autonomous → `task_deliver` → Claude Code | **BLOCKED**. Gateway hiện tại đang giữ thư mục dữ liệu và tunnel. Cần chạy bản thử với tunnel của workspace và gửi prompt của chính request Claude Code vào ChatGPT Web có Full MCP. |
| Automatic Prompt Transfer | **BLOCKED** (`AUTOMATIC_WEB_BACKEND_BLOCKED`). Thiếu hợp đồng ChatGPT Web được cấp quyền cho việc gửi turn, nhận stream và hủy hoặc đối soát đúng turn. [Đối chiếu upstream](UPSTREAM.md#p0--bidirectional-chatgpt-web-bridge--2026-12-06). |

Ca live sử dụng workspace thử riêng với `nonce.txt` và một `go test ./...`.
Gửi một lượt từ Claude Code, dán prompt chuyển giao vào ChatGPT Web có app MCP
và chờ `task_context`, đọc nonce, ghi và đọc lại file, chạy test rồi gọi
`task_deliver`. Đối chiếu nội dung file, kết quả test và nonce trong output của
chính request Claude Code. Ghi lại tool, kết quả và thời điểm đã đối chiếu.
Biên nhận MCP xác nhận Gateway đã nhận câu trả lời. Output của Claude Code xác
nhận phía client đã nhận câu trả lời. Fixture discovery của tunnel chạy riêng
và không có request Claude Code để đối chiếu.

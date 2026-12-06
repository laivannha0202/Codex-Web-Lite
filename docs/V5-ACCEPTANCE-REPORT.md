# Nghiệm thu Gateway V6 · 2026-12-06

Windows 11 24H2 x64 build 26100, Go 1.27.4, Claude Code 2.1.336, Codex CLI 0.174.0-alpha.17. Nguồn Gateway là working tree trên `813d18e40304`. Upstream v6.2.1 tại `7e18e5217b468393b84dbd648fb26def90f468f1`.

## Runtime Windows

| Gate | Expected | Actual và bằng chứng | Trạng thái |
|---|---|---|---|
| Artifact | EXE Go Windows x64 và manifest khớp | `go run ./scripts/release -gateway-only`. EXE 13.896.704 byte, SHA-256 `5f41b66d0be102467e6c32b959ee73621d60db679a06eb1e450953c58b8f5f00`. `TestPublishGatewayRestoresPreviousPair` xác minh cặp artifact cũ được phục hồi khi publish dở. | PASS-LOCAL |
| Launcher và Dashboard | EXE mở Dashboard bằng phiên cục bộ | Smoke xác minh bootstrap 303, Dashboard 200 và hiển thị `AUTOMATIC_WEB_BACKEND_BLOCKED`. Luồng mở hồ sơ Edge chạy qua POST cùng origin, phiên Admin và CSRF. Edge thật khởi tạo và mở lại cùng profile thử nghiệm. | PASS-LOCAL |
| Package Windows offline | Install, verify hash, update, rollback và uninstall trong thư mục thử nghiệm | Unit test từ chối hash sai và thư mục không thuộc Gateway. Smoke dùng EXE thật cài hai phiên bản theo thứ tự, kiểm tra checksum, khôi phục bản cũ và gỡ executable. Bản rollback còn nguyên. | PASS-LOCAL |
| Source và billing mặc định | Lỗi rõ khi Web chưa cấp quyền. Catalog rỗng. Không dùng model khác. | `TestDefaultWebRouteRequiresAuthorizationAndHasNoFallback` xác minh auth 401, mọi endpoint inference 503, catalog rỗng và action SIWC 404. EXE tái hiện health 200, ready 503, auth 401, catalog rỗng và Messages 503. | PASS-LOCAL |
| Workspace harness | Bearer riêng, scope lượt, ghi sau phê duyệt, chặn replay và thu hồi | `TestGatewayReadHarnessBindsToolsAndDeliveryToTurn`, `TestWorkspaceHarnessRequiresDashboardApprovalForEachWrite`, `TestListingDoesNotConsumeDecision`. Deny không tạo thư mục; allow ghi đúng nội dung; replay và thao tác sau `task_deliver` bị từ chối. | PASS-LOCAL |
| Khóa và quyền nhiều workspace | Scope được giữ ở key và mỗi turn, quyền ghi riêng theo root, không tạo phê duyệt trùng | `TestNamedHarnessPinsWorkspaceToClientKeyAndTurn` chạy hai lượt song song với cùng tên file ở hai root, từ chối quyền ghi ở root chỉ đọc và từ chối key cũ nếu cấu hình alias trỏ sang thư mục khác. `TestWorkspaceHarnessRequiresDashboardApprovalForEachWrite` xác minh `create_file` không ghi đè, request trùng đang chờ không sinh thêm phê duyệt và replay sau phê duyệt bị từ chối. Smoke EXE cấp key cho workspace có tên và đọc catalog manual. | PASS-LOCAL |
| Quản lý nhiều MCP server | Thêm, tắt, bật, gỡ, phục hồi cấu hình và xem schema qua discovery | `TestMCPServersPreserveLegacyEndpointAndIndependentState`, `TestMCPManagerDiscoversStandaloneCatalog`. Smoke EXE cuối lưu hai endpoint độc lập trên Dashboard. MCP disabled bị từ chối kiểm tra. | PASS-LOCAL |
| Shutdown và single instance | Có chứng minh instance, dừng sạch | `TestRuntimeOwnsInstanceOnLoopback` xác minh mở lại cùng instance. Smoke EXE nhận Admin stop 202 và exit 0. Instance dùng để kiểm tra Edge cũng dừng qua endpoint Admin đã xác thực. | PASS-LOCAL |
| Regression Go | Format, module, vet, test và race đều đạt | `gofmt`, `go mod tidy -diff`, `go mod verify`, `go vet ./...`, `go test ./...`, `go test -race ./...`. Fuzz ba giây mỗi parser, `FuzzPatchPaths` 18.307 lượt, `FuzzReadFileWindow` 11.795 lượt. Go statement coverage 50,0% toàn repo và 62,6% cho `internal/gateway`. Không đạt mốc tham chiếu 95%; repo không khai báo mốc coverage bắt buộc. Go coverprofile không đo branch coverage. | PASS-LOCAL cho kiểm thử; coverage dưới mốc tham chiếu |
| CWL độc lập | Build Go và giữ boundary MCP | `CGO_ENABLED=0 go build -trimpath` cho `cmd/cwl`, probe 19 tools và gọi `workspace_status`, HTTP `/healthz` 200 và `/mcp` thiếu bearer 401. | PASS-LOCAL |
| Hiệu năng | Đo cây process trong workload thử nghiệm | Startup 189 ms. Gateway headless peak 2 process, với Edge peak 23 và tổng working set 1.418.919.936 byte. Cleanup quan sát 0 process fixture ở cuối. Workload live còn mở. | PARTIAL |

## Provider fixture

| Gate | Expected | Actual và bằng chứng | Trạng thái |
|---|---|---|---|
| Claude Code native loop | Client thật gửi Messages streaming, dùng tools local và resume phiên fixture | `TestClaudeCodeFixtureCodingTask` xác minh Read song song, Bash thấy lỗi, Write, Bash thành công, MCP Streamable HTTP và resume giữ lịch sử. Bash ở đây chỉ chạy test fixture do bài kiểm thử tạo và cấp quyền cho command cố định. Launcher Gateway chặn shell tool native trên Windows. | PASS-MOCK |
| Claude Code subagent | Duy trì model và đưa kết quả Agent về lượt cha | Lần thử background trả biên nhận khởi chạy trước nội dung child. Fixture dùng chế độ foreground để xác minh Claude Code thực hiện lượt child và đưa kết quả về lượt cha. Launcher buộc subagent dùng model được chọn. | PASS-MOCK cho foreground |
| Claude Code compaction | Client gửi request `/compact` và dùng lại summary trong phiên | Fixture ghi nhận header `compaction/manual`, trả tóm tắt có mã đánh dấu và xác minh lượt resume tiếp theo gửi lại đúng tóm tắt. | PASS-MOCK cho compaction thủ công |
| CWL Plan proxy | Client Codex thật dùng Responses qua upstream fixture | `TestCodexConsumesPlanProxy`, gồm `app-server_initialize`. | PASS-MOCK |
| CWL Web handoff | Cài profile cô lập, một lượt nhận qua MCP và một lượt qua CLI | `TestCodexConsumesWebHandoff`, kết thúc bằng `task_deliver`; fallback được kiểm qua `web claim/push/finish`. | PASS-MOCK |

## Tài khoản, Web live và phát hành

| Gate | Expected | Actual và bằng chứng | Trạng thái |
|---|---|---|---|
| Login và persistence thật | Đăng nhập trực tiếp, duy trì phiên, đổi tài khoản và logout | Hồ sơ Edge riêng đã mở và mở lại với cùng đường dẫn. Chưa kiểm tra phiên có tài khoản thật hoặc đăng xuất trong ChatGPT. | NOT-TESTED |
| Golden Web Live | Claude Code dùng GPT thật qua tích hợp được cấp quyền, thực hiện tool loop và pass Go tests nguyên bản | `scripts/gateway-golden` tạo workspace, baseline xác nhận `TestReceiveAccumulatesStock` và `TestTransferConservesStock` thất bại như dự kiến. Chưa có đường Web đủ quyền và giao thức cho Golden. | BLOCKED |
| Shell/build/test trên Windows native | Mỗi lệnh chạy sau phê duyệt trong sandbox Windows được xác minh | Anthropic xác nhận Windows native không có sandbox cho tool chạy lệnh; launcher chặn `Bash`, `PowerShell` và `Monitor`. `wsb.exe` chưa có trên máy test. API Win32 experimental chưa qua thử nghiệm cách ly và Gateway giữ ba tool lệnh ngoài catalog. | BLOCKED |
| Catalog, streaming thật, compaction, agents, ảnh và file | Cùng provider Web và model thật | Chưa có tích hợp được cấp quyền; các thiếu sót runtime ghi theo hàng trong ma trận. | BLOCKED hoặc UNSUPPORTED |
| Windows 10, logon thật và auto-update | Kiểm tra trên host tương ứng và kênh phát hành có xác thực | Kiểm thử trên Windows build 26100.9974; update offline được kiểm theo hash. Kênh tải tự động và chữ ký phát hành chưa có. | NOT-TESTED hoặc UNSUPPORTED |

[Ma trận đầy đủ](V5-FEATURE-PARITY.md) · [Giới hạn benchmark](V5-BENCHMARK.md).

## Xác minh bổ sung trên `7eb9d37`

| Gate | Trạng thái | Bằng chứng mới |
|---|---|---|
| Windows x64 EXE và package | PASS-LOCAL | `go run ./scripts/release -gateway-only`; EXE 13.896.704 byte, SHA-256 `e5775127628306a46d1b4c4fb9fafdcc12fdd1417b91f1aef31ed557f0a67d26`. Cài, cập nhật bằng PE fixture, rollback và gỡ qua EXE. Test từ chối rollback bằng bản PE sai hash, giữ nguyên file đang dùng, dọn file staging, rồi rollback thành công bằng đúng bản lưu. |
| AppContainer trên Windows 11 x64 | PASS-LOCAL cho fixture | `TestWindowsAppContainerIsolation` với `CWL_VERIFY_APPCONTAINER=1` và `CWL_VERIFY_APPCONTAINER_GO=1`. Cmd builtin, `go build .` và `go test .` chạy với toolchain/cache riêng. Đối chứng xác nhận sandbox từ chối đọc và ghi ngoài thư mục fixture, chặn TCP/UDP IPv4 loopback. Đóng Job Object kết thúc parent và descendant. [Phạm vi](V5-UPSTREAM-AUDIT.md#sandbox-cho-gateway-owned-commands). |
| Shell/build/test sản phẩm | BLOCKED | Còn thiếu runner production liên kết approval theo lượt và các kiểm tra ranh giới được nêu trong khảo sát sandbox. Gateway tiếp tục chặn shell tools native. |
| Provider, auth và recovery | PASS-LOCAL | Ba stream từ chối tool call thiếu định danh hoặc stream thiếu sự kiện kết thúc. Sau restart, phiên Admin cũ không thể thu hồi key, key hợp lệ vẫn hoạt động. Mở Edge qua Dashboard để bắt đầu nghiệm thu không làm readiness đổi trạng thái. |
| Test Go và Claude Code | PASS-LOCAL / PASS-MOCK | `go mod tidy -diff`, `go mod verify`, `go vet ./...`, suite Go, race toàn repo và chạy lại race trên các package đổi, fuzz hai parser (63.171 và 19.838 lượt), MCP probe 19 tools. Claude Code 2.1.336 chạy lại streaming, tool loop, MCP, resume, subagent foreground và `/compact` trên loopback fixture. |
| Statement coverage | 50,2% toàn repo | Tăng từ 50,0%. Gateway tăng từ 62,6% lên 63,4%. `internal/gateway/provider.go` đạt 43/54 statement (79,6%). Go coverprofile không đo branch coverage. |
| ChatGPT Web login, restart và sign out | Chờ người vận hành | EXE mới đã mở Dashboard từ profile thử riêng, `/health` 200 và `/ready` 503. Bước xác thực tài khoản, giữ phiên sau restart, đăng xuất và đăng nhập lại cần xác nhận trong Edge. [Quy trình](V5-LOGIN.md#đối-chiếu-v621-và-nghiệm-thu-thật). |
| Automatic Web và Golden Live | BLOCKED | `/ready` tiếp tục trả `AUTOMATIC_WEB_BACKEND_BLOCKED`. Cần chính Gateway được OpenAI cấp quyền dùng giao diện ChatGPT Web đáp ứng model discovery, streaming theo lượt, native tool call/result và cancellation. [Yêu cầu tích hợp](V5-UPSTREAM-AUDIT.md#điều-kiện-duy-nhất-của-automatic-web). |

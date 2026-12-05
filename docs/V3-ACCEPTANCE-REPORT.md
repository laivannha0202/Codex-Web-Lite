# Nghiệm thu Gateway V3 Windows x64

Ngày 2026-12-05. Windows 11 24H2 x64 build 26100.9974, Go 1.27.4, baselined tại `5e75b595c95165369446b6d1e10822dd15277e94` với thay đổi V3 trong working tree. Claude Code native 2.1.336.

## Dashboard tự mở trên Windows

| Check | Trạng thái | Bằng chứng |
|---|---|---|
| Artifact cập nhật | PASS-LOCAL | `go run ./scripts/release -gateway-only`, 13.248.512 byte. SHA-256 `807078012017a4ea7b5b6e4a63b82235432faf965f07b40e836be44f560a9e58`. |
| Mở EXE và mở lại | PASS-LOCAL | Chạy EXE qua Windows với trình duyệt mặc định. Tiêu đề cửa sổ chuyển thành `Dashboard · GPT Web Gateway`. Lần chạy sau mở Dashboard của runtime đang hoạt động. |
| Phiên quản trị | PASS-LOCAL | Smoke EXE xác minh vé chỉ dùng một lần, HTTP 303 về `/`, Dashboard hiện ngay và thư mục mới không tạo kho mật khẩu cũ. Test Go chặn vé giả, hết hạn, HEAD, prefetch, Host và Origin sai. |
| CSRF, API key và restart | PASS-LOCAL | EXE kiểm tra Origin của POST quản trị. Cookie Dashboard không cấp quyền API. API key đã cấp tiếp tục dùng được sau restart, phiên quản trị cũ hết hiệu lực, thoát sạch. |
| Regression | PASS-LOCAL / PASS-MOCK | `go mod tidy -diff`, `go mod verify`, `go vet ./...`, bộ test Go Windows, race cho Gateway và CLI, fixture Claude Code 2.1.336 với MCP cục bộ. |

## Kết quả native Windows của baseline V3

| Check | Trạng thái | Bằng chứng |
|---|---|---|
| Artifact | PASS-LOCAL | `go run ./scripts/release -gateway-only`, 13.247.488 byte. Metadata `windows/amd64`, `CGO_ENABLED=0`, `-trimpath`. `Get-FileHash` khớp manifest `4ac8c4ebe27aa293824c8944e44866140b0bce550a03cb6d0417ef02ae235f70`. |
| Web Admin và single-instance | PASS-LOCAL | EXE thật, data dir và port tạm. `/health` công bố `chatgpt_plan`, `AUTH_REQUIRED`. `/ready` 503, invalid key 401, key issuance trước xác minh 409. Candidate thứ hai cùng data dir exit 1. |
| Restart và exit | PASS-LOCAL | Admin POST restart trả 202, instance proof đổi, đăng nhập lại thành công, exit 202 và tiến trình thoát mã 0. |
| Go quality gates | PASS-LOCAL | `gofmt`, `go mod tidy -diff`, `go mod verify`, `go vet ./...`, `go test -count=1 -timeout=4m ./...`, `go test -race -count=1 -timeout=5m ./...` với MinGW native. |
| Fuzz parser | PASS-LOCAL | 5 s mỗi parser. `FuzzPatchPaths` 123.263 lượt và `FuzzReadFileWindow` 30.050 lượt, không có crasher. |
| Cwl MCP regression | PASS-LOCAL | Build `-trimpath` và `mcp-probe --invoke workspace_status` với 19 tools, 14 read-only. Không dùng để chứng minh Gateway inference. |
| Tiến trình idle | PASS-LOCAL | Smoke đo 13,47 MiB working set và 46,21 MiB private bytes. Lần đo riêng sau warm-up ghi mười mẫu ở 24,96 MiB working set và 48,18 MiB private bytes. [Điều kiện đo](V3-BENCHMARK.md). |

Lần chạy trong sandbox mặc định gặp chặn loopback và ACL. Native suites ngoài sandbox được phê duyệt. Sau khi phát hiện Git khám phá repo cha và sửa cả trường hợp dry-run patch ở workspace không có repo, hai suite unit và race đều đạt.

## Fixture có client thật

| Check | Trạng thái | Bằng chứng |
|---|---|---|
| Responses HTTP/SSE | PASS-MOCK | `TestOpenResponsesUsesPlanGrantAndTerminalStatus` đo body, Bearer fixture, incremental text, usage và lỗi stream. |
| Claude Code native loop | PASS-MOCK | `TestClaudeCodeFixtureCodingTask` xong trong 15,89 s ở lần chạy cuối. Hai Read cùng turn, Bash nhận failing assertion, Write, Bash pass, rồi MCP `verify_workspace`. Lượt cuối trả marker fixture. Test Go chạy độc lập sau lượt đạt. |
| Codex Plan | PASS-MOCK | `TestCodexConsumesPlanProxy`, native Codex với model fixture và profile cô lập. |
| Codex Web Handoff | PASS-MOCK | `TestCodexConsumesWebHandoff`, `cwl install --profile-only` với CWL_HOME/CODEX_HOME tạm. Hai turn thật kết thúc qua MCP `task_deliver` và CLI `claim/push/finish`. Nội dung fixture. |

## Golden live

**BLOCKED**. EXE thật đã mở instance nghiệm thu riêng. `/health` báo `AUTH_REQUIRED` và `/ready` trả 503 trong lần kiểm tra. Chưa có operator consent SIWC, model slug do operator chọn hoặc request suy luận live. Workspace `D:\codex-web-lite\.tmp\golden-v3-df5c41e9a7` đã được tạo và xác nhận hai lỗi baseline `stock should accumulate` và `transfer must conserve stock`. [Quy trình xác minh Golden](V3-USER-GUIDE.md#build-và-chạy-golden).

SIWC Preview giới hạn một số tham số như `max_output_tokens`, hosted MCP và tool search. Anthropic xác định phạm vi hỗ trợ Claude Code chỉ cho Claude models. Đối với Gateway, inference, capability và tool behavior trên ChatGPT phải được nghiệm thu theo từng model và phiên bản Claude Code. [SIWC Preview](https://developers.openai.com/siwc/token-sharing-open-source/preview-limitations) · [Claude Code Gateway](https://code.claude.com/docs/en/llm-gateway).

## Kịch bản T01–T60

Áp dụng cùng bản source và môi trường ghi trên. Các hàng live bên dưới cần grant Plan và model thật, trừ trường hợp nêu rõ điều kiện khác. PASS-LOCAL và PASS-MOCK chỉ mang phạm vi trong cột bằng chứng.

| ID | Mong đợi | Kết quả và trạng thái |
|---|---|---|
| T01 | Khởi động và Admin | PASS-LOCAL. EXE mở cửa sổ có tiêu đề Dashboard, lần mở lại dùng runtime đang chạy. |
| T02 | Consent và grant thật | BLOCKED. Chờ người vận hành cấp quyền. |
| T03 | Catalog account thật | BLOCKED. Cần grant. |
| T04 | Chọn model có quyền | BLOCKED live. Fixture chọn được model fixture. |
| T05 | Claude Code thật | PASS-MOCK trên 2.1.336. |
| T06 | Text từ model thật | BLOCKED. |
| T07 | SSE inference thật | BLOCKED live. Delta và terminal PASS-MOCK. |
| T08 | Model yêu cầu Read | BLOCKED live. Claude đã gọi Read ở fixture. |
| T09 | Phân tích lỗi chưa có đáp án | BLOCKED. Workspace baseline có hai lỗi. |
| T10 | Model quyết định sửa | BLOCKED live. |
| T11 | Native Write/Edit | PASS-MOCK cho Write. Live và Edit chưa chạy. |
| T12 | Native test command | PASS-MOCK. Bash chạy test thật trên project fixture. |
| T13 | Model phân tích kết quả fail | BLOCKED live. Fixture nhận assertion đúng. |
| T14 | Chỉnh lại và rerun tới pass | BLOCKED live. Fixture chạy Bash lại và pass. |
| T15 | Review diff và tổng hợp | BLOCKED live. |
| T16 | Nhiều tool calls một lượt | PASS-MOCK. Hai Read. |
| T17 | Tool result đúng ID | PASS-MOCK qua chuỗi Read, Bash, Write, Bash và MCP. |
| T18 | Native MCP invocation | PASS-MOCK. MCP transport và handler thật, call do fixture chỉ định. |
| T19 | Gateway MCP scope | PASS-LOCAL cho read harness và turn capability. Gateway-owned write/exec còn thiếu. |
| T20 | Context nhiều lượt | PASS-MOCK với tool history và nhiều vòng Messages. |
| T21 | Context compaction | BLOCKED live. Gateway không có compaction riêng. |
| T22 | Resume sau compaction | BLOCKED live. |
| T23 | Subagents | BLOCKED live. |
| T24 | Parallel agents | BLOCKED live. |
| T25 | Image input | NOT SUPPORTED trong adapter hiện tại. |
| T26 | Attachment input | NOT SUPPORTED trong adapter hiện tại. |
| T27 | Reasoning effort | BLOCKED live. Adapter chuyển effort sang Responses. |
| T28 | Hủy inference | PASS-MOCK cho client disconnect. Hủy provider thật chưa chạy. |
| T29 | Hủy native tool | NOT TESTED với Claude Code. Job Object riêng có unit test. |
| T30 | Timeout | PASS-MOCK với timeout provider fixture. |
| T31 | Network interruption | PASS-MOCK. Stream truncated bị từ chối. |
| T32 | Authorization hết hạn | PASS-MOCK cho refresh store. Expiry live chưa chạy. |
| T33 | Consent bị thu hồi | PASS-MOCK với kiểm thử revoke. Thu hồi account thật chưa chạy. |
| T34 | Model ngoài quyền | PASS-MOCK với catalog fixture và kiểm tra slug. |
| T35 | Usage limit | PASS-MOCK với terminal code và route fail-closed. Chưa đo hạn mức thật. |
| T36 | Giữ đường billing Plan | PASS-LOCAL qua cấu hình endpoint, không có fallback trong transport. Kiểm toán billing live chưa chạy. |
| T37 | Giữ tuyến suy luận ChatGPT | PASS-LOCAL cho routing Gateway. Network trace Claude Code live chưa chạy. |
| T38 | Session đồng thời | PASS-MOCK với cách ly request. Native sessions đồng thời live chưa chạy. |
| T39 | Cách ly account và turn | PASS-LOCAL cho key scope và gateway turn binding. Chưa kiểm toán concurrent live. |
| T40 | Approval allow | PASS-LOCAL trong CWL MCP tests. Claude Code operator gate live chưa chạy. |
| T41 | Approval deny | PASS-LOCAL trong CWL MCP tests. Claude Code operator gate live chưa chạy. |
| T42 | Ngoài trusted root | PASS-LOCAL ở jail Gateway/CWL. Native Claude policy phụ thuộc cấu hình. |
| T43 | Path traversal | PASS-LOCAL qua workspace và MCP tests. |
| T44 | MCP credential sai | PASS-LOCAL với bearer bị từ chối. |
| T45 | Gateway API key sai | PASS-LOCAL. EXE thật trả 401. |
| T46 | Restart Gateway | PASS-LOCAL. Instance proof đổi, process tiếp tục phục vụ. |
| T47 | Persistent config | PASS-LOCAL với key/state restart tests. Restore receipt Plan live chưa chạy. |
| T48 | Khôi phục interrupted task | PASS-LOCAL cho metadata Running → Interrupted. Replay inference chưa có. |
| T49 | Shutdown sạch | PASS-LOCAL. EXE exit 0 sau Admin Stop. |
| T50 | Không orphan | PASS-LOCAL cho cơ chế Job Object qua `TestJobObjectKillsTreeWhenHandleCloses`. Chưa giám sát cây Claude live. |
| T51 | Installer | NOT SUPPORTED. Bản portable có checksum. |
| T52 | Uninstall | NOT TESTED trên máy sạch. Có quy trình gỡ portable. |
| T53 | Config restore | PARTIAL. Phục hồi state khi restart, backup/restore installer chưa có. |
| T54 | Update integrity | PARTIAL. SHA-256 artifact có sẵn, updater và kênh xác thực chưa có. |
| T55 | Rollback | NOT SUPPORTED cho Gateway preview. |
| T56 | Idle benchmark | PASS-LOCAL cho mười mẫu liên tiếp trong chín giây. Chưa có chuỗi đo dài. |
| T57 | Full coding benchmark | BLOCKED. Cần Golden live. |
| T58 | Long soak | NOT TESTED. |
| T59 | Log secret | PASS-LOCAL cho DPAPI và redaction trong fixtures. Live trace chưa chạy. |
| T60 | Đích mạng và billing | BLOCKED live. Review đường gọi chính thức đã thực hiện. |

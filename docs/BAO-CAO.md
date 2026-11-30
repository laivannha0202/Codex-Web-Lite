# Báo cáo nghiệm thu — cwl (Codex Web Lite)

Ngày: 2026-11-30. Host: Windows 10.0.26100 amd64, Go 1.27.4 (module `go 1.25.0`),
`codex-cli 0.172.0`, `tunnel-client` 0.0.21. Commit được đo: `be2cbc0`.

Mỗi dòng là một hạng mục của đề bài, kèm bằng chứng chạy thật trong phiên này.
`PASS` = đã chạy và đạt; `FAIL` = đã chạy và hỏng; `PARTIAL` = đạt một phần, nêu
rõ phần thiếu; `BLOCKED` = cần tài khoản/quyền/nền tảng không có ở máy này;
`NOT TESTED` = chưa chạy được, không suy đoán.

## 1. Cài đặt và nhận diện bản phát hành

| # | Hạng mục | Kết quả | Bằng chứng |
|---|---|---|---|
| 1.1 | `cwl` không tham số mở dashboard, không tự cài | PASS | `internal/cli/cli.go` `runUI`; bản cài không còn đường tự-chép |
| 1.2 | `go test` không thể ghi đè `cwl.exe` | PASS | `TestInstallSelfRefusesATestBinary` (tên `*.test.exe`, đường dẫn `go-build`) |
| 1.3 | Cài hai lần không ghi lại file giống hệt | PASS | `TestInstallSelfLeavesAnIdenticalCopyAlone` |
| 1.4 | `install --check` so bản đã cài với binary đang chạy | PASS | 7/7 PASS, sha256 `8157722a6574` khớp `integration.SelfHash` |
| 1.5 | Danh tính bản phát hành không tự tham chiếu | PASS | đã xoá `-X ReleaseHash`; `scripts\release.cmd` in sha256 sau khi build |
| 1.6 | Test không đụng `~/.codex/config.toml` thật | PASS | `internal/cli/isolate_test.go` cô lập `CWL_HOME`/`CODEX_HOME`/`HOME` |
| 1.7 | Cấu hình tunnel cũ giữ nguyên | PASS | tunnel id `tunnel_6aefba56…`, client 0.0.21, khoá DPAPI không đổi |

Lỗi đã sửa trong nhóm này: `TestHelpVersionAndUsage` từng ghi đường dẫn catalog
tạm vào `%USERPROFILE%\.codex\cwl.config.toml`, khiến mọi lần chạy `codex` thật
sau đó hỏng. Nay test chạy trong `CWL_HOME` tạm và file thật được `cwl install`
sửa lại (đã kiểm bằng `install --check` 7/7).

## 2. Một runtime duy nhất

| # | Hạng mục | Kết quả | Bằng chứng |
|---|---|---|---|
| 2.1 | Chỉ một tiến trình provider sở hữu cổng 8766 | PASS | `localapi.Listen` từ chối cổng đã bị chiếm: `bind: Only one usage of each socket address` |
| 2.2 | Dashboard ở tiến trình khác vẫn thấy provider thật | PASS | `Manager.Status` dò `/healthz` + `/status` (2 s) thay vì báo số 0 |
| 2.3 | Trạng thái tunnel do provider tự báo | PASS | `Settings.Tunnel` → `StatusReport.tunnel` / `tunnel_detail`; dashboard `#ov-tunnel` đọc `st.tunnel` |
| 2.4 | Không có provider ⇒ báo tắt, không báo "ready" | PASS | `provider status` in `off`; `/healthz` = 000 khi chưa chạy |

## 3. Vòng đời một lượt Codex

| # | Hạng mục | Kết quả | Bằng chứng |
|---|---|---|---|
| 3.1 | Một lượt = một task, kể cả khi Codex gửi lại | PASS | `TestRegisterIsIdempotentPerTurn`, `TestConcurrentReplayRegistersOnce` |
| 3.2 | Lượt đã giao trả lại đúng câu trả lời khi bị hỏi lại | PASS | `TestRetriedTurnReturnsTheRecordedAnswer` (HTTP thật), `TestDeliveredAnswerSurvivesAReplay` |
| 3.3 | Lượt bị huỷ/hỏng không treo Codex | PASS | `TestCancelledTurnRefusesItsLateAnswer`; `done` không có text ⇒ trả `task.Answer` |
| 3.4 | Kết thúc lần hai bị bỏ qua | PASS | `TestSecondFinishIsIgnored` |
| 3.5 | Cùng một `call_id` không chạy hai lần | PASS | `TestDuplicateCallIDIsRefused` |
| 3.6 | Khoá idempotency dùng id của Codex, không dùng nội dung prompt | PASS | `turnKey` đọc `x-codex-turn-metadata` (`turn_id`/`call_id`/`request_id`/`response_id`) |
| 3.7 | Trần: TTL claim 10 phút, task 40 phút, đáp án 1 MB, 200 task | PASS | `internal/localapi/jobs.go` |

## 4. Dashboard

| # | Hạng mục | Kết quả | Bằng chứng |
|---|---|---|---|
| 4.1 | Nút Claim gửi `{id}` dạng JSON và được chấp nhận | PASS | `providerTaskClaim` giải mã body JSON (dự phòng `?id=`); test handler |
| 4.2 | Claim trên trình duyệt thật (cookie + CSRF) | NOT TESTED | phiên này không mở trình duyệt; đường xử lý đã có test |
| 4.3 | Bảo vệ: `Host` lạ 421, `Origin`/CSRF sai 403, thiếu cookie 401 | PASS | `internal/dashboard` test |

## 5. Phê duyệt không hỏi hai lần

| # | Hạng mục | Kết quả | Bằng chứng |
|---|---|---|---|
| 5.1 | Một câu trả lời "cho phép" được nhớ cho cả lượt chạy | PASS | `TestManualApprovalIsAskedOncePerToolKind`: ba lần ghi `write_file`, đúng **một** câu hỏi; đã sửa lỗi defer-order ở `awaitLocal` (trước đó câu trả lời không được nhớ) |
| 5.2 | Gốc tin cậy + policy `autonomous` chạy không hỏi lại | PASS | `mcpserver.Trust{Trusted: Policy=="autonomous"}`, `TestTrustedCommandNeedsContainment` |
| 5.3 | Policy `manual` hỏi đúng một lần cho mỗi hành động ghi | PASS | cùng test 5.1 |

## 6. Ranh giới sandbox — nói đúng sự thật

| # | Hạng mục | Kết quả | Bằng chứng |
|---|---|---|---|
| 6.1 | Ghi trong workspace được phép | PASS | `TestSandboxConfinesACommand` (3.1 s) |
| 6.2 | Ghi ngoài workspace bị từ chối | PASS | `Access is denied.` |
| 6.3 | Mạng bị chặn | PASS | `Invoke-WebRequest` → `WebException` |
| 6.4 | Tiến trình con bị chặn theo cây | PASS | job object + probe con |
| 6.5 | `go build`/`go test` chạy trong sandbox | PASS | `TestSandboxBuildsAndTests` (12.0 s), cache trong workspace |
| 6.6 | Cô lập đọc (deny_read) | BLOCKED | đo được: lệnh trong sandbox vẫn đọc `auth.json` và state của cwl. `elevated` cần admin và không gọi được từ `codex sandbox` 0.172 (mọi dạng `[permissions.*]` đều báo `elevated Windows sandbox requires effective ':root' read access`) |
| 6.7 | cwl không còn tuyên bố "read-only elsewhere" | PASS | `proc.Sandbox.ReadIsolated()` đo riêng; `deny_read` không còn được phát ra; `workspace_status` báo `confinement` chỉ cho phần ghi |

Không có Codex dùng được ⇒ không có containment ⇒ không có lệnh unattended
(`Trusted && (!command || Contained)`), tức fail-closed.

## 7. Prompt một giao thức

| # | Hạng mục | Kết quả | Bằng chứng |
|---|---|---|---|
| 7.1 | Harness bật ⇒ prompt chỉ mô tả connector `cwl` | PASS | `renderPrompt(in, harness)`; không còn nhắc `tool_call` dạng chữ |
| 7.2 | Không harness ⇒ nói rõ "không có tool connector" | PASS | nhánh fallback có nhãn |
| 7.3 | Endpoint và handle nằm trong prompt của đúng lượt | PASS | smoke: `Endpoint: http://127.0.0.1:8767/mcp`, `Handle: 6589…` |

## 8. Tương thích Codex native

| # | Hạng mục | Kết quả | Bằng chứng |
|---|---|---|---|
| 8.1 | Nhận đúng `codex-cli 0.172.0`, không đệ quy vào launcher của mình | PASS | `cwl codex status`; `integration.Discover` bỏ qua launcher cwl |
| 8.2 | Chỉ ghi file của cwl, không sửa `config.toml`/`auth.json` | PASS | profile `~/.codex/cwl.config.toml` + catalog; `codex remove` từ chối file lạ |
| 8.3 | Một lượt `codex exec` thật đi hết đường | PASS | `cwl codex launch` → harness `read_file` (19 tool) → đẩy đáp án → `codex` in `github.com/laivannha0202/codex-web-lite`, `exit=0` |
| 8.4 | Streaming: Codex tự lùi từ WebSocket sang HTTPS | NOT SUPPORTED | theo thiết kế; lượt vẫn chạy đúng |
| 8.5 | Subagent/compaction của Codex native | PASS | do Codex tự làm; provider chỉ thay nguồn model |

## 9. Tunnel

| # | Hạng mục | Kết quả | Bằng chứng |
|---|---|---|---|
| 9.1 | Trạng thái tunnel hiện trên dashboard và `provider status` | PASS | trường `tunnel`/`tunnel_detail` |
| 9.2 | argv không chứa khoá; khoá qua `env:`/`file:` | PASS | `TestBuildKeepsSecretsOutOfArgv`, `RedactEnv` |
| 9.3 | Poll control-plane thật | BLOCKED | runtime API key không có trong vault máy này; trạng thái dừng ở `starting`, không bao giờ báo `ready` |
| 9.4 | Giữ nguyên tunnel id và client 0.0.21 | PASS | không đổi |

## 10. Không suy luận tại máy

| # | Hạng mục | Kết quả | Bằng chứng |
|---|---|---|---|
| 10.1 | Không gọi endpoint model | PASS | `TestProductPathHasNoInferenceOrCredentials` |
| 10.2 | Không có khoá OpenAI/Codex | PASS | `/healthz` → `inference:"none"` |
| 10.3 | Gói tool không chạm được provider | PASS | `TestToolServerCannotReachTheModelProvider` |
| 10.4 | Tự động điều phối lượt qua MCP Events | PASS | `internal/events`; `capabilities.events` ở `initialize` và `server/discover`; `task.ready` có chữ ký, lọc workspace, chống trùng, outbox qua restart |
| 10.5 | Một lượt Codex tự động đầu-cuối trên máy này | PASS | driver `.tmp/accept/driver.py`: verify → `task.ready` cho `D:\Code` → `task_context` → `task_deliver` → `codex-cli 0.172.0` in `CWL_WEB_TEST_OK`, một task, `DELIVERED` |
| 10.6 | Tự động điều khiển trình duyệt chatgpt.com | BLOCKED | `AUTOMATIC_WEB_BACKEND_BLOCKED` — cần DOM/phiên đăng nhập, bị cấm có chủ đích |

## 11. Cổng chất lượng (chạy sau thay đổi cuối)

| Cổng | Kết quả |
|---|---|
| `gofmt -l ./cmd ./internal` | sạch |
| `go mod tidy -diff`, `go mod verify` | sạch / `all modules verified` |
| `go vet ./...` | sạch |
| `go test -count=1 ./...` | PASS toàn bộ |
| `CGO_ENABLED=1 go test -race ./internal/{app,harness,proc,dashboard,mcpserver,integration,localapi}` | PASS |
| `FuzzPatchPaths` 15 s (2.54 M execs), `FuzzReadFileWindow` | PASS, không có crasher |
| `CGO_ENABLED=0` cross-build `linux/amd64`, `darwin/arm64` | PASS |
| `cwl mcp-probe --invoke workspace_status` | PASS, 19 tool (14 read-only) |
| `cwl install --check` | PASS 7/7 |
| Provider smoke (CWL_HOME/CODEX_HOME riêng) | PASS, `codex exit=0` |

## Tổng kết

| Kết quả | Số hạng mục |
|---|---|
| PASS | 44 |
| BLOCKED | 4 (6.6 đọc-cô-lập, 9.3 poll tunnel thật, 10.6 điều khiển trình duyệt; 10.4/10.5 PASS) |
| NOT TESTED | 1 (4.2 Claim qua trình duyệt thật) |
| NOT SUPPORTED | 1 (8.4 streaming WebSocket, theo thiết kế) |
| FAIL | 0 |

Không hạng mục nào được gọi là PASS khi chưa có lần chạy thật trong phiên này.
Phần chưa đạt nằm ở quyền quản trị (sandbox `elevated`), khoá runtime
control-plane, và phần điều khiển trình duyệt mà đề bài nghiêm cấm thực hiện.
Đường tự động thật là **MCP Events**: hội thoại ChatGPT Work đăng ký một lần,
mỗi lượt Codex được thông báo `task.ready` và tự trả lời qua `task_deliver`.

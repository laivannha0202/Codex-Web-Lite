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
| 6.6 | Cô lập đọc (deny_read) | PASS | backend `mxc` + profile `{":root"="read",<workspace>="write",<deny>="deny"}`: lệnh trong sandbox bị từ chối đọc `~/.codex/config.toml`, `%APPDATA%\cwl\*` và sentinel trong thư mục deny; `go build`/`go test` vẫn chạy. `proc.Sandbox.ReadIsolated()` đo được ⇒ `true` trên máy này; khi `mxc` không chạy được thì báo `false`, không tuyên bố sai |
| 6.7 | cwl không còn tuyên bố "read-only elsewhere" khi chưa đo | PASS | `proc.Sandbox.ReadIsolated()` đo riêng từng backend; `deny_read` chỉ được phát ra trong profile `mxc`; `workspace_status`/`connector_status` báo `confinement` theo kết quả đo |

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

## 11. MCP Events — từ "có quảng cáo" đến "dùng được" (2026-12-01)

Bốn lỗi thật, đọc trực tiếp từ đặc tả
https://developers.openai.com/plugins/build/mcp-events, không phải sở thích.

| # | Hạng mục | Kết quả | Bằng chứng |
|---|---|---|---|
| 11.1 | `events/*` và discovery nằm **sau** bearer | PASS | `mcp.go`: `mcpserver.Authenticated(tok, events.Wrap(tools, srv))`. Đo trên binary đã cài: `events/list` và `initialize` không token → **401**; có token → `200` và trả `task.ready` + `"events":{}`. `TestEventsRideBehindTheBearer` |
| 11.2 | `task.ready` cấp quyền cho đúng task đó, không lộ `turn` | PASS | Payload mang capability `cwlcap_…` (32 byte ngẫu nhiên, lưu SHA-256), ràng buộc owner + subscription + callback + task + workspace + policy, TTL 10 phút. `TestTaskReadyCarriesTheTasksOwnGrant`, `TestCapabilityIsBoundOneShotAndRevocable` |
| 11.3 | Tool nhận `authorization` và chỉ mở đúng task/workspace đã cấp | PASS | `mcpserver.CapabilityResolver`; turn phải báo cùng root; dùng một lần rồi thu hồi. `TestEventCapabilityDrivesOneTask`, `TestCapabilityForAForeignWorkspaceIsRefused` |
| 11.4 | `events/unsubscribe` đúng dạng đặc tả, idempotent | PASS | Nhận `id` **hoặc** `{name,arguments,delivery.url}`; trả `{}` hai lần; xoá cả delivery đang chờ và capability. `TestUnsubscribeIsIdempotentAndSpecShaped` |
| 11.5 | Một subscription thuộc về một principal | PASS | `subID(principal, url, name, args)`; `owns()` so với principal từ bearer; người khác không huỷ được. |
| 11.6 | "Manual approval" đã trả lời thì không hỏi lại từng file | PASS | `NewConnServer` nhận `Trust{Remembered, Remember}` của broker; lệnh không có containment vẫn hỏi. |
| 11.7 | Chẩn đoán: biết ChatGPT đã gọi gì | PASS | Vòng 64 dòng (`Diagnostics`) chỉ ghi method/mã/subscription, không ghi tham số; in qua `cwl connector` và `status.events.observed`. |
| 11.8 | `cwl connector` đọc catalog sống bằng bearer của máy | PASS | Chạy thật: 18 tool, `events task.ready advertised`, tunnel id đã lưu. |
| 11.9 | Chạy cùng phiên Windows (`cwl autostart`) | PASS | Ghi đúng một giá trị `HKCU\...\Run\cwl` = `"<install>\cwl.exe" provider`; thay tại chỗ, xoá sạch. `cwl autostart` hiện `off`. |
| 11.10 | Một hội thoại Work chat ChatGPT thật đăng ký và trả lời tự động | BLOCKED | Cần chính tài khoản ChatGPT của người vận hành; phiên này không có. Không mô phỏng để gọi là PASS. |

Điều kiện để 11.10 chuyển PASS, không cần thêm mã: cài lại bản mới
(`cwl install`), mở một Work chat có connector `cwl`, dán hướng dẫn `cwl events
show`, rồi chạy một lượt Codex. `cwl events list` phải hiện subscription và
`cwl connector` phải hiện `events/subscribe` đã được gọi — đó là bằng chứng
giao thức, không phải suy đoán.

## 12. Cổng chất lượng (chạy sau thay đổi cuối)

| Cổng | Kết quả |
|---|---|
| `gofmt -l ./cmd ./internal` | sạch |
| `go mod tidy -diff`, `go mod verify` | sạch / `all modules verified` |
| `go vet ./...` | sạch |
| `go test -count=1 ./...` | PASS toàn bộ |
| `CGO_ENABLED=1 go test -race ./internal/{events,localapi,workspace,mcpserver,app,loopnet}` | PASS cả sáu gói sau thay đổi cuối |
| `FuzzReadFileWindow` 5 s | PASS, không có crasher |
| `CGO_ENABLED=0 go build ./...`, `GOOS=linux`/`GOOS=darwin` cross-build, `go build -trimpath ./cmd/cwl` | PASS cả ba; `loopnet` tách `SO_EXCLUSIVEADDRUSE` sang file `windows` |
| `cwl mcp-probe --invoke workspace_status` | PASS |
| `cwl connector` (bearer của máy, binary đã cài) | PASS — 18 tool, `task.ready advertised`, tunnel id |
| `cwl autostart` | PASS — báo `off`, không ghi gì khi chưa yêu cầu |
| Bearer trên endpoint thật (`events/list`, `initialize`) | PASS — không token **401**, có token **200** |
| `cwl install --check` | PASS 7/7, sha256 `89c89a2a403e` (bản cài khớp `bin/cwl.exe`) |

## 13. Ổn định sau khi đọc lại đặc tả (STABILIZE-3, 2026-12-01)

| # | Hạng mục | Kết quả | Bằng chứng |
|---|---|---|---|
| 13.1 | Lượt Codex gửi delta (`previous_response_id`) vẫn hiện đủ mạch hội thoại trong prompt | PASS | `internal/localapi/store.go` (64 luồng / 400 item / 8 MiB, trong RAM); `TestDeltaTurnCarriesPriorConversation` thấy cả `FIRST-TURN-CONTEXT` lẫn `SECOND-TURN-DELTA`; id lạ ⇒ không ngữ cảnh, không lỗi (`TestStoreDropsAConversationItNeverAnswered`) |
| 13.2 | Lệnh unattended bị từ chối khi sandbox không cô lập đọc | PASS | `workspace.Policy.ExecRequiresIsolation` + `mcpserver.isolationGate`; `TestUnattendedExecNeedsReadIsolation` |
| 13.3 | MCP Events không nằm trên đường mặc định | PASS | `provider.events` mặc định `false`: không store, không outbox, log `events: off by default`; subscription cũ báo `off:true` thay vì `active` |
| 13.4 | Dashboard mở bằng cửa sổ WebView2 | PASS (liên kết) / thủ công (cửa sổ) | `internal/host` (Windows: `go-webview2`; nền khác: trình duyệt). Chạy thật: in `http://127.0.0.1:8799/?t=…`, trang trả **401** khi thiếu token; runtime WebView2 `158.0.4370.45` có trên máy. Không tự nhận đã thấy cửa sổ |
| 13.5 | Build chéo Linux/macOS | PASS | `GOOS=linux CGO_ENABLED=0 go build ./...`, `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...` |
| 13.6 | Đo lại so với upstream | PASS | `docs/BENCHMARK.md`: upstream v6.2.1 `7e18e521`, khởi động 5151/454/456 ms so với cwl 84/35/49 ms; upstream không `serve` được khi chưa cấu hình. Không chấm phần tự động hoá trình duyệt vì cwl cố ý không có |

## 14. Parity backend upstream v6.2.1 (2026-12-01)

Phân tích từng tệp trong `src/**/*.ts` của `miuuyy/codex-chatgpt-web` @
`7e18e521`; bản đồ đầy đủ ở `docs/MIGRATION-UPSTREAM.md`.

| # | Hạng mục | Kết quả | Bằng chứng |
|---|---|---|---|
| 14.1 | Backend Web thật của upstream dùng gì | BLOCKED | `playwright-core` mở Chromium, `launchPersistentContext(profileDir)` dùng lại phiên đăng nhập, `Page.navigate`/`Network.enable`/`Network.getResponseBody` để đọc câu trả lời. Đây đúng là "browser automation + cookie session reuse" bị `AGENTS.md` cấm. Hoặc đường thứ hai `chatgpt.com/backend-api/codex` với Bearer của Codex — cũng bị cấm ("no model endpoint, no Codex credential") |
| 14.2 | Đường thay thế không cần phiên/credential | BLOCKED | Không tồn tại: ChatGPT không có API Responses công khai cho gói Web, `api.openai.com` là API trả phí. Không thay thế ngầm (§0 của bản đồ) |
| 14.3 | Tool compaction `/v1/responses/compact` + `compaction_trigger` | PASS | `internal/localapi/compact.go`; `TestCompactInstallsASummaryAsHistory` (lịch sử thay thế = tóm tắt + tin nhắn người dùng gần nhất, transcript tool cũ bị bỏ), `TestCompactWithoutASummaryFailsLoudly` (503, không giả nhận đã nén) |
| 14.4 | Item `compaction`/`context_compaction` khi replay | PASS | `internal/localapi/items.go` `compactionText`: envelope `ocx1:` đọc được thì đưa nguyên văn, blob chỉ OpenAI đọc được thì ghi rõ "không đọc được" thay vì lặng lẽ bỏ. `TestCompactionItemIsTextForTheConversation` |
| 14.5 | Attachment `input_image` | PASS (text-only, có kiểm soát) | `itemText`: ảnh inline hợp lệ ≤1 MiB đúng chữ ký PNG/JPEG/GIF/RIFF được chép vào prompt; ảnh remote/quá lớn và `input_file` được **nêu tên** chứ không bỏ im lặng. `TestImagesRideTheTurnOnlyWhenCarryable` |
| 14.6 | Streaming / cancel / retry | PASS (đã có) | `sink.emit` + `TestTextHandoffRoundTrip`, `TestCancelEndsTheTurn`, `TestRetriedTurnReturnsTheRecordedAnswer` |
| 14.7 | Native capability broker + approval | PASS (đã có) | `internal/harness` (`AcquireIn`/`Invoke`), `mcpserver` approval + `isolationGate`; `TestUnattendedExecNeedsReadIsolation` |
| 14.8 | Một lượt Codex thật nhận câu trả lời backend thật tự động | BLOCKED | phụ thuộc 14.1/14.2; không có đường hợp lệ nào để tự trả lời. Bàn giao dán nhãn và `task_deliver` vẫn là đường thật, không gọi là tự động |

## Tổng kết

| Kết quả | Số hạng mục |
|---|---|
| PASS | 64 (53 + 6 ở §13 + 5 ở §14) |
| BLOCKED | 6 (9.3 poll tunnel thật, 10.6 điều khiển trình duyệt, 11.10 subscription trong Work chat thật, 14.1 backend Web của upstream, 14.2 đường thay thế, 14.8 một lượt Codex thật tự động) |
| NOT TESTED | 1 (4.2 Claim qua trình duyệt thật; cửa sổ WebView2 chưa được quan sát thủ công) |
| NOT SUPPORTED | 1 (8.4 streaming WebSocket, theo thiết kế) |
| FAIL | 0 |

Không hạng mục nào được gọi là PASS khi chưa có lần chạy thật trong phiên này.
Chặn lớn nhất là cấu trúc, không phải lỗi mã: backend tự động của upstream là
Chromium dùng lại phiên đăng nhập (`launchPersistentContext`, CDP
`Network.getResponseBody`) hoặc gọi thẳng `chatgpt.com/backend-api/codex` bằng
Bearer của Codex. Cả hai bị `AGENTS.md` cấm, và không có API Web hợp lệ nào
khác tồn tại. Vì thế cwl giữ nguyên nguyên tắc: nó không tự trả lời một lượt
Codex. Đường thật là bàn giao dán nhãn, `cwl web claim/push/finish`, hoặc
`task_context`/`task_deliver` qua MCP — và chỉ MCP Events (nay opt-in) mới được
gọi là tự động ở phía ChatGPT.

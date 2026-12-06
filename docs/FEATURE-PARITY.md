# Ma trận tính năng V10

[Ma trận nghiệm thu standalone Gateway V2](GPT-WEB-GATEWAY-V2.md#cổng-kỹ-thuật-và-phạm-vi-còn-lại)
có trạng thái riêng cho Claude Code, provider, MCP Manager, persistence và launcher.

Đối chiếu nguồn miuuyy 6.2.1 tại `7e18e5217b468393b84dbd648fb26def90f468f1`. Trạng thái áp dụng cho cột mục tiêu. Bằng chứng fixture là `PASS-MOCK` dù dùng tiến trình Codex thật. [Nguồn upstream](UPSTREAM.md).

| Tính năng | Tham chiếu | CWL hiện tại → Mục tiêu | Module và test/evidence | Live, trạng thái và blocker |
|---|---|---|---|---|
| Web Direct | Chuyển lượt qua phiên Web | Báo chặn → tích hợp trực tiếp được cấp quyền | `backend`, `app/manager_backend_test.go` | BLOCKED · transport được phép |
| Full Automatic qua ChatGPT Web | Automatic browser + harness | Route Web báo `AUTOMATIC_WEB_BACKEND_BLOCKED` | `backend`, `internal/gateway/web.go` | BLOCKED · cần tích hợp Web được cấp quyền |
| ChatGPT Plan (SIWC) | Tuyến OpenAI OAuth riêng | Codex native qua Plan proxy loopback | `cli/plan_live_test.go`, `TestCodexConsumesPlanProxy` | PASS-MOCK cho proxy. Nghiệm thu tài khoản Plan thật BLOCKED. |
| Web Handoff | Zero Risk | Prompt qua operator, trả bằng MCP hoặc CLI → cả hai chạy qua Codex | `TestCodexConsumesWebHandoff` | PASS-MOCK · fixture trả lời, live connector BLOCKED |
| Full harness | Native per-turn broker | Codex native cho Plan; broker theo workspace cho Handoff → tool loop thật | `harness`, `TestConnectorTurnHandleEndToEnd`, test live opt-in | PASS-LOCAL cho broker; Plan live BLOCKED |
| Chọn model | Catalog định tuyến Web | Account `/models` + bundled → đúng quyền tài khoản | `chatgptplan`, `TestProxyPreservesRefusalsAndRejectsExpiredCatalog` | PASS-MOCK · không xác minh entitlement hay Pro |
| Reasoning effort | Catalog Web theo effort | Chuyển request nguyên trường reasoning → giữ effort model chấp nhận | `chatgptplan/codex_test.go`, proxy SSE | BLOCKED · model được cấp quyền |
| Streaming | Bridge Responses | SSE có terminal hợp lệ → bảo toàn thứ tự | `TestProxyStreamTermination`, Plan smoke | PASS-MOCK |
| Native tools | Tools được gắn vào turn | Native sandbox cho Plan, 19 tool MCP → thực thi theo policy | `mcp-probe --invoke`, `TestSandboxBuildsAndTests` | PASS-LOCAL với MCP; coding loop Plan BLOCKED |
| Codex integration | Config journal, route | Profile riêng, CLI và app-server → CLI/Desktop tương thích | `integration`, smoke CLI thật và JSON-RPC initialize | PASS-MOCK cho CLI; Desktop BLOCKED |
| Compaction | v1/v2, retained checkpoint | Handoff có fixture compact; Plan chưa xác minh endpoint compact → native compaction | `localapi/compact_test.go` | BLOCKED cho Plan live |
| Continuation | Retained response state | Handoff nhớ trước theo giới hạn; Plan gửi full input → native resume | `localapi/store_test.go`, hợp đồng SIWC | PASS-LOCAL Handoff; Plan resume live BLOCKED |
| Subagents | Native v1/v2, smoke riêng | Bundled metadata và TOML → spawn/wait/cancel thật | Plan fixture thấy ba agent trong request | PASS-MOCK cho cấu hình; live BLOCKED |
| Đồng thời | Session/turn lease và queue | Slot Plan và binding MCP → cách ly và tải giới hạn | `TestProxyReleasesTurnSlotOnCancellation`, `TestTwoTurnsNeverCross` | PASS-LOCAL, tải nhiều tài khoản live BLOCKED |
| Hình ảnh | Tích hợp theo Web model | Plan giữ input nguyên cấu trúc → model hỗ trợ ảnh | `chatgptplan/proxy.go`, giới hạn preview | BLOCKED · entitlement đầu vào |
| File đính kèm | Phụ thuộc route | Plan giữ input nguyên cấu trúc → model hỗ trợ file | `chatgptplan/proxy.go`; Files upload API ngoài scope SIWC preview | BLOCKED · model fixture và live |
| Hủy | Native turn cancellation | Context qua HTTP và slot thu hồi → kết thúc upstream | `TestProxyReleasesTurnSlotOnCancellation` | PASS-MOCK với upstream giả lập |
| Phục hồi | Interruption/ownership reconciliation | HTTPS status, lỗi SSE, một refresh → lỗi rõ và giữ account | `TestProxyRefreshesOnceOn401`, `TestProxyStreamTermination` | PASS-MOCK; crash/long-run live BLOCKED |
| MCP | Connector và tool runtime | SDK Go, HTTP/stdio → probe và liveness | `mcp-probe`, `TestHTTPListenerRequiresTokenAndAnswersHealth` | PASS-LOCAL |
| Tunnel | Lifecycle chính thức và launcher | `cwl tunnel` chạy `tunnel-client` tùy chọn. Standalone Gateway V6 có phiên tunnel thật riêng. | `internal/tunnel` suite và [bằng chứng Gateway](ACCEPTANCE-REPORT.md#gateway-p0-secure-mcp-tunnel) | Connector live BLOCKED. Gateway đã đạt Tunnels Read + Use và polling. |
| Diagnostics | Doctor, logs và smoke | Doctor/status/plan status → chẩn đoán từng route | `cli`, `internal/dashboard` suite | PASS-LOCAL |
| Installation | Trình cài và launcher | Windows installer; profile-only, Plan setup → clean install mọi OS | `TestCodexConsumesWebHandoff`, `integration` tests | PASS-LOCAL cho profile-only; full installer live BLOCKED |
| Update | Release checksums và updater | Local release store → updater xác thực từ xa | `internal/app/version.go`, `scripts/release` | NOT-SUPPORTED cho updater từ xa |
| Rollback | Bản dự phòng launcher | Last known local release → switch cục bộ | `TestVersionStoreActivatesAndRollsBack` | PASS-LOCAL |
| Windows | Runtime suite | amd64 runtime, arm64 build → runtime hai kiến trúc | RC smoke và SHA256SUMS | PASS-LOCAL amd64; arm64 runtime BLOCKED |
| Linux | Runtime suite | amd64/arm64 cross-build → runtime và OS vault | SHA256SUMS | BLOCKED · runner Linux và vault |
| macOS | Runtime suite | amd64/arm64 cross-build → runtime và OS vault | SHA256SUMS | BLOCKED · runner macOS và vault |
| Footprint | Bun + Electron + Codex | Một executable Go → đạt ngân sách trên tải tương đương | [Benchmark](BENCHMARK.md) | Số đo cục bộ từng thành phần; startup và parity xem báo cáo |

## Standalone GPT Web Gateway V6

[Ma trận Gateway V6](V5-FEATURE-PARITY.md) ghi riêng kết quả tunnel thật,
discovery của plugin, Full Harness và các tool live.

| Full Autonomous | Gateway |
|---|---|
| Trusted workspace và quyền thực thi | Read Only, Manual Approval và Full Autonomous lưu theo workspace. Thu hồi kết thúc lượt và quyền đã cấp. |
| Phê duyệt công cụ | Full Autonomous dùng quyền đã lưu mà không đưa tool vào hàng đợi Gateway. Quyền của app ChatGPT do ChatGPT áp dụng. |
| AppContainer | Shell, Go build/test ngoại tuyến trên bản sao tạm. Tool file thao tác trong jail workspace gốc. |
| Handoff và auto-reconnect | Gateway tạo mã lượt trong prompt, nhận kết quả qua MCP, tự nạp cấu hình và tunnel. Chủ tài khoản gửi prompt vào chat. |
| Live | Xem riêng bằng chứng fixture, plugin thật và Golden Live trong [nghiệm thu Gateway Full Autonomous](ACCEPTANCE-REPORT.md#gateway-full-autonomous). |

### Đối chiếu Gateway preview ban đầu

Reference pin `7e18e5217b468393b84dbd648fb26def90f468f1`. Status applies to
this binary. Existing `cwl` routes have separate evidence.

| Feature | Reference | Standalone preview and evidence | Status |
|---|---|---|---|
| Startup and Codex independence | Launcher and bridge integrate with Codex | One Go executable, localhost API and Web Admin. Dependency graph has no Codex, provider or MCP package. Windows binary exercised over HTTP. | PASS for independent runtime, NOT SUPPORTED for one-click installer |
| Web account and model discovery | Separate browser worker, Web session and model catalog | Operator owns the browser and selects a model. The API lists one explicitly labelled manual route. | BLOCKED for authorized Web Direct and live account discovery |
| API keys and admin | Reference has separate runtime, management and turn boundaries | Admin login, one-time client key issue, revoke and request queue. RAM-only state. | PASS for scoped issue/revoke, NOT SUPPORTED for persistence, expiry and per-model scopes |
| Messages and tool rounds | Responses bridge maps Codex events | Anthropic text, SSE, parallel client tool requests and matching tool results verified by fixture. | PASS for implemented fixture contract, BLOCKED for real Claude coding |
| OpenAI clients | Responses transport and stream lifecycle | Chat Completions and Responses accept stateless text in JSON and SSE fixtures. | PASS for text fixtures, NOT SUPPORTED for OpenAI tool cycles |
| MCP and Full Harness | Native Codex permissions and turn-bound MCP leases | Gateway forwards Anthropic tools for native client execution. Independent MCP tool server remains a separate CWL command. | NOT SUPPORTED for gateway-owned execution and MCP management |
| History, context and agents | Bounded continuation, compaction handoff and native Codex subagents | Bounded active tasks, client-replayed history and disconnection cleanup. | PASS for concurrent fixture isolation and cancels, NOT SUPPORTED for retained history, compaction and gateway agents |
| Full administration and recovery | Runtime supervision, settings and setup | Web Admin provides credentials and handoff controls. Restart drops ephemeral tasks and keys. | NOT SUPPORTED for the full admin suite, recovery, setup wizard and updates |

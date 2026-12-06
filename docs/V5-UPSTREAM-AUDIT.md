# Đối chiếu nguồn Gateway V6

Ngày 2026-12-06, `git ls-remote` trả cùng SHA `7e18e5217b468393b84dbd648fb26def90f468f1` cho HEAD và tag `v6.2.1`. GitHub trỏ release mới nhất đến tag đó. Đã đối chiếu lại mã nguồn từ cây tham chiếu trong `.tmp/reference-v621` với bản kiểm kê V3. Gateway bắt đầu từ `813d18e40304`; mã V6 là thay đổi trên cây làm việc. [Cây upstream cố định](https://github.com/miuuyy/codex-chatgpt-web/tree/7e18e5217b468393b84dbd648fb26def90f468f1) · [Kiểm kê V3](V3-UPSTREAM-FULL-AUDIT.md).

| Phần nguồn upstream | Hành vi đã đối chiếu | Dấu vết kiểm thử upstream |
|---|---|---|
| `src/browser-login.ts`, `chatgpt-session.ts`, `launcher-browser-host.ts`, `src/chatgpt-ui/` | Browser launcher quản lý phiên đăng nhập, kiểm chứng trang đã xác thực và suy ra khả năng tài khoản qua UI. | `browser-worker-contract.test.ts`, `chatgpt-model-selection.test.ts` |
| `src/adapters/chatgpt-web/browser-worker.ts`, `concurrency.ts` | Browser worker sở hữu document theo lượt, quản lý trạng thái submit, quan sát tiến độ và kết thúc. Giới hạn đồng thời là 5 tab. | `browser-worker-contract.test.ts`, `turn-broker-lifecycle.test.ts` |
| `src/server.ts`, `bridge.ts`, `src/responses/` | Ghép request với turn và tín hiệu hủy. Chuyển stream sang Responses, xử lý lỗi ở terminal và lưu continuation có giới hạn. | `server-lifecycle.test.ts`, `bridge-platform.test.ts` |
| `src/model-catalog.ts`, `model-selection.ts` | Catalog mô tả route và effort. Kiểm tra chế độ thực tế trước khi xác nhận lựa chọn. | `model-catalog.test.ts`, `chatgpt-model-selection.test.ts` |
| `turn-broker.ts`, `turn-execution.ts`, `mcp-server.ts` | Tách lease theo lượt, quyền công cụ, retry identity, task delivery và kết quả của client. | `zero-risk-mcp-lifecycle.test.ts`, `turn-broker-lifecycle.test.ts` |
| `environment.ts`, `thread-environment.ts`, `codex-integration.ts`, `codex-integration-journal.ts` | Cô lập môi trường agent, giữ thông tin thread; cài, cập nhật và khôi phục cấu hình thuộc launcher. | `subagent-environment-history.test.ts`, `codex-integration.test.ts` |
| `compaction-handoff.ts`, `compaction-transaction.ts`, `src/responses/compaction.ts` | Tóm tắt gắn với transaction có TTL, được dùng một lần và có thể hủy theo trace. | `server-compaction.test.ts`, `compaction-browser-recovery.test.ts` |
| `attachment-upload.ts`, `skill-attachments.ts` | Ghép file và ảnh với lượt, kiểm tra hoàn tất upload và tránh submit trùng. | `attachment-upload.test.ts`, `skill-attachments.test.ts` |
| `src/tunnel.ts`, `service.ts`, `setup.ts` | Quản lý tunnel, setup, vòng đời service, drain và timeout. | `tunnel.test.ts`, `service-lifecycle.test.ts`, `setup-lifecycle.test.ts` |
| `launcher/electron/`, `launcher/tests/`, `docs/release-validation.md` | Runtime supervisor, installer, release window, update và khôi phục. | `runtime-supervisor.test.cjs`, `update.test.cjs`, `windows-installer.test.cjs` |

## Khả năng tích hợp theo tài liệu chính thức

- MCP Connector và Secure MCP Tunnel giúp ChatGPT gọi công cụ cục bộ. MCP Events hỗ trợ tác vụ theo subscription trong Work chat, phụ thuộc quyền workspace và nhận sự kiện bất đồng bộ. Tài liệu hiện tại chưa cung cấp contract relay model, stream text và native tool results theo từng request Claude Code. [Custom MCP](https://help.openai.com/en/articles/12584461-connecting-custom-mcp-servers-in-chatgpt) · [MCP Events](https://developers.openai.com/plugins/build/mcp-events).
- Workspace Agents API dùng access token của workspace, trả trạng thái tác vụ bất đồng bộ. API chưa trả nội dung response và tài liệu đề cập credits của workspace. [Workspace Agent triggers](https://developers.openai.com/workspace-agents/trigger-runs) · [Quyền access token](https://developers.openai.com/workspace-agents/authentication).
- Gateway của Claude Code cung cấp giao thức Messages và model discovery cho kết nối client. Toàn bộ khả năng của GPT qua Gateway vẫn cần được kiểm chứng theo provider đã cấp quyền. [Claude Code gateway compatibility guide](https://code.claude.com/docs/en/llm-gateway-protocol).
- Mã tham chiếu upstream là MIT. Đường Web tự động trong upstream dựa vào quản lý và quan sát browser. Phạm vi sử dụng dịch vụ được xác định bởi quyền tích hợp và điều khoản dịch vụ. [Giấy phép upstream](https://github.com/miuuyy/codex-chatgpt-web/blob/7e18e5217b468393b84dbd648fb26def90f468f1/LICENSE) · [OpenAI Terms of Use](https://openai.com/policies/row-terms-of-use/).

## Kiểm tra lại điều kiện Golden Live

Ngày 2026-12-06, đối chiếu lại hướng dẫn cho Claude Code, ChatGPT Work và các tuyến tích hợp được công bố. Chưa xác minh được tuyến ChatGPT Web được cấp quyền đáp ứng đủ chọn model, phản hồi streaming, tool results theo lượt và cancellation. Kiểm tra lần này chỉ đọc tài liệu, không thực hiện yêu cầu suy luận hoặc đăng nhập.

| Bề mặt | Điều tài liệu xác nhận | Kết quả đối với Golden |
|---|---|---|
| ChatGPT Work với MCP Events | Sau khi người dùng tạo subscription, webhook chuyển sự kiện tới Work chat. HTTP 2xx xác nhận đã nhận sự kiện, rồi ChatGPT xử lý bất đồng bộ. [MCP Events](https://developers.openai.com/plugins/build/mcp-events). | Tài liệu chưa xác nhận luồng text/tool stream, chọn model và tool results của từng request Claude Code. |
| Workspace Agents API | Nhận lệnh chạy bất đồng bộ và trả URL hội thoại; beta có polling trạng thái. Cần workspace access token. API chưa trả nội dung phản hồi của agent. [Trigger workspace agent runs](https://developers.openai.com/workspace-agents/trigger-runs). | Thiếu phản hồi mô hình qua contract cần cho cầu nối Messages. |
| OpenAI Platform với credits từ subscription | Gói đủ điều kiện có thể cấp credits cho API organization. Responses và Agents vẫn là mức sử dụng API Platform của organization. [ChatGPT API credits](https://developers.openai.com/api/docs/guides/chatgpt-api-credits). | Nguồn này nằm ngoài tiêu chí ChatGPT Web của Golden. |

## Đối chiếu cuối theo cây source v6.2.1

Kiểm kê 199 đường dẫn dưới `src/` và `launcher/` trong bản tham chiếu, gồm runtime, assets và tests. Đối chiếu điểm vào và các nhóm hành vi trong bảng với mã Go, contract Claude Code và bằng chứng thực thi. Kiểm kê không hàm ý từng dòng upstream đã được port hoặc chạy thử.

| Nhóm nguồn upstream | Gateway hiện tại | Điểm chưa đạt parity |
|---|---|---|
| `browser-login.ts`, `chatgpt-session.ts`, `chatgpt-ui/`, `launcher/electron/browser-*`, `profile.cjs`, `passkey-login-state.cjs` | Browser Edge có profile riêng, xác thực bằng tương tác người dùng và sign out trong ChatGPT | Trạng thái login tự động, cảnh báo hết phiên, passkey workflow của helper và quản lý nhiều account trong Gateway |
| `server.ts`, `bridge.ts`, `event-queue.ts`, `stall-timeout.ts`, `native-passthrough.ts`, `responses/` | HTTP loopback, Anthropic Messages, SSE, danh sách model, giới hạn body và metadata task | Web stream live, native passthrough của Codex, context ảnh/file và trạng thái reasoning gốc |
| `adapters/chatgpt-web/turn-*`, `mcp-*`, `retry-policy.ts`, `output-validation.ts`, `transport-budget.ts` | Dashboard manual, capability theo lượt, MCP SDK, workspace jail, approval, timeout và replay guard | Browser-owned turn tự động, reconnect và replay suốt phiên Web, command sandbox riêng |
| `responses/compaction.ts`, `adapters/chatgpt-web/*compaction*`, `rolling-checkpoint.ts`, `thread-environment.ts`, `codex-rollout-environment.ts` | Claude Code giữ resume; Gateway giữ nhãn loại request và compaction hữu hạn | Rolling checkpoint, transaction summary có xác thực qua model live, native context của Codex |
| `codex-integration*`, `codex-interrupt-hook.ts`, `dev-chat/` | Launcher Claude Code truyền cấu hình loopback và ID để resume | Không áp dụng journal/hook riêng của Codex; UI quản lý phiên và lifecycle agent chuyên sâu còn thiếu |
| `src/tunnel*`, `launcher/electron/tunnel-proxy.cjs`, `connector-identity.cjs` | MCP loopback của Gateway và Secure MCP Tunnel của CWL | Connector/tunnel live của Gateway và khả năng quản lý tunnel từ launcher |
| `setup.ts`, `service.ts`, `launcher/electron/runtime-*`, `main.cjs`, `control-server.cjs`, `autostart.cjs` | EXE Go, single instance, Dashboard, restart/shutdown và autostart opt-in | Tray, shortcut, native locale UI và xác minh logon Windows thực tế |
| `launcher/scripts/package.cjs`, `smoke-package.cjs`, `launcher/electron/update*`, `windows-trust.cjs`, installer tests | Cài đặt, update SHA-256, rollback và gỡ offline per-user trên Windows x64 | Kênh tải tự động, xác thực nhà phát hành và package signing |
| `src/usage/`, `input-tokens.ts`, `limits.ts`, `launcher/src/limits-*`, `limits-controller.cjs`, `turn-activity.ts` | Token count ước lượng hoặc usage do provider báo; lịch sử trạng thái tối giản | Theo dõi quota tài khoản Web, model limits và dự báo chi phí/usage thực |

### Điều kiện duy nhất của Automatic Web

Điều kiện còn thiếu là **quyền dùng một giao diện ChatGPT Web được OpenAI cấp phép cho chính Gateway, với hợp đồng chính thức trả stream theo lượt và nối native tool call/result, model và cancellation của Claude Code**. Browser login chỉ chứng minh người dùng có thể dùng ChatGPT trong UI. Bản thử nghiệm giữ `AUTOMATIC_WEB_BACKEND_BLOCKED` cho tới khi xác minh được giao diện và quyền nêu trên. Các nhánh OAuth, MCP Events và Workspace Agents giữ nguyên kết luận của lần đối chiếu trước; gate này không chạy thử lại các nhánh đó. [Điều khoản sử dụng ChatGPT](https://openai.com/policies/row-terms-of-use/) · [Claude Code gateway protocol](https://code.claude.com/docs/en/llm-gateway-protocol).

### Sandbox cho Gateway-owned commands

Windows Sandbox CLI có quyền chia sẻ thư mục điều phối từ host, có lệnh stop và hiện chưa truyền I/O của process qua `wsb exec`. `wsb.exe`, `WindowsSandbox.exe`, `WindowsSandboxClient.exe` và `wxc-exec.exe` đều không có trong PATH trên máy test Windows x64 build 26100.9974. Danh sách Appx của người dùng sau khi chạy kiểm tra cục bộ không có Windows Sandbox. Win32 `Experimental_CreateProcessInSandbox` có mặt trong `processmodel.dll` nhưng cần sandbox specification và kiểm tra thực tế boundary file, mạng và cây process. `internal/proc.Sandbox` hiện dùng `codex sandbox`. Backend command riêng cho Gateway vẫn chưa đủ bằng chứng để bật. [Windows Sandbox CLI](https://learn.microsoft.com/en-us/windows/security/application-security/application-isolation/windows-sandbox/windows-sandbox-cli) · [Create Process in Sandbox](https://learn.microsoft.com/en-us/windows/win32/secauthz/createprocessinsandbox).

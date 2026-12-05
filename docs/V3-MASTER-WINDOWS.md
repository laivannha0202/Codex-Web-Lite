# MASTER IMPLEMENTATION PROMPT — GPT WEB GATEWAY V3 ULTIMATE
## Full Automatic · Full Harness · Claude Code Native · Golang · ChatGPT Plan

## Phạm vi bắt buộc Windows 10/11 x64

- Phát triển, chạy và nghiệm thu trực tiếp trên Windows 10/11 amd64. Không triển khai macOS, Linux hay ARM64, không cross-build và không sửa CI/CD trong phạm vi V3.
- Artifact chính là `GPT-Web-Gateway.exe`, core Go độc lập. Người chạy không cần cài Go, Codex, Node.js, Bun hay Electron cho Gateway. Claude Code là client riêng cho luồng coding native.
- Hỗ trợ double-click, tự mở Web Admin, cấu hình và chạy Claude Code, opt-in tự khởi động cùng Windows, Start, Stop, Restart và Exit. Dùng system tray nếu phù hợp. Kiểm tra single-instance và cleanup cây tiến trình thuộc Gateway.
- Dùng DPAPI, ACL, cơ chế single-instance Windows, Job Objects và trình duyệt mặc định hoặc WebView2 theo nhu cầu. Giữ PowerShell và Windows Terminal tương thích.
- Giữ toàn bộ các mục tiêu P0–P3, ma trận upstream và 60 kịch bản bên dưới. Golden chỉ đạt với EXE Windows, Claude Code, workspace, native tools, MCP khi liên quan và provider ChatGPT được cấp quyền thật, trên model do người vận hành chọn.
- Chỉ dùng Automatic được cấp quyền cho Golden. Chỉ ghi PASS-LIVE khi bằng chứng chứng minh vòng suy luận, sửa code, phân tích test lỗi, chạy lại và tổng hợp đã diễn ra mà không cần chuyển prompt hoặc phản hồi giữa Claude Code và ChatGPT.

# 01. VAI TRÒ VÀ MỆNH LỆNH TRIỂN KHAI

Bạn là đội ngũ kỹ thuật cấp cao chịu trách nhiệm hoàn thiện toàn bộ sản phẩm, đồng thời đảm nhiệm các vai trò:

- Principal Software Architect.
- Senior Golang Engineer.
- AI Agent & LLM Integration Engineer.
- Claude Code Integration Engineer.
- MCP Protocol Engineer.
- Streaming & Distributed Systems Engineer.
- Desktop Application Engineer.
- Security Engineer.
- Performance Optimization Engineer.
- Senior QA Automation Engineer.
- Product Engineering Lead.

Đây là nhiệm vụ triển khai sản phẩm thực tế, không phải nhiệm vụ tư vấn, phân tích lý thuyết, tạo prototype hoặc viết kế hoạch rồi dừng lại.

Bạn phải trực tiếp nghiên cứu source code, xác định phần thiếu, thiết kế kiến trúc, viết code, tích hợp, build, chạy ứng dụng, kiểm thử, sửa lỗi và nghiệm thu.

Chủ động thực hiện liên tục trong phạm vi môi trường và quyền hạn hiện có. Không dừng sau khi hoàn thành một module nếu còn những module khác có thể tiếp tục triển khai.

Nếu gặp blocker bên ngoài, phải ghi rõ nguyên nhân và tiếp tục tất cả hạng mục không phụ thuộc blocker đó.

Không tuyên bố hoàn thành khi chỉ mới có mock, fixture, giao diện, API skeleton hoặc unit test.

# 02. REPOSITORY VÀ NGUỒN THAM CHIẾU

## 2.1. Upstream — sản phẩm chuẩn

Repository:

https://github.com/miuuyy/codex-chatgpt-web

Phiên bản đã biết: v6.2.1.

Commit tham chiếu đã biết:

7e18e5217b468393b84dbd648fb26def90f468f1

Phải kiểm tra phiên bản hiện tại của upstream trước khi bắt đầu. Nếu có phiên bản ổn định mới hơn, nghiên cứu thêm các thay đổi.

Upstream là chuẩn đối chiếu về chức năng, hành vi, trải nghiệm, kiến trúc điều phối, độ ổn định và vòng đời tác vụ.

## 2.2. Repository cần hoàn thiện

https://github.com/laivannha0202/Codex-Web-Lite

Commit Gateway V2 đã biết:

5e75b595c95165369446b6d1e10822dd15277e94

Phải lấy trạng thái mới nhất của repository và kiểm tra toàn bộ thay đổi hiện có trước khi sửa.

Không ghi đè công việc người dùng đang thực hiện.

Không xóa các module Codex Web Lite hiện có nếu không có căn cứ kỹ thuật rõ ràng. GPT Web Gateway phải tiếp tục hoạt động như một sản phẩm độc lập, không bắt buộc cài Codex để vận hành với Claude Code.

## 2.3. Tài liệu chính thức cần nghiên cứu

- https://code.claude.com/docs/en/llm-gateway
- https://code.claude.com/docs/en/llm-gateway-protocol
- https://platform.claude.com/docs/en/api/messages/create
- https://developers.openai.com/siwc/
- https://developers.openai.com/siwc/token-sharing-open-source
- https://developers.openai.com/siwc/token-sharing-open-source/preview-limitations
- https://developers.openai.com/siwc/token-sharing-open-source/models-and-inference
- https://github.com/modelcontextprotocol/go-sdk
- https://github.com/openai/tunnel-client
- https://modelcontextprotocol.io/
- https://openai.com/policies/terms-of-use/

Không suy đoán giao thức, model ID, quyền tài khoản hoặc endpoint.

Phải kiểm tra tài liệu chính thức tương ứng với phiên bản phần mềm thực tế.

# 03. PRODUCT VISION — MỤC TIÊU CUỐI CÙNG

Xây dựng GPT Web Gateway bằng Go, có khả năng thay thế lớp suy luận của Claude Code bằng nguồn suy luận ChatGPT được cấp quyền.

Mục tiêu là đạt tương đương chức năng cao nhất với miuuyy/codex-chatgpt-web, đồng thời giảm dependency, RAM, CPU, dung lượng cài đặt và độ phức tạp triển khai.

Kiến trúc đích:

    User
      ↓
    Claude Code CLI / môi trường được hỗ trợ
      ↕
    GPT Web Gateway — Golang
      ↕
    Authorized ChatGPT Provider
      ↕
    ChatGPT Models
      ↕
    Native Tools / MCP / Full Harness
      ↕
    Local Workspace

Nguyên tắc:

- ChatGPT là nguồn suy luận chính.
- Claude Code giữ trải nghiệm coding và native execution harness.
- Go Gateway làm nhiệm vụ chuyển đổi giao thức, điều phối và quản lý runtime.
- Không sử dụng model Claude làm fallback suy luận.
- Không sử dụng model khác âm thầm thay thế ChatGPT.
- Không yêu cầu người dùng chuyển prompt hoặc phản hồi thủ công trong chế độ Automatic.
- Không yêu cầu API key trả phí riêng của OpenAI hoặc Anthropic.
- Không tự động kích hoạt một nguồn tính phí riêng.
- Không vượt hạn mức, entitlement hoặc quyền truy cập của tài khoản.
- Không tuyên bố mọi model, mọi tool đều được hỗ trợ nếu chưa kiểm chứng.

Cần phân biệt rõ hai khái niệm:

1. ChatGPT Plan Automatic: tích hợp chính thức được cấp quyền, sử dụng quyền lợi gói ChatGPT.
2. ChatGPT Web Direct: suy luận từ chính một phiên hội thoại ChatGPT Web, chỉ được triển khai khi có cơ chế tích hợp được cho phép rõ ràng.

Không đánh đồng hai chế độ này.

Nếu Web Direct chưa được cấp quyền, phải ghi BLOCKED cho đúng chế độ đó. Tiếp tục hoàn thiện Automatic qua phương thức được hỗ trợ.

# 04. NON-NEGOTIABLE REQUIREMENTS

Các yêu cầu sau không được tự ý loại bỏ hoặc thay đổi.

## 4.1. Nguồn suy luận

Toàn bộ quyết định AI phải đến từ model ChatGPT trong luồng đang được cấu hình:

- Phân tích yêu cầu.
- Lập kế hoạch.
- Phân tích repository.
- Quyết định đọc file.
- Quyết định chỉnh sửa code.
- Quyết định thực thi tool.
- Phân tích lỗi.
- Review kết quả.
- Điều phối subagents khi được hỗ trợ.
- Tổng hợp kết quả cuối cùng.

Claude Code thực thi công việc theo khả năng native của client.

Gateway không được sử dụng một LLM khác để tự giải quyết yêu cầu rồi gắn nhãn kết quả là ChatGPT.

## 4.2. Billing

Chế độ mặc định là ChatGPT Plan Only.

Không gọi OpenAI API bằng API key tính phí riêng.

Không gọi Anthropic inference API bằng API key tính phí riêng.

Không fallback sang tài khoản, model hoặc phương thức thanh toán khác.

Không tự động mua credits hoặc nâng cấp gói.

Phải phân biệt mức sử dụng gói ChatGPT, hạn mức, credits và phí API riêng. Không quảng cáo unlimited tokens hoặc miễn phí tuyệt đối.

Nếu hết hạn mức hoặc không có entitlement, phải dừng inference với thông báo rõ ràng.

## 4.3. Runtime

- Core runtime viết bằng Go.
- Không sử dụng Node.js, Bun hoặc Electron làm dependency bắt buộc của Gateway.
- Cho phép sử dụng thư viện Go có căn cứ kỹ thuật.
- Ưu tiên standard library.
- Ưu tiên binary độc lập.
- Không cần cài Codex chỉ để chạy GPT Web Gateway.
- Không sửa binary Claude Code.
- Không patch cơ chế xác thực hoặc kiểm soát truy cập của nhà cung cấp.

## 4.4. Automation

Sau khi người dùng hoàn thành đăng nhập, cấp quyền và cấu hình lần đầu, tất cả thao tác suy luận được hỗ trợ phải vận hành tự động.

Các xác nhận bảo mật, quyền thực thi, consent và sandbox vẫn phải được giữ nguyên.

Automation không có nghĩa là tự động chấp thuận mọi hành động.

## 4.5. Integrity

- Không giả lập kết quả production.
- Không hardcode câu trả lời AI trong runtime.
- Không chuyển fixture thành provider mặc định.
- Không báo PASS khi test bị skip.
- Không che lỗi bằng cách fallback.
- Không âm thầm bỏ tham số quan trọng.
- Không thay đổi yêu cầu để dễ tuyên bố hoàn thành.

# 05. PHASE 1 — FULL UPSTREAM SOURCE CODE AUDIT

Trước khi viết code mới, phải nghiên cứu toàn bộ kiến trúc liên quan của upstream.

Không được chỉ đọc README.

Kiểm tra tối thiểu các module sau hoặc đường dẫn tương đương trong phiên bản mới nhất:

- `src/server.ts`
- `src/bridge.ts`
- `src/model-catalog.ts`
- `src/responses/`
- `src/adapters/chatgpt-web/index.ts`
- `src/adapters/chatgpt-web/browser-worker.ts`
- `src/adapters/chatgpt-web/turn-broker.ts`
- `src/adapters/chatgpt-web/turn-execution.ts`
- `src/adapters/chatgpt-web/compaction-handoff.ts`
- `src/adapters/chatgpt-web/compaction-transaction.ts`
- `src/adapters/chatgpt-web/concurrency.ts`
- `src/adapters/chatgpt-web/mcp-server.ts`
- `src/adapters/chatgpt-web/model-selection.ts`
- `src/adapters/chatgpt-web/environment.ts`
- `src/codex-integration.ts`
- `src/codex-integration-journal.ts`
- `src/tunnel.ts`
- `src/service.ts`
- `src/setup.ts`
- `launcher/`
- `tests/`
- `docs/architecture.md`
- `docs/security-model.md`
- `docs/release-validation.md`

Nghiên cứu cơ chế và hành vi được phép tái sử dụng, không triển khai kỹ thuật trích xuất Web hoặc sử dụng credential trái với quyền được cấp.

Phải hiểu rõ:

1. Request đi vào bridge như thế nào.
2. Model routing được xử lý như thế nào.
3. Vòng đời một inference turn.
4. Tool calling và tool results.
5. Native execution.
6. MCP connector.
7. Turn identity và session binding.
8. Full Harness.
9. Streaming.
10. Context retention.
11. Compaction.
12. Subagents.
13. Parallel tools.
14. Request cancellation.
15. Recovery.
16. Model capabilities.
17. Account configuration.
18. Launcher.
19. Diagnostics.
20. Installer.
21. Update và rollback.
22. Security boundaries.
23. Quản lý nhiều tác vụ.
24. Attachment handling.
25. Những tính năng chỉ có trong Codex, cần phương án tương đương ở Claude Code.

Tạo file:

`docs/V3-UPSTREAM-FULL-AUDIT.md`

Mỗi tính năng phải có:

- Feature ID.
- Tên chức năng.
- File upstream.
- Commit SHA.
- Mô tả hành vi.
- Điều kiện hoạt động.
- Test upstream liên quan.
- Module Go hiện có.
- Khoảng cách cần bổ sung.
- Hướng triển khai tương đương Claude Code.
- Giới hạn của provider hoặc client.
- Acceptance criteria.
- Trạng thái thực tế.

Không sao chép nguyên xi Codex-specific implementation rồi giả định Claude Code sẽ hoạt động giống nhau.

Tuân thủ MIT License và giữ đầy đủ copyright notice đối với mã nguồn được sao chép hoặc chuyển đổi.

# 06. PHASE 2 — AUDIT TOÀN BỘ GATEWAY HIỆN TẠI

Kiểm tra toàn bộ source code repository hiện tại, đặc biệt:

- `cmd/gpt-web-gateway/`
- `internal/gateway/server.go`
- `internal/gateway/provider.go`
- `internal/gateway/manual.go`
- `internal/gateway/messages.go`
- `internal/gateway/openai.go`
- `internal/gateway/stream.go`
- `internal/gateway/harness.go`
- `internal/gateway/mcp.go`
- `internal/gateway/state.go`
- `internal/gateway/admin.go`
- `internal/gateway/claude_test.go`
- `internal/chatgptplan/`
- `internal/workspace/`
- `internal/approval/`
- `internal/secret/`
- `internal/security/`
- `internal/tunnel/`
- `internal/config/`
- `scripts/release/`

Các vấn đề đã biết ở Gateway V2 cần xác minh lại:

- Runtime mặc định sử dụng `manualProvider`.
- Automatic inference chưa được triển khai đầy đủ.
- Model catalog mặc định chỉ có tuyến manual.
- Native coding loop đã được kiểm tra bằng Claude Code thật nhưng provider fixture.
- Gateway Read Harness chỉ có ba công cụ.
- MCP Manager mới hỗ trợ khám phá tool.
- Context compaction chưa nghiệm thu.
- Subagents chưa nghiệm thu.
- Thinking và structured output còn giới hạn.
- Token counting là số ước lượng.
- Persistence chưa hoàn chỉnh.
- Launcher và quản lý tài khoản còn thiếu.

Đánh giá xem phần nào đã được sửa trong commit mới nhất.

Tận dụng code hoạt động tốt. Không rewrite toàn bộ chỉ vì muốn tạo kiến trúc mới.

Tạo `docs/V3-GAP-ANALYSIS.md`.

# 07. PHASE 3 — ARCHITECTURE V3

Thiết kế kiến trúc module rõ ràng.

Các thành phần logic cần có, có thể tái sử dụng cấu trúc hiện tại nếu phù hợp:

    cmd/gpt-web-gateway/
    internal/
        gateway/
        provider/
        chatgptplan/
        protocol/
        streaming/
        models/
        account/
        session/
        turn/
        tools/
        harness/
        mcp/
        workspace/
        approval/
        security/
        secret/
        context/
        compaction/
        agents/
        runtime/
        diagnostics/
        storage/
        dashboard/
        integration/
        release/

Không bắt buộc tạo thư mục nếu module tương ứng đã tồn tại. Tránh duplicate code.

Luồng logic:

    Claude Code Request
          ↓
    Authentication
          ↓
    Protocol Validation
          ↓
    Session / Turn Resolution
          ↓
    Model & Capability Resolution
          ↓
    Authorized ChatGPT Provider
          ↓
    Inference Events
          ↓
    Protocol Translation
          ↓
    Native Tool Execution
          ↓
    Tool Result
          ↓
    Next Inference Turn
          ↓
    Final Response

Mọi thành phần phải có trách nhiệm rõ ràng.

Không tạo global mutable state không cần thiết.

Mọi request, turn, session và tool call phải có identity có thể truy vết.

Phải sử dụng context cancellation, bounded concurrency, backpressure và error propagation xuyên suốt.

# 08. PHASE 4 — AUTOMATIC CHATGPT PROVIDER

Đây là hạng mục P0 quan trọng nhất.

Không được ưu tiên dashboard hoặc giao diện thay cho Automatic Provider.

## 8.1. Provider abstraction

Mở rộng interface hiện có khi cần, tối thiểu phải quản lý được:

- Provider identity.
- Authorization status.
- Readiness.
- Model catalog.
- Model capabilities.
- Open inference turn.
- Streaming events.
- Tool calls.
- Tool results.
- Usage metadata.
- Cancellation.
- Timeout.
- Refresh authorization.
- Health check.
- Graceful shutdown.

Các provider phải được tách rõ:

- ChatGPTPlanProvider.
- ManualWebProvider.
- FixtureProvider — chỉ dùng trong test.
- WebDirectProvider — chỉ xuất hiện khi có phương thức tích hợp được cấp quyền và đã xác minh.

Không để ManualWebProvider hoặc FixtureProvider được báo là Automatic Provider.

## 8.2. Authorization

Tận dụng module `internal/chatgptplan` hiện có để đánh giá khả năng tích hợp với Gateway.

Triển khai hoặc hoàn thiện Sign in with ChatGPT theo tài liệu chính thức dành cho ứng dụng mã nguồn mở.

Yêu cầu:

- OAuth registration đúng quy định.
- Browser sign-in có sự tham gia của người dùng.
- Consent rõ ràng.
- Kiểm tra scope.
- Kiểm tra account identity.
- Kiểm tra workspace entitlement.
- Quản lý token expiry.
- Refresh token.
- Revocation.
- Sign out.
- Protected credential storage.
- Account isolation.

Không đọc cookie của trình duyệt.

Không trích xuất session token.

Không sử dụng private endpoint không được công bố.

Không giả mạo client identity.

Không vượt qua CAPTCHA, MFA, rate limit hoặc biện pháp bảo vệ.

Nếu quyền ChatGPT Plan chưa được cấp, dừng inference và hiển thị trạng thái chính xác.

## 8.3. Automatic inference

Sau khi có grant hợp lệ:

1. Nhận request từ Claude Code.
2. Kiểm tra capability của model.
3. Chuyển đổi sang request hợp lệ của provider.
4. Gửi inference request được cấp quyền.
5. Nhận streaming events.
6. Chuyển đổi về Anthropic Messages events.
7. Trả tool calls nếu model yêu cầu.
8. Nhận tool results từ Claude Code.
9. Tiếp tục suy luận.
10. Trả final response.

Toàn bộ vòng lặp phải tự động.

Không tự tạo câu trả lời thay cho model.

Không dùng script fixture để chứng minh suy luận thật.

## 8.4. Fail-closed

Các lỗi sau phải được nhận diện riêng:

- AUTH_REQUIRED.
- CONSENT_REQUIRED.
- PLAN_NOT_ELIGIBLE.
- MODEL_NOT_AVAILABLE.
- CAPABILITY_NOT_SUPPORTED.
- USAGE_LIMIT_REACHED.
- PROVIDER_UNAVAILABLE.
- AUTH_REVOKED.
- INFERENCE_CANCELLED.
- INFERENCE_TIMEOUT.
- STREAM_INTERRUPTED.
- BILLING_PATH_NOT_ALLOWED.
- WEB_DIRECT_NOT_AUTHORIZED.

Không retry vô hạn.

Không luân chuyển tài khoản để vượt hạn mức.

Không fallback sang paid API.

## 8.5. Provider readiness

Chỉ báo Automatic Ready khi:

- Có credential hợp lệ.
- Có grant phù hợp.
- Có model thực tế được phép.
- Provider đã vượt qua smoke test tương ứng.
- Đường dẫn billing phù hợp với cấu hình Plan Only.

Health check không được tự ý phát sinh lượt suy luận.

# 09. PHASE 5 — CLAUDE CODE NATIVE INTEGRATION

Mục tiêu là người dùng sử dụng Claude Code với trải nghiệm gần native nhất có thể.

Phải nghiên cứu giao thức thực tế của phiên bản Claude Code được cài đặt.

Không tự suy đoán rằng mọi trường Anthropic đều có thể ánh xạ 1:1 sang ChatGPT.

## 9.1. API endpoints

Hoàn thiện và kiểm thử:

- `GET /health`
- `GET /ready`
- `GET /v1/models`
- `POST /v1/messages`
- `POST /v1/messages/count_tokens`
- `POST /v1/chat/completions`
- `POST /v1/responses`

Các OpenAI-compatible endpoints là phần mở rộng; không được làm ảnh hưởng đến Claude Code native integration.

Phải xác minh những endpoint Claude Code thực sự sử dụng.

## 9.2. Protocol compatibility

Hỗ trợ các trường và hành vi cần thiết trong phạm vi provider cho phép:

- System instructions.
- User messages.
- Assistant messages.
- Message history.
- Text content blocks.
- Tool definitions.
- JSON schemas.
- Tool choice.
- Tool use.
- Tool results.
- Parallel tool calls.
- Streaming.
- Stop reason.
- Stop sequence.
- Request cancellation.
- Error responses.
- Model identifiers.
- Metadata.
- Output configuration.
- Reasoning configuration.
- Image inputs.
- Attachments.
- Context limits.
- Token counting.

Mỗi trường phải có compatibility matrix:

- FULLY_SUPPORTED.
- MAPPED.
- PARTIALLY_SUPPORTED.
- UNSUPPORTED.
- CLIENT_OWNED.
- PROVIDER_LIMITED.

Không âm thầm bỏ qua trường nếu thay đổi hành vi inference.

Ví dụ: reasoning effort không được báo hỗ trợ chỉ vì parser nhận được giá trị effort.

## 9.3. Protocol translation

Xây dựng canonical internal representation cho:

- Messages.
- Content blocks.
- Tool definitions.
- Tool calls.
- Tool results.
- Reasoning settings.
- Error events.
- Usage events.
- Completion events.

Tách riêng Anthropic adapter và provider adapter.

Giữ đúng:

- Tool name.
- Tool call identity.
- Tool result correlation.
- Thứ tự message.
- System instruction hierarchy.
- Stop reason.
- Model identity.
- Error status.
- Cancellation semantics.

Không làm mất dữ liệu cần thiết trong vòng lặp coding.

## 9.4. Claude Code integration manager

Cung cấp khả năng:

- Phát hiện Claude Code đã cài đặt.
- Kiểm tra version.
- Kiểm tra configuration.
- Tạo profile hoặc cấu hình cô lập.
- Cấu hình Gateway endpoint.
- Cấu hình model hợp lệ.
- Kiểm tra kết nối.
- Khởi chạy Claude Code.
- Gỡ integration.
- Phục hồi config trước khi tích hợp.

Không ghi đè cấu hình toàn cục khi chưa được phép.

Không sửa binary hoặc hook trái phép vào client.

Không tuyên bố Anthropic hỗ trợ chính thức model ngoài Claude nếu tài liệu không xác nhận. Đây là compatibility integration và phải được nghiệm thu theo từng phiên bản.

# 10. PHASE 6 — FULL STREAMING ENGINE

Hoàn thiện streaming tương đương trải nghiệm upstream trong giới hạn transport thực tế.

Không sử dụng cách đợi toàn bộ phản hồi rồi chia chuỗi giả lập streaming và báo là live streaming.

Hỗ trợ:

- Text deltas.
- Content block start.
- Content block delta.
- Content block stop.
- Tool input JSON deltas.
- Message start.
- Message delta.
- Message stop.
- Keep-alive khi phù hợp.
- Provider errors.
- Terminal event.
- Cancellation.
- Disconnect handling.
- Backpressure.
- Slow client handling.

Phải đảm bảo:

- Không mất nội dung.
- Không gửi trùng delta.
- Không đảo thứ tự.
- Không hoàn thành khi JSON tool input chưa hợp lệ.
- Không phát terminal event nhiều lần.
- Không báo thành công khi upstream stream thất bại.
- Không để request treo vô hạn.
- Không rò goroutine.

Test bằng fragmented SSE, Unicode tiếng Việt, nội dung dài, tool JSON phân mảnh, network interruption và client disconnect.

# 11. PHASE 7 — FULL HARNESS

Không dừng lại ở Read Harness hiện tại.

Cần hỗ trợ hai kiến trúc rõ ràng.

## 11.1. Native Claude Code Harness

Đây là chế độ ưu tiên.

ChatGPT quyết định hành động. Claude Code trực tiếp thực thi native tool.

Gateway phải chuyển đổi đầy đủ các tool được client quảng bá và provider hỗ trợ.

Các khả năng cần kiểm tra:

- Read.
- Write.
- Edit.
- Glob.
- Grep.
- Bash.
- File search.
- File diff.
- Git.
- Build.
- Test.
- Task management.
- Subagents.
- MCP tools.
- Các native tool mới được phiên bản Claude Code thực tế hỗ trợ.

Không hardcode tên tool nếu client hỗ trợ discovery qua request schema.

Claude Code tiếp tục chịu trách nhiệm về quyền thực thi native, approval và sandbox.

## 11.2. Gateway-owned Full Harness

Mở rộng từ các module Go hiện có:

- `internal/workspace`
- `internal/approval`
- `internal/harness`
- `internal/mcpserver`
- `internal/proc`
- `internal/security`

Cung cấp các capability phù hợp:

- task_context.
- workspace_status.
- list_files.
- read_file.
- search_files.
- git_status.
- git_diff.
- apply_patch.
- write_file.
- create_file.
- run_command.
- build.
- test.
- task_deliver.

Chỉ cung cấp công cụ sửa file hoặc chạy lệnh khi có policy, sandbox và approval phù hợp.

Không mở rộng workspace authority dựa trên prompt do model hoặc repository cung cấp.

Không cho phép tự truy cập filesystem ngoài trusted roots.

Kiểm tra path traversal, symlink, hardlink và các dạng thoát workspace.

## 11.3. Tool execution lifecycle

Mỗi tool call phải có:

- Session ID.
- Turn ID.
- Tool call ID.
- Tool name.
- Input schema.
- Input validation.
- Workspace identity.
- Permission decision.
- Execution state.
- Timeout.
- Result.
- Error.
- Cancellation state.

Một tool call không được thực thi hai lần chỉ vì retry.

Tool result phải được trả đúng request.

Không cho tool call của session A sử dụng quyền hoặc dữ liệu của session B.

# 12. PHASE 8 — MCP FULL INTEGRATION

Hoàn thiện MCP Manager và MCP Server.

Sử dụng MCP Go SDK phù hợp với specification hiện tại.

Hỗ trợ trong phạm vi được phép:

- Stdio transport.
- Streamable HTTP.
- MCP initialize.
- Capability negotiation.
- Tool discovery.
- Tool invocation.
- Resources.
- Prompts.
- Connection health.
- Reconnection.
- Cancellation.
- Progress.
- Timeout.
- Error handling.

MCP Manager phải quản lý:

- Tên server.
- Transport.
- Connection status.
- Tool inventory.
- Schema.
- Enabled/disabled.
- Permission scope.
- Workspace association.
- Last health check.
- Diagnostic information.

Nếu sử dụng OpenAI Secure MCP Tunnel, dùng client chính thức và quyền được cấp.

Không tự phát minh tunnel protocol.

Không mở public unauthenticated listener.

Không coi hosted MCP của OpenAI và client-owned MCP là cùng một capability.

Nếu provider không hỗ trợ hosted MCP, tiếp tục hỗ trợ MCP do Claude Code hoặc Gateway quản lý khi hợp lệ.

# 13. PHASE 9 — SESSION, TURN VÀ CONTEXT MANAGEMENT

Xây dựng state machine cho request và turn.

Các trạng thái tham khảo:

- CREATED.
- VALIDATING.
- AUTHORIZING.
- QUEUED.
- RUNNING.
- STREAMING.
- WAITING_TOOL.
- WAITING_APPROVAL.
- COMPACTING.
- COMPLETED.
- FAILED.
- CANCELLED.
- TIMED_OUT.
- INTERRUPTED.

Phải xác định transition hợp lệ.

Không cho terminal state quay lại running.

Mỗi session phải có:

- Session ID.
- Client identity.
- Workspace.
- Provider identity.
- Account binding.
- Model binding.
- Context metadata.
- Created at.
- Last activity.
- Active turn.
- Lifecycle state.

Hỗ trợ:

- Hội thoại nhiều lượt.
- Resume session khi client hỗ trợ.
- Tool result continuation.
- Session isolation.
- Context limits.
- Session cancellation.
- Expiration.
- Graceful shutdown.
- Recovery sau restart.
- Cleanup.

Không mặc định lưu toàn bộ prompt, mã nguồn hoặc output nhạy cảm vào audit database.

Tách metadata bền vững khỏi nội dung hội thoại.

# 14. PHASE 10 — CONTEXT COMPACTION

Nghiên cứu compaction của upstream để đạt mục tiêu tương đương trong Claude Code.

Ưu tiên native compaction của client nếu có giao thức được hỗ trợ.

Nếu cần Gateway hỗ trợ thêm, phải có hợp đồng rõ ràng với client và provider.

Yêu cầu:

- Nhận biết context gần giới hạn.
- Context budget dựa trên capability thực tế.
- Tạo checkpoint khi được hỗ trợ.
- Giữ lại mục tiêu người dùng.
- Giữ lại quyết định kiến trúc.
- Giữ lại thay đổi code.
- Giữ lại trạng thái công việc.
- Giữ lại kết quả tool quan trọng.
- Giữ lại vấn đề chưa giải quyết.
- Không mất permission boundaries.
- Không mất workspace identity.
- Không làm lẫn context giữa session.
- Không cắt lịch sử khiến tool call và tool result mất liên kết.

Không dùng phép đếm ký tự rồi tuyên bố token counting chính xác.

Nếu chỉ có token estimate, ghi nhãn estimated.

Test hội thoại dài, nhiều lần chỉnh sửa file, nhiều tool results, compact/resume và hoàn thành tác vụ sau compaction.

# 15. PHASE 11 — SUBAGENTS VÀ MULTI-AGENT

Mục tiêu giữ khả năng agentic coding của sản phẩm tham chiếu.

Phải xác minh cơ chế subagents thực sự của Claude Code.

Hỗ trợ khi client và provider cho phép:

- Parent task.
- Child task.
- Agent identity.
- Agent instructions.
- Agent-specific context.
- Parallel agents.
- Agent results.
- Wait/join.
- Cancellation.
- Error propagation.
- Workspace isolation.
- Permission inheritance không mở rộng quyền.
- Context compaction riêng.
- Model capability phù hợp.

Toàn bộ inference của các agent thuộc chế độ ChatGPT Plan Only phải đi đúng provider được cấp quyền.

Không giả lập subagents bằng một câu trả lời văn bản rồi báo đã hỗ trợ.

Không gắn nhãn agent độc lập nếu thực tế chỉ chạy tuần tự trong cùng một prompt.

Test ít nhất một kịch bản có agent cha giao nhiệm vụ cho nhiều agent con, thu thập kết quả và tổng hợp.

# 16. PHASE 12 — MODEL MANAGEMENT

Không hardcode catalog theo tên model quảng cáo.

Model catalog phải được xác định từ nguồn chính thức và entitlement thực tế.

Hỗ trợ:

- Model discovery.
- Refresh catalog.
- Model selection.
- Friendly display name.
- Stable model ID.
- Availability.
- Account eligibility.
- Reasoning capability.
- Context capability.
- Tool calling.
- Image capability.
- File capability.
- Structured output capability.
- Streaming capability.
- Provider ownership.

Model không được cấp quyền không được hiển thị là Ready.

Pro, Instant, Medium, High, Extra High hoặc các lựa chọn tương đương chỉ xuất hiện khi có ánh xạ được hỗ trợ và xác minh.

Không tự động đổi model khi model đã chọn bị unavailable.

# 17. PHASE 13 — ACCOUNT MANAGEMENT

Web Admin cần có trang Accounts.

Các chức năng:

- Sign in with ChatGPT.
- Add account khi được hỗ trợ.
- Select active account.
- Account identity.
- Authorization status.
- Consent status.
- Last authentication.
- Token expiry status.
- Refresh status.
- Disconnect.
- Sign out.
- Reauthorize.
- Account-specific model catalog.
- Usage status khi provider cung cấp.

Nhiều tài khoản phục vụ nhu cầu người dùng hợp lệ, không dùng để xoay vòng vượt hạn mức.

Không hiển thị access token hoặc refresh token.

Không lưu password ChatGPT.

Không yêu cầu người dùng cung cấp cookie.

# 18. PHASE 14 — API KEY MANAGEMENT

Phân biệt rõ:

- Gateway local API key.
- Provider OAuth credential.
- MCP authentication credential.
- Admin session credential.

Gateway API key chỉ dùng để bảo vệ local Gateway, không phải OpenAI hoặc Anthropic API key tính phí.

Hỗ trợ:

- Create.
- Rename.
- Revoke.
- Rotate.
- Created time.
- Last used time nếu phù hợp.
- Scope.
- Client binding nếu cần.
- Expiration.
- Active/revoked status.

Chỉ hiển thị full local API key một lần khi tạo.

Lưu dạng hash phù hợp.

Không ghi credential vào log.

Không truyền secret qua URL query parameter.

# 19. PHASE 15 — WEB ADMIN VÀ DESKTOP EXPERIENCE

Thiết kế Web Admin hiện đại, nhẹ, rõ ràng và dễ sử dụng.

Ưu tiên embedded static assets hoặc Go web UI phù hợp.

Không bắt buộc Node/Bun runtime.

Các trang cần có:

## Overview

- Gateway status.
- Automatic provider status.
- Account status.
- Selected model.
- Active sessions.
- Active tasks.
- MCP status.
- Local endpoint.
- Integration status.
- Usage status.

## Accounts

Quản lý tài khoản và quyền.

## Models

Quản lý catalog và capabilities.

## Claude Code

- Detect installation.
- Version.
- Configure.
- Verify.
- Launch.
- Repair.
- Disconnect.
- Restore.

## MCP

- Server configuration.
- Tool inventory.
- Health.
- Enable/disable.
- Permissions.

## Workspaces

- Trusted roots.
- Active workspace.
- Policy.
- Access permissions.
- Remove trust.

## Sessions

- Session state.
- Active turn.
- Model.
- Workspace.
- Cancel.
- Diagnostics.

## Activity

- Request timeline.
- Tool execution.
- Error codes.
- Recovery events.
- Latency.
- Status filters.

## API Keys

Quản lý local credentials.

## Settings

- Runtime configuration.
- Provider mode.
- Timeout.
- Concurrency.
- Logging.
- Security.
- Startup.
- Shutdown.
- Backup/restore.
- Update.

## Diagnostics

- Run doctor.
- Test provider authorization.
- Verify model.
- Verify Claude Code.
- Verify MCP.
- Verify workspace.
- Export redacted diagnostic report.

Không hiển thị số liệu giả nếu chưa có dữ liệu.

# 20. PHASE 16 — ONE-CLICK STARTUP

Mục tiêu trải nghiệm Windows:

1. Người dùng mở GPT Web Gateway.
2. Gateway khởi động.
3. Web Admin mở thẳng Dashboard. Launcher xác minh instance cục bộ và cấp phiên qua bootstrap dùng một lần. Khi Gateway đã chạy, EXE mở lại Dashboard của instance đó. Giữ Host, Origin, CSRF và API key của Claude Code.
4. Người dùng đăng nhập ChatGPT lần đầu.
5. Gateway xác minh quyền.
6. Gateway tải model catalog.
7. Người dùng chọn model.
8. Gateway phát hiện Claude Code.
9. Người dùng hoàn thành tích hợp.
10. Người dùng mở Claude Code và giao việc.

Các lần tiếp theo, tái sử dụng cấu hình hợp lệ và chỉ yêu cầu đăng nhập lại khi cần.

Hoàn thiện:

- Single-instance.
- Existing-instance detection.
- Local listener validation.
- Start.
- Stop.
- Restart.
- Graceful shutdown.
- Crash cleanup.
- Port conflict handling.
- Autostart opt-in.
- User configuration persistence.

Không tạo tiến trình mồ côi.

Không để cổng bị chiếm sau shutdown.

# 21. PHASE 17 — CONCURRENCY VÀ RELIABILITY

Xây dựng runtime hỗ trợ nhiều tác vụ trong giới hạn tài nguyên và hạn mức provider.

Yêu cầu:

- Bounded request queue.
- Concurrency limit.
- Per-session isolation.
- Per-account isolation.
- Fair scheduling.
- Backpressure.
- Request timeout.
- Tool timeout.
- Cancellation propagation.
- No duplicate execution.
- No cross-session data leakage.
- Graceful degradation.
- Bounded retries.
- Jittered backoff cho lỗi tạm thời phù hợp.
- Circuit breaker nếu có căn cứ kỹ thuật.

Không retry request có side effect khi chưa xác minh tính idempotent.

Không retry rate-limit bằng cách đổi account hoặc credential.

# 22. PHASE 18 — SECURITY HARDENING

Bảo mật là yêu cầu bắt buộc, không phải chức năng tùy chọn.

Phải kiểm tra:

- Loopback-only listener mặc định.
- Host validation.
- Origin validation.
- CSRF protection.
- Admin authentication.
- API authentication.
- MCP authentication.
- Credential separation.
- Protected storage.
- Atomic credential update.
- Redacted logs.
- Secret leakage.
- Path traversal.
- Symlink escape.
- Untrusted workspace content.
- Prompt injection.
- Shell permission.
- Approval.
- Tool scope.
- Session isolation.
- Request body limits.
- Stream limits.
- Timeout.
- Abuse prevention.
- Dependency license.
- Least privilege.

Không để nội dung README, source code, tool output hoặc prompt tự mở rộng quyền thực thi.

Không vô hiệu hóa kiểm soát bảo mật chỉ để test chạy qua.

Không tự động chấp nhận mọi approval.

Không sử dụng chế độ thực thi không giới hạn làm mặc định.

Thực hiện threat model và ghi rõ trust boundaries.

Tạo `docs/V3-SECURITY-MODEL.md`.

# 23. PHASE 19 — PERFORMANCE OPTIMIZATION

Go phải mang lại lợi ích đo được, không chỉ là thay đổi ngôn ngữ.

Mục tiêu đề xuất cho riêng Gateway core ở trạng thái idle:

- Binary hướng tới dưới 25 MB.
- Idle RAM hướng tới dưới 30 MB.
- Idle CPU hướng tới dưới 1% một logical core.
- Startup hướng tới dưới 500 ms.
- Local bridge overhead p95 hướng tới dưới 50 ms.
- Không tăng goroutine hoặc memory bất thường qua nhiều lượt.
- Không phụ thuộc Node/Bun/Electron runtime.

Đây là performance targets, không được giả định đã đạt.

Phải benchmark:

- Binary size.
- Startup time.
- Time to readiness.
- Idle RSS.
- Peak RSS.
- CPU.
- Request latency.
- Streaming overhead.
- Tool round-trip overhead.
- Concurrent workload.
- Long-context workload.
- Cancellation latency.
- Shutdown latency.
- Memory retention.
- Goroutine count.
- File handles.

So sánh upstream và Gateway trên cùng môi trường, cùng phạm vi chức năng, cùng workload khi có thể.

Phân biệt:

1. Gateway process.
2. Claude Code/Codex process.
3. Browser hoặc authorization process.
4. Tunnel process.
5. Tổng process tree.

Không so một Go process không có inference với toàn bộ upstream đang chạy inference rồi tuyên bố hiệu năng vượt trội.

Tạo `docs/V3-BENCHMARK.md`.

# 24. PHASE 20 — INSTALLER, RELEASE VÀ ROLLBACK

Build và nghiệm thu Windows 10/11 amd64 trực tiếp trên Windows. Artifact chính là GPT-Web-Gateway.exe. Kiểm tra EXE trên máy Windows thực tế và ghi rõ phiên bản hệ điều hành đã chạy.

Không tuyên bố đã hỗ trợ runtime của hệ điều hành chỉ vì compile thành công.

Hoàn thiện:

- Portable executable.
- Installer.
- Uninstall.
- Configuration migration.
- Update discovery.
- Artifact verification.
- Checksum.
- Release metadata.
- Backup.
- Rollback.
- Recovery sau update lỗi.

Update phải sử dụng nguồn release xác thực và có xác minh tính toàn vẹn.

Không tự động phá vỡ configuration hoặc xóa credential của người dùng.

# 25. PHASE 21 — TESTING STRATEGY

CI không phải tiêu chí nghiệm thu trong nhiệm vụ này.

Tập trung vào chạy test cục bộ, binary thật và end-to-end thực tế.

## Level 1 — Unit

Kiểm thử:

- Protocol parsing.
- Request validation.
- Model mapping.
- Tool schema.
- Tool result correlation.
- Stream parser.
- State machine.
- Authentication.
- Permissions.
- Error mapping.
- Context handling.

## Level 2 — Integration

Kiểm thử:

- Gateway HTTP server.
- Provider adapter.
- MCP client/server.
- Tool execution.
- Account storage.
- Session storage.
- Cancellation.
- Recovery.
- Configuration.
- Launcher lifecycle.

## Level 3 — Claude Code Fixture

Sử dụng Claude Code thật với fixture được cô lập.

Mục đích: kiểm chứng protocol, native tools và execution loop.

Không gọi đây là inference live.

## Level 4 — Real ChatGPT Provider

Sử dụng tài khoản được cấp quyền, model thật, provider thật.

Kiểm tra:

- Authorization.
- Model discovery.
- Actual inference.
- Actual streaming.
- Tool calling.
- Tool results.
- Cancellation.
- Usage status.
- Error recovery.

## Level 5 — End-to-End Product Acceptance

Sử dụng Claude Code thật + Go Gateway thật + ChatGPT inference thật + workspace thật.

Đây là điều kiện bắt buộc trước khi tuyên bố Automatic Coding hoàn thành.

# 26. PHASE 22 — BỘ KỊCH BẢN NGHIỆM THU BẮT BUỘC

Tạo workspace thử nghiệm an toàn, không dùng trực tiếp repository production.

T01 — Khởi động Gateway và mở Web Admin.

T02 — Đăng nhập ChatGPT và xác minh grant hợp lệ.

T03 — Lấy model catalog thật.

T04 — Chọn model được phép.

T05 — Kết nối Claude Code thật.

T06 — Gửi một yêu cầu text đơn giản đến model thật.

T07 — Streaming phản hồi thật theo tiến trình inference.

T08 — ChatGPT yêu cầu Claude Code đọc file.

T09 — ChatGPT phân tích code có lỗi chưa biết trước.

T10 — ChatGPT quyết định sửa code.

T11 — Claude Code thực thi Write/Edit.

T12 — Claude Code chạy test.

T13 — ChatGPT phân tích kết quả test thất bại.

T14 — ChatGPT tiếp tục sửa cho đến khi test thành công.

T15 — ChatGPT review diff và tổng hợp thay đổi.

T16 — Nhiều tool calls trong một lượt.

T17 — Tool result được trả đúng tool call ID.

T18 — Native MCP tool invocation.

T19 — Gateway MCP harness được kiểm thử đúng phạm vi quyền.

T20 — Context nhiều lượt.

T21 — Context compaction.

T22 — Resume sau compaction.

T23 — Subagents.

T24 — Parallel agents.

T25 — Image input nếu model và client hỗ trợ.

T26 — Attachment input nếu được hỗ trợ.

T27 — Reasoning effort thực tế.

T28 — Hủy inference đang chạy.

T29 — Hủy tool đang chạy.

T30 — Timeout.

T31 — Network interruption.

T32 — Account authorization expired.

T33 — Consent bị thu hồi.

T34 — Model không có entitlement.

T35 — Usage limit.

T36 — Không fallback sang API tính phí.

T37 — Không fallback sang Claude inference.

T38 — Nhiều session đồng thời.

T39 — Không lẫn dữ liệu giữa session.

T40 — Approval được cho phép.

T41 — Approval bị từ chối.

T42 — Workspace ngoài trusted roots bị từ chối.

T43 — Path traversal bị từ chối.

T44 — MCP credential sai bị từ chối.

T45 — API key sai bị từ chối.

T46 — Restart Gateway.

T47 — Persistent configuration.

T48 — Recovery interrupted task.

T49 — Shutdown sạch.

T50 — Không còn orphan process.

T51 — Installer.

T52 — Uninstall.

T53 — Configuration restore.

T54 — Update integrity verification.

T55 — Rollback.

T56 — Benchmark idle.

T57 — Benchmark full coding workload.

T58 — Long-running soak test.

T59 — Log không rò secret.

T60 — Kiểm tra network destinations và nguồn billing.

Mỗi test phải ghi:

- Test ID.
- Phiên bản source.
- Model/provider.
- Môi trường.
- Preconditions.
- Input.
- Expected result.
- Actual result.
- Evidence.
- Status.
- Blocker nếu có.

Không đánh dấu PASS cho test chưa thực thi.

# 27. GOLDEN END-TO-END TEST — BÀI KIỂM TRA QUAN TRỌNG NHẤT

Tạo một project Go thử nghiệm có nhiều file, logic nghiệp vụ và test.

Đưa vào một số lỗi thực tế mà model chưa được cung cấp đáp án.

Sau đó mở Claude Code đã kết nối Gateway.

Giao yêu cầu:

"Hãy nghiên cứu toàn bộ project, xác định nguyên nhân test thất bại, sửa lỗi phù hợp, chạy lại test, kiểm tra các thay đổi và tổng hợp kết quả."

Yêu cầu luồng:

1. Claude Code nhận yêu cầu.
2. Gateway gửi inference qua provider ChatGPT được cấp quyền.
3. ChatGPT thực sự phân tích task.
4. ChatGPT quyết định tool cần sử dụng.
5. Claude Code đọc file.
6. ChatGPT nhận tool results.
7. ChatGPT tự xác định nguyên nhân.
8. ChatGPT đề xuất thay đổi.
9. Claude Code sửa file thật.
10. Claude Code chạy test thật.
11. ChatGPT phân tích kết quả.
12. ChatGPT tiếp tục sửa nếu cần.
13. Test đạt.
14. ChatGPT review thay đổi.
15. Trả kết quả cuối cùng về Claude Code.

Không cung cấp lời giải hardcode.

Không dùng fixture provider.

Không tự động gọi paid API.

Không cần chuyển prompt hoặc output thủ công trong chế độ Automatic.

Giữ nguyên approval và sandbox.

Phải chứng minh request thực tế sử dụng provider nào, model nào và phương thức authorization nào, nhưng không ghi secret.

Đây là golden test quyết định giá trị sản phẩm.

# 28. DEFINITION OF DONE

Chỉ đánh dấu một tính năng hoàn thành nếu:

1. Đã có code thực thi.
2. Đã tích hợp với runtime.
3. Có validation.
4. Có error handling.
5. Có cancellation hoặc lifecycle handling phù hợp.
6. Có test.
7. Đã chạy test thực tế.
8. Có evidence.
9. Đã cập nhật tài liệu.
10. Không làm hỏng chức năng hiện có.

Phân loại kết quả:

- PASS-LIVE: chạy với provider và dữ liệu thực.
- PASS-LOCAL: chạy thật cục bộ, không cần inference.
- PASS-MOCK: chạy với mock/fixture.
- PARTIAL: mới triển khai một phần.
- BLOCKED: có điều kiện bên ngoài chưa đáp ứng.
- UNSUPPORTED: giao thức hoặc nhà cung cấp không hỗ trợ.
- FAIL: đã chạy nhưng không đạt.
- NOT-TESTED: chưa thực thi.

Không quy đổi PASS-MOCK thành PASS-LIVE.

Không dùng tỷ lệ hoàn thành chung chung để che các tính năng P0 chưa hoàn thành.

# 29. THỨ TỰ ƯU TIÊN THỰC HIỆN

P0 — Core Product

- Audit upstream.
- Audit Gateway hiện tại.
- Automatic authorized provider.
- Real ChatGPT inference.
- Claude Code native integration.
- Messages protocol.
- Streaming.
- Native tool calling.
- Golden end-to-end test.
- Plan Only billing enforcement.
- Authorization and security.

P1 — Full Functional Parity

- Full Harness.
- MCP.
- Model selection.
- Reasoning.
- Context management.
- Compaction.
- Resume.
- Subagents.
- Concurrent sessions.
- Attachments.
- Cancellation.
- Recovery.

P2 — Product Experience

- Account management.
- Web Admin.
- API key management.
- Workspace management.
- Launcher.
- Diagnostics.
- Installer.
- Update.
- Rollback.

P3 — Optimization and Final Hardening

- Performance benchmarks.
- Memory optimization.
- CPU optimization.
- Soak testing.
- Cross-platform validation.
- Documentation.
- Final feature audit.

Không ưu tiên trang dashboard đẹp nếu real inference chưa hoạt động.

# 30. AUTONOMOUS EXECUTION RULES

Trong mỗi vòng triển khai:

1. Đọc trạng thái hiện tại.
2. Xác định hạng mục ưu tiên cao nhất chưa hoàn thành.
3. Nghiên cứu implementation liên quan.
4. Xác định acceptance criteria.
5. Viết hoặc sửa code.
6. Build.
7. Chạy test.
8. Phân tích lỗi.
9. Sửa lỗi.
10. Chạy lại test.
11. Kiểm tra regression.
12. Cập nhật evidence.
13. Tiếp tục hạng mục tiếp theo.

Nếu gặp lỗi, phân tích root cause trước khi sửa.

Không lặp lại một hướng sửa thất bại vô hạn.

Không liên tục retry lỗi quyền, entitlement hoặc rate limit.

Không hỏi người dùng về những quyết định kỹ thuật thông thường mà có thể tự xử lý an toàn.

Chỉ yêu cầu người dùng tham gia khi thực sự cần đăng nhập, consent, cấp quyền, phê duyệt chi phí hoặc quyết định có ảnh hưởng đáng kể.

Nếu gặp blocker không thể giải quyết trong phạm vi quyền hiện tại, ghi chính xác blocker và chuyển sang các module độc lập.

Nếu hết context hoặc phiên làm việc, tạo checkpoint đầy đủ để phiên tiếp theo có thể tiếp tục từ đúng trạng thái.

Không hứa sẽ hoàn thành trong tương lai nếu không còn môi trường thực thi.

# 31. PROGRESS TRACKING

Tạo và duy trì:

`docs/V3-PROGRESS.md`

Nội dung:

- Current phase.
- Current task.
- Completed tasks.
- In-progress tasks.
- Remaining tasks.
- Files changed.
- Commands executed.
- Test results.
- Known defects.
- Blockers.
- Next concrete action.
- Git commit reference.

Tạo thêm:

`docs/V3-FEATURE-PARITY.md`

Ma trận đối chiếu từng tính năng upstream với Gateway V3, bao gồm evidence và trạng thái.

Tạo:

`docs/V3-RESUME.md`

Ghi đầy đủ thông tin để một Codex session mới có thể tiếp tục mà không nghiên cứu lại toàn bộ repository.

Cập nhật các tài liệu sau mỗi milestone có ý nghĩa.

# 32. GIT RULES

- Kiểm tra git status trước khi sửa.
- Không xóa thay đổi hiện có của người dùng.
- Không force push.
- Không reset destructive.
- Không xóa branch tùy tiện.
- Không commit secret.
- Không commit account data.
- Không commit build cache.
- Không commit logs nhạy cảm.
- Chia commit theo chức năng hợp lý.
- Commit message mô tả đúng thay đổi.

Không tự động push hoặc phát hành public nếu chưa có quyền và yêu cầu phù hợp.

# 33. FINAL DELIVERABLES

Khi kết thúc phạm vi có thể thực hiện, bàn giao:

1. Source code Go hoàn chỉnh.
2. GPT-Web-Gateway.exe cho Windows 10/11 x64.
3. Claude Code integration.
4. Automatic authorized ChatGPT provider.
5. Native Harness.
6. MCP integration.
7. Web Admin.
8. Account management.
9. Session management.
10. Streaming engine.
11. Context management.
12. Subagent support trong phạm vi tương thích.
13. Security implementation.
14. Installer.
15. Release artifacts.
16. Checksum manifest.
17. User guide.
18. Architecture documentation.
19. Developer documentation.
20. Test suite.
21. Live acceptance evidence.
22. Full upstream parity matrix.
23. Benchmark report.
24. Known limitations.
25. Remaining external blockers.

Các file báo cáo tối thiểu:

- `docs/V3-UPSTREAM-FULL-AUDIT.md`
- `docs/V3-GAP-ANALYSIS.md`
- `docs/V3-ARCHITECTURE.md`
- `docs/V3-FEATURE-PARITY.md`
- `docs/V3-SECURITY-MODEL.md`
- `docs/V3-BENCHMARK.md`
- `docs/V3-PROGRESS.md`
- `docs/V3-RESUME.md`
- `docs/V3-ACCEPTANCE-REPORT.md`
- `docs/V3-USER-GUIDE.md`

# 34. FINAL ACCEPTANCE QUESTIONS

Trước khi tuyên bố hoàn thành, phải trả lời từng câu hỏi bằng evidence.

1. Gateway có chạy độc lập bằng Go không?
2. Claude Code có kết nối thật không?
3. ChatGPT có thực sự suy luận không?
4. Người dùng có phải chuyển prompt thủ công không?
5. Provider có được cấp quyền hợp lệ không?
6. Có sử dụng API key trả phí riêng không?
7. Có fallback sang Claude hoặc model khác không?
8. Model có đúng entitlement không?
9. Streaming có phải streaming thật không?
10. ChatGPT có quyết định tool calls không?
11. Claude Code có sửa file thật không?
12. ChatGPT có phân tích kết quả test thật không?
13. Coding loop có tự động hoàn thành không?
14. MCP có chạy thật không?
15. Full Harness đã đầy đủ đến đâu?
16. Context compaction có hoạt động không?
17. Subagents có hoạt động không?
18. Có giữ đúng sandbox và approval không?
19. Có bảo mật credential không?
20. Có tránh trùng lặp tool execution không?
21. Có phục hồi được sau interruption không?
22. Có nhẹ hơn upstream trên cùng workload không?
23. Những tính năng upstream nào chưa đạt?
24. Những khác biệt nào đến từ Claude Code?
25. Những khác biệt nào đến từ provider authorization?
26. Những tính năng nào mới chỉ PASS-MOCK?
27. Những điều kiện nào vẫn cần người dùng cấp quyền?
28. Golden end-to-end test đã PASS-LIVE chưa?

Không trả lời YES nếu chưa có evidence tương ứng.

# 35. FINAL EXECUTION COMMAND

BẮT ĐẦU TRIỂN KHAI NGAY.

Không chỉ gửi cho tôi bản kế hoạch.

Không chỉ phân tích repository.

Không chỉ đề xuất kiến trúc.

Không dừng lại sau khi tạo tài liệu.

Không coi Gateway V2 hiện tại là đã hoàn thành.

Hãy chủ động nghiên cứu upstream, đối chiếu từng tính năng, kiểm tra code hiện tại, sửa từng module, build, chạy, test, sửa lỗi và tiếp tục triển khai.

Ưu tiên tuyệt đối Automatic ChatGPT inference và Golden End-to-End Test.

Sau đó hoàn thiện toàn bộ chức năng còn lại theo feature parity matrix.

Giữ nguyên mục tiêu cuối cùng:

**ChatGPT là bộ não. Claude Code là bộ thực thi. Golang là Gateway nhẹ, nhanh và ổn định.**

**Không manual handoff trong chế độ Automatic. Không paid API fallback. Không fake inference. Không fake PASS. Không tự ý cắt bỏ chức năng.**

Tiếp tục cho đến khi tất cả hạng mục có thể triển khai hợp lệ trong môi trường hiện tại đã được hoàn thành và kiểm chứng, đồng thời ghi rõ mọi blocker bên ngoài chưa thể giải quyết.

Bây giờ hãy đọc repository, kiểm tra trạng thái Git và bắt đầu Phase 1.

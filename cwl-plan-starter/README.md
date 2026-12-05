# Codex-Web-Lite — ChatGPT Plan integration starter

**Ngày:** 03/12/2026 · **Repo đích:** `laivannha0202/Codex-Web-Lite` · **Base được đối chiếu:** `14a9c3ccfc551dd57a7935493a898d53803ec3fc`.

Đây là gói source Go bổ sung, chưa merge vào repository, không phải bản release của CWL. Gói ưu tiên cơ chế Sign in with ChatGPT (SIWC) chính thức cho ứng dụng open source/local đủ điều kiện. Không tự động điều khiển trang chatgpt.com, không dùng cookie, không tái sử dụng auth.json của Codex, không gọi backend riêng và không thay đổi giới hạn gói. Chế độ Web handoff cũ vẫn được giữ nguyên.

## 1. Kiến trúc đề xuất

```
CWL Dashboard / CLI
  ├── Web Handoff (existing localapi; manual; retain)
  └── ChatGPT Plan (new)
       ├── Official OAuth + PKCE, validated account profile, token refresh
       ├── GET /v1/models (account-specific visible model list)
       ├── Native Codex app-server (stdio, HTTP/SSE Responses)
       │    ├── Native local shell and MCP tools + approvals
       │    └── Native child agents (Architect / Developer / Reviewer)
       └── Text smoke client (public Responses endpoint)

Existing independent CWL Secure MCP Tunnel + MCP server
  └── ChatGPT Web custom MCP connection, subject to workspace permissions
```

Điểm phân biệt: ChatGPT Plan tự động gọi Responses API bằng OAuth, không điều khiển giao diện ChatGPT Web. Không giả định model Web và model được cấp qua SIWC là giống nhau. Không chuyển sang API trả phí hoặc model khác khi lỗi quyền, quota hay kết nối. SIWC preview không hỗ trợ hosted MCP hay `multi_agent` trong body Responses; dùng native Codex child agents và local MCP thay thế. Secure MCP Tunnel vẫn là kết nối riêng cho host/workspace được phép.

## 2. Những file đã viết

| File | Chức năng |
|---|---|
| `internal/chatgptplan/auth.go` | host ID; PKCE/state/nonce; OAuth dynamic registration; đổi code; kiểm tra client ID và identity; refresh |
| `internal/chatgptplan/signin.go` | listener loopback, callback guard, user-initiated system-browser opener |
| `internal/chatgptplan/client.go` | kiểm tra scope và expiry; model discovery; Responses SSE; xử lý terminal event và lỗi; không tự fallback |
| `internal/chatgptplan/codex.go` | cấu hình chính thức app-server, child env allowlist, stdio bridge |
| `cmd/cwl-plan/main.go` | smoke CLI cho grant đã được xác thực |
| `*_test.go` | unit tests với httptest và dữ liệu mô phỏng |
| `examples/oidc_adapter.go.example` | mẫu adapter xác minh ID token bằng thư viện OIDC; không được compile trong bản offline |
| `examples/codex-agents.config.toml`, `examples/agents/` | mẫu cấu hình role native; cần xác minh với Codex đã pin |

## 3. Chạy thử gói độc lập

Dùng Go 1.23+ cho gói độc lập. Repo CWL gốc có go.mod yêu cầu Go 1.25 trở lên; giữ nguyên yêu cầu của repo khi tích hợp.

```sh
go test ./...
go test -race ./...
go vet ./...
go build -o cwl-plan ./cmd/cwl-plan
./cwl-plan --help
```

CLI hỗ trợ `models`, `infer MODEL` (prompt qua stdin) và `app-server ABSOLUTE_NATIVE_CODEX_PATH` (JSON-RPC stdio). Chỉ dùng với OAuth grant có thật do luồng SIWC chính thức cấp. `ACCESS_TOKEN`, `CWL_PLAN_SCOPES` (giá trị scope của token response) và `CWL_PLAN_EXPIRES_AT` (RFC3339) phải được truyền bởi runtime đã xác minh grant. Không lấy chúng từ browser session, không dán token lên chat, không đưa vào command line, logs hoặc Git. CLI chỉ phục vụ smoke test; production cần lấy grant từ vault.

## 4. Tích hợp vào repository hiện tại

1. Tạo nhánh riêng `feature/chatgpt-plan-provider` trên bản repo đầy đủ; kiểm tra git status. Chỉ chép `internal/chatgptplan`, `cmd/cwl-plan` và tài liệu cần thiết. Không chép go.mod của starter đè lên go.mod gốc. Không ghi đè AGENTS.md/config/auth hiện có.
2. Bổ sung quyết định kiến trúc vào `AGENTS.md`, `PROJECT_SPEC.md`: giữ MCP-only path độc lập, cho phép **riêng** provider SIWC chính thức có model endpoint và credential OAuth hợp lệ. Quy tắc cũ cấm consumer-Web automation giữ nguyên. Điều chỉnh dependency-boundary test để phân biệt 2 path; không xóa cổng bảo mật toàn bộ.
3. Hoàn thiện OIDC adapter: chọn và pin bản go-oidc/v3 tương thích, kiểm tra adapter mẫu; bắt buộc verify chữ ký JWKS, issuer, audience (issued client ID), expiry, nonce và subject. Gọi SignIn khi người dùng nhấn Continue with ChatGPT. Persist host ID trước lần đăng nhập đầu. Không dùng `dynamic_agent_client` làm client ID lưu lâu dài. Xử lý consent decline/identity-only và trường hợp exchange thất bại: giữ registration thích hợp để reauthorize theo docs. Gói này fail closed nếu plan scope không được cấp.
4. Dùng `internal/secret.Store.Set/Get/Delete` cho JSON record theo ID profile, nguyên tử; giữ `host ID` và mapping registration ổn định. Đồng bộ refresh qua một manager/lock xuyên process, ghi nguyên tử refresh token quay vòng trước khi sử dụng. DPAPI hiện tại trên Windows có thể tái sử dụng; Unix hiện chỉ bảo vệ bằng permission file, cần Secret Service/Keychain hoặc đánh giá rủi ro trước production. Implement remote revoke và clear local token khi logout theo docs. Không expose Profile/Grant tới dashboard. Chỉ trả metadata không bí mật (connected, scope granted, expiry, display name, active profile).
5. Tại `internal/app/backend.go` thêm backend ID riêng `chatgpt-plan`, không thay thế `chatgpt-web`. Không báo ready nếu chưa grant, catalog và native Codex đủ điều kiện. Tại `internal/app/provider.go`/`internal/dashboard/provider_api.go`, tách model discovery khỏi `localapi.WebCatalog()`. Không đổi slug Web cũ hoặc ép model Web thành alias API. UI hiển thị Using ChatGPT plan, Manage usage, quyền model và nguyên nhân lỗi. Account switch phải invalidate model cache.
6. Gắn `chatgptplan.Command` vào `internal/integration`: lấy binary native qua `integration.Discover`, từ chối shim; chạy app-server bằng stdio trên provider `openai_chatgpt_plan`. Implement JSON-RPC client: initialize/initialized, thread/start(model đã verify), turn/start, item/agentMessage/delta, item/completed, turn/completed; chỉ completed mới PASS. Match threadId/turnId/itemId. Hỗ trợ approvals (hiển thị/accept/deny), cancel, thread/resume, token refresh/restart theo hướng dẫn chính thức. Không truyền token trong argv hoặc log. Kiểm thử loại bỏ token khỏi env của shell; sandbox chống đọc vùng vault phải được kiểm chứng thật trước autonomous mode.
7. Full Harness: sử dụng native Codex shell, MCP local, worktree, approval; không dùng hosted MCP trong Responses plan route vì preview không hỗ trợ. Thêm `cwl mcp --root <approved workspace>` bằng stdio như một local MCP nếu cần. Phân quyền read-only/manual/autonomous vẫn do sandbox/approval kiểm soát. Kiểm tra E2E đọc file, sửa file, chạy test, từ chối thao tác ngoài root.
8. Subagents: sử dụng native Codex child agents; xem mẫu `examples/`. Dùng model/effort thực tế được grant cho từng role, không tự hardcode Pro; tránh agent sửa cùng file. Kiểm tra phân lập context, concurrency, cancel, lỗi token/usage và permissions. Không truyền `multi_agent` vào Responses SIWC preview.
9. Secure MCP Tunnel: tiếp tục dùng `internal/tunnel` và client chính thức; runtime API key tunnel là credential riêng, không phải API key inference. Tạo/bind tunnel trong Platform org đúng workspace, quyền Tunnels Read + Use, lưu runtime key vào vault hiện tại. Test `doctor`, liveness, readiness và control-plane poll; không đánh dấu ready chỉ vì HTTP health 200. Cấu hình custom MCP server trong ChatGPT với xác thực được hỗ trợ, kiểm tra `task_context`/`task_deliver` thực tế trong Web handoff. Không cấu hình quyền vô hạn.
10. CI: kiểm tra workflow thất bại trên cả ba hệ điều hành tại commit base; lấy log trực tiếp với quyền chủ repo. Chạy toàn bộ test của repo, vet/race/fuzz/cross-build. Đừng xóa test hoặc đánh dấu PASS để che lỗi; publish release sau khi live test và security gate đạt.

## 5. Ma trận nghiệm thu (không phải báo cáo đã hoàn thành)

| # | Yêu cầu | Hiện có trong gói | Chưa nghiệm thu |
|---|---|---|---|
| 1 | Nguồn suy luận từ gói ChatGPT | OAuth helpers, scope gate, Responses client | OIDC adapter/vault/real OAuth consent/live plan entitlement; không phải Web UI automation |
| 2 | Chọn model trực tiếp | Models lấy catalog và filter visible, không hardcode; test local | UI native picker, real account, model inference gate |
| 3 | Tự động gửi prompt | Responses text request, app-server config; unit test | Native dashboard/thread integration, live inference |
| 4 | Tự động nhận phản hồi | SSE delta/terminal parser; unit test | Native app-server event UI, real streaming/cancel/long-context |
| 5 | Full Harness | app-server process bridge; existing CWL local tools | RPC approvals, local MCP, live sandbox & E2E |
| 6 | Subagent chuyên biệt | Example config | Validate real version, concurrent child-agent run and model rights |
| 7 | Secure MCP Tunnel | Reuse existing implementation (no changes in add-on) | Real tunnel key, workspace permission, real ChatGPT tool call |

Mọi kết quả unit test chỉ dùng local mock, không chứng minh real ChatGPT. Không có repo write access, không có Codex executable, không có OAuth account hoặc tunnel credentials ở môi trường này. Không sửa repo gốc, không chạy CI của repo gốc. Không triển khai browser automation hoặc bypass quota. Gói này chưa đủ điều kiện production.

## 6. Nguồn chính thức

- https://developers.openai.com/siwc/quickstart
- https://developers.openai.com/siwc/token-sharing-open-source/sign-in
- https://developers.openai.com/siwc/token-sharing-open-source/profiles-and-sessions
- https://developers.openai.com/siwc/token-sharing-open-source/models-and-inference
- https://developers.openai.com/siwc/token-sharing-open-source/codex-app-server
- https://developers.openai.com/siwc/token-sharing-open-source/preview-limitations
- https://developers.openai.com/siwc/token-sharing-open-source/errors-and-recovery
- https://developers.openai.com/api/docs/guides/secure-mcp-tunnels
- https://github.com/openai/codex
- https://github.com/openai/tunnel-client
- https://openai.com/policies/terms-of-use/

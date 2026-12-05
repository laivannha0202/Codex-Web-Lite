# Ranh giới bảo mật Gateway V3

| Ranh giới | Kiểm soát |
|---|---|
| Browser → Gateway | Loopback số và listener riêng. Launcher xác minh instance bằng thử thách HMAC, ký vé cho đúng Host với thời hạn một phút. Gateway đánh dấu vé đã dùng, đặt session HttpOnly/SameSite Strict và chuyển hướng về URL Dashboard. HTTP loại bỏ referrer và tắt cache. POST quản trị vẫn kiểm tra Origin và session. |
| Gateway → OAuth | Consent do người vận hành khởi tạo. PKCE S256, state một lần, callback loopback, OIDC xác minh chữ ký, issuer, audience, nonce và subject. Địa chỉ callback và token chỉ dùng trong luồng OAuth. |
| Grant → Responses | Scope direct bắt buộc, HTTPS tới endpoint chính thức, cấm redirect, giới hạn refresh pre-stream một lần. Khi hết quyền hoặc hạn mức cần điều tra account và xác minh lại. |
| Gateway → Claude Code | Client key `gw_` gắn account, chỉ lưu hash. Launcher đặt local bearer trong môi trường child, giữ cơ chế phê duyệt của Claude Code, sở hữu cây process bằng Windows Job Object. |
| Data at rest | ACL riêng cho khóa bootstrap của instance và current-user DPAPI cho OAuth record. Metadata gồm ID, model, trạng thái và thời gian. Cookie và nội dung yêu cầu/response không nằm trong metadata state. |
| MCP → workspace | Gateway read harness có credential riêng và capability gắn turn. Logic workspace chặn đường dẫn thoát root. Git truy vấn worktree đã chọn, tắt external diff/textconv, và từ chối khám phá repo cha. |
| Release artifact | Windows x64 build native, CGO tắt, kiểm tra SHA-256. Nguồn manifest cần được tin cậy độc lập. |

Gateway giữ quyền cấp cho account đã chọn. Người dùng có quyền quản trị Windows hoặc chạy mã trong cùng tài khoản Windows nằm trong ranh giới tin cậy hệ điều hành. Claude Code và native tools có quyền mà chính Claude Code cho phép. Một local bearer có thể xuất hiện trong môi trường của tool child Claude Code, vì vậy cấp key theo mục đích và thu hồi trong Web Admin khi không dùng. Các giới hạn live của provider và Claude Code nằm trong [ma trận tương thích](V3-FEATURE-PARITY.md).

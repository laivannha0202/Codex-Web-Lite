# Ranh giới bảo mật Gateway V3

| Ranh giới | Kiểm soát |
|---|---|
| Browser → Gateway | Loopback số với listener riêng. Host và Origin lấy từ địa chỉ bind thực tế. Launcher xác minh instance qua HMAC, ký vé có hạn một phút. Gateway đánh dấu vé đã dùng, đặt cookie HttpOnly/SameSite Strict và dùng 303 về Dashboard. Bootstrap dùng `no-referrer`. Dashboard đã xác thực dùng `same-origin`. POST quản trị yêu cầu phiên còn hạn, origin chuẩn và CSRF token theo phiên. Khi thiếu Origin hoặc nhận `null`, cần có `Sec-Fetch-Site: same-origin` cùng phiên và CSRF hợp lệ. |
| Gateway → OAuth | Consent do người vận hành khởi tạo. Listener callback loopback riêng chỉ nhận GET đúng Host và đường dẫn. State dùng một lần, PKCE S256 cho code exchange, OIDC xác minh chữ ký, issuer, audience, hết hạn, nonce và subject. Phản hồi callback dùng `no-referrer` và `no-store`. |
| Grant → Responses | Scope direct bắt buộc, HTTPS tới endpoint chính thức, cấm redirect, giới hạn refresh pre-stream một lần. Khi hết quyền hoặc hạn mức cần điều tra account và xác minh lại. |
| Gateway → Claude Code | Client key `gw_` gắn account, chỉ lưu hash. Launcher đặt local bearer trong môi trường child, giữ cơ chế phê duyệt của Claude Code, sở hữu cây process bằng Windows Job Object. |
| Data at rest | ACL riêng cho khóa bootstrap của instance và current-user DPAPI cho OAuth record. Metadata gồm ID, model, trạng thái và thời gian. Cookie và nội dung yêu cầu/response không nằm trong metadata state. |
| MCP → workspace | Gateway read harness có credential riêng và capability gắn turn. Logic workspace chặn đường dẫn thoát root. Git truy vấn worktree đã chọn, tắt external diff/textconv, và từ chối khám phá repo cha. |
| Release artifact | Windows x64 build native, CGO tắt, kiểm tra SHA-256. Nguồn manifest cần được tin cậy độc lập. |

Gateway giữ quyền cấp cho account đã chọn. Người dùng có quyền quản trị Windows hoặc chạy mã trong cùng tài khoản Windows nằm trong ranh giới tin cậy hệ điều hành. Claude Code và native tools có quyền mà chính Claude Code cho phép. Một local bearer có thể xuất hiện trong môi trường của tool child Claude Code, vì vậy cấp key theo mục đích và thu hồi trong Web Admin khi không dùng. Các giới hạn live của provider và Claude Code nằm trong [ma trận tương thích](V3-FEATURE-PARITY.md).

# Tiến độ Gateway V3 Windows x64

## P0 đăng nhập Dashboard · 2026-12-06

Đã tái hiện lỗi trên Edge và xác nhận form gửi `Origin: null` do Dashboard dùng `Referrer-Policy: no-referrer`. Dashboard có phiên xác thực nay dùng `same-origin` và gửi token CSRF theo phiên trên mọi POST quản trị. Vé bootstrap và callback OAuth giữ `no-referrer`. Gateway lấy Host và Origin từ listener đã bind, gồm `-listen 127.0.0.1:0`. Callback kiểm tra Host, GET và state một lần trước khi trao đổi code dùng PKCE và xác minh OIDC.

EXE mới đã thay bản cũ sau khi instance thoát có xác thực. Đã đo double-click, restart và đổi cổng trên Edge. Người vận hành hoàn thành consent và Gateway nhận callback, sau đó lỗi ở bước đổi mã lấy token. Lần chẩn đoán tiếp theo chỉ ghi HTTP status và mã lỗi OAuth đã lọc. Catalog và Golden còn chờ grant. [Bằng chứng P0](V3-ACCEPTANCE-REPORT.md#p0-dashboard-và-sign-in-with-chatgpt--2026-12-06).

Log live xác nhận `HTTP 400 · invalid_grant`. Gateway bổ sung một lượt cấp quyền mới bằng đúng issued client ID trong bộ nhớ, kèm state, nonce và PKCE mới. EXE đã build và khởi động lại. Fixture xác minh phục hồi và dừng sau lần từ chối thứ hai. Kết quả cấp quyền thực tế trên bản sửa đang chờ xác nhận.

## Hoàn thành trong lần triển khai này

- Xác minh remote baseline `5e75b595c95165369446b6d1e10822dd15277e94` và upstream v6.2.1. Áp dụng Windows-only vào [Master Prompt](V3-MASTER-WINDOWS.md) và ghi [đối chiếu source](V3-UPSTREAM-FULL-AUDIT.md).
- `internal/chatgptplan/responses.go` mở SSE với grant cố định theo account, `store:false`, `stream:true` và refresh pre-stream tối đa một lần. `internal/gateway/plan*.go` nối OAuth, account, model, tool schema và stream vào Gateway.
- `cmd/gpt-web-gateway` chạy Plan mặc định, mở Admin bằng trình duyệt mặc định, dùng ACL và DPAPI, hỗ trợ restart/exit/logon opt-in và launcher Claude native. Manual có cờ riêng.
- `internal/workspace` giữ Git scope tại root đã chọn và giữ khả năng dry-run patch ngoài Git. Sự cố phát hiện khi bộ test chạy từ thư mục con của repository.
- `scripts/release` tạo duy nhất EXE Gateway Windows x64 và manifest. `scripts/gateway-golden` tạo workspace lỗi và kiểm tra test gốc sau tác vụ.

## Bằng chứng và công việc còn mở

- EXE tự thiết lập phiên Dashboard bằng vé HMAC dùng một lần, giữ kiểm tra Host/Origin, CSRF và API key tách riêng. Đã xác minh cửa sổ Dashboard trong trình duyệt mặc định và mở lại cùng instance trên Windows. [Nghiệm thu bootstrap](V3-ACCEPTANCE-REPORT.md#dashboard-tự-mở-trên-windows).

Go format, mod tidy/verify, vet, unit, race, fuzz, EXE loopback smoke và regression CWL đã được chạy. Claude Code 2.1.336 đã đi hết một vòng Read song song, Bash fail, Write, Bash pass và MCP với provider fixture. Phiên Windows 11 24H2 dùng EXE thật xác nhận key gate, single-instance, restart và exit. [Chi tiết kiểm thử](V3-ACCEPTANCE-REPORT.md).

Lát cắt P0 còn chờ consent trên Gateway và lựa chọn model của người vận hành. Sau đó mới chạy Golden và các gate live tool permissions, replay, compaction, subagents và rate limits. Gateway-owned write/exec, tray, installer/update/rollback và benchmark dài còn ở backlog với trạng thái trong [ma trận V3](V3-FEATURE-PARITY.md).

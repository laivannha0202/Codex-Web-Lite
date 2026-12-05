# Tiến độ Gateway V3 Windows x64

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

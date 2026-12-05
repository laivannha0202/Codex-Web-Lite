# Chạy GPT Web Gateway V3 trên Windows x64

## Khởi động và cấp quyền

1. Chép `GPT-Web-Gateway.exe` vào một thư mục cố định. Kiểm tra SHA-256 theo manifest lấy từ cùng nguồn đã tin cậy. Double-click EXE để vào Dashboard. Gateway tự thiết lập phiên quản trị cục bộ. Dữ liệu mặc định nằm ở `%APPDATA%\GPT Web Gateway`.
2. Trong **Tài khoản ChatGPT**, chọn đăng nhập rồi xác nhận account, workspace và quyền dùng gói trên trang OpenAI. Tải catalog của account đó, chọn đúng model và bấm **Dùng gói ChatGPT để xác minh model**. Thao tác này gửi một yêu cầu suy luận ngắn. Kiểm tra trạng thái `VERIFIED` trong Web Admin.
3. Tạo API key của Gateway và giữ khóa cho lần cấu hình Claude Code. Key gắn với account đã xác minh. Các key tạo ở bản manual không cấp quyền inference cho tài khoản Plan.
4. Claude Code phải được cài riêng cho luồng coding. Chạy lệnh sau từ PowerShell hoặc Windows Terminal và thay đường dẫn cùng model theo cấu hình.

```powershell
$env:GATEWAY_CLIENT_KEY = Read-Host 'Nhập API key cục bộ của Gateway' -MaskInput
& .\GPT-Web-Gateway.exe -claude -workspace 'D:\Projects\MyWorkspace' -model 'MODEL_DA_CHON'
Remove-Item Env:GATEWAY_CLIENT_KEY -ErrorAction SilentlyContinue
```

Dùng `-claude-bin 'C:\Path\To\claude.exe'` khi native Claude chưa nằm trên PATH. Dùng `-resume SESSION_ID` để chuyển tiếp một session ID đã có cho Claude Code. Chọn workspace và làm theo phê duyệt của Claude Code. Review các cấu hình Claude/Gateway hiện hành của tổ chức trước khi dùng client với dự án. [Kết nối Gateway Claude Code](https://code.claude.com/docs/en/llm-gateway).

## Vòng đời Windows

- **Khởi động lại** và **Thoát Gateway** nằm trong Web Admin. Chạy lại EXE để mở Dashboard của instance đang chạy. Nếu trang Dashboard đã hết phiên, mở lại EXE để thiết lập phiên mới. Khi nâng cấp, thoát phiên Gateway cũ trước khi thay EXE.
- Bật logon start sau khi đã chạy lần đầu. `-autostart enable`, `-autostart status` và `-autostart disable` thao tác trên một giá trị HKCU. Logon start dùng tuyến Plan. Mở EXE thủ công để quay lại Web Admin.
- `-data-dir` chọn vùng dữ liệu riêng. `-listen` nhận địa chỉ loopback số, mặc định `127.0.0.1:8787`. Dùng `-listen 127.0.0.1:0` để Windows cấp cổng khi khởi động. Khi Gateway đổi cổng, Dashboard tự mở ở địa chỉ mới. Truyền cùng `-data-dir` cho launcher Claude khi dùng một instance riêng.
- Khi điều tra lỗi Dashboard, chạy EXE với `-diagnostics` để ghi các quyết định Host, Origin, phiên và CSRF vào stderr dưới dạng đã lọc. Log không chứa cookie, vé bootstrap, token CSRF, OAuth URL, nội dung form hoặc giá trị referrer.
- `-provider manual` chọn handoff. Cờ `-read-harness` chỉ dùng được cùng manual và một `GATEWAY_MCP_TOKEN` riêng. MCP client cần đúng Bearer và capability theo task.
- Để gỡ bản portable, thoát Gateway, tắt autostart, thu hồi account từ Web Admin nếu cần, rồi xóa bản EXE. Windows DPAPI gắn dữ liệu credential với người dùng và máy. Giữ thư mục dữ liệu khi muốn dùng lại cấu hình.

## Build và chạy Golden

```powershell
go run ./scripts/release -gateway-only
go run ./scripts/gateway-golden -dir 'D:\Scratch\GatewayGoldenRun'
```

Lệnh thứ hai cần đường dẫn tuyệt đối chưa tồn tại, có thư mục cha sẵn và Git/Go trên PATH. Nó tạo project nhiều file và xác nhận hai test lỗi. Dùng EXE thật và cửa sổ Claude Code chạy trong workspace đó với model đã cấp quyền. Giao câu lệnh được in khi tạo workspace. Khi Claude hoàn thành, dùng `go run ./scripts/gateway-golden -verify -dir 'D:\Scratch\GatewayGoldenRun'` và kiểm tra diff.

Ghi model slug, phiên bản Claude, loại provider, request metadata, kết quả test trước/sau, native tool và approval. Ghi kết quả fixture riêng. Xem [Acceptance](V3-ACCEPTANCE-REPORT.md).

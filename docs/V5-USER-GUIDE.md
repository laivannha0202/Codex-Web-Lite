# Hướng dẫn GPT Web Gateway V6 cho Windows x64

Mở `dist\gateway\GPT-Web-Gateway.exe`. Dashboard mở trên loopback bằng phiên do launcher cấp. Chọn **Mở ChatGPT Web trong hồ sơ riêng** để mở Edge với profile Gateway. Đăng nhập và đăng xuất trong menu tài khoản của ChatGPT. Endpoint suy luận mặc định báo `AUTOMATIC_WEB_BACKEND_BLOCKED`. [Đăng nhập](V5-LOGIN.md).

Để dùng luồng manual với Claude Code, tắt instance V6 đang chạy qua **Thoát Gateway**, rồi chạy EXE với `-provider manual`. Tạo key ở Dashboard, đặt `GATEWAY_CLIENT_KEY` trong terminal và gọi launcher với `-claude`, `-workspace` và `-model chatgpt-web-manual`. Launcher tìm native `claude.exe` hoặc nhận đường dẫn `-claude-bin`. `-resume` chuyển ID phiên do Claude Code lưu. Launcher chặn `Bash`, `PowerShell` và `Monitor` vì Claude Code bản Windows native không có sandbox cho các tool chạy lệnh này. Prompt và kết quả được chuyển qua mục **Yêu cầu đang chờ**. [Hướng dẫn manual và API](GPT-WEB-GATEWAY.md) · [Sandbox của Claude Code](https://code.claude.com/docs/en/sandboxing).

Để thử workspace harness, cấp `GATEWAY_MCP_TOKEN` trong môi trường tiến trình, rồi chạy `-provider manual -workspace-harness <workspace>`. MCP client dùng `/mcp` với bearer riêng. Nếu cần ghi, thêm `-harness-write`. Mở **MCP → Phê duyệt thay đổi workspace** trên Dashboard để quyết định từng lần. Cần đưa prompt của đúng lượt vào cuộc trò chuyện, sau đó `task_deliver` đưa text về request đang đợi.

Với nhiều workspace, thêm `-harness-root 'tools=D:\src\tools'`. Trong **API Keys**, chọn `tools` khi cấp khóa cho client dùng thư mục đó. Các root thêm mặc định chỉ đọc. `-harness-write-root tools` cho phép yêu cầu ghi vào `tools` qua Dashboard, còn `-harness-write` chỉ áp dụng cho workspace `default`. `create_file` từ chối tệp đã tồn tại. Khóa đã lưu chỉ dùng được với thư mục đã chọn khi cấp khóa. Khóa không có scope từ phiên bản trước dùng workspace `default`.

Trong **MCP**, đặt tên cho từng server và nhập URL dạng `http://127.0.0.1:8765/mcp`. Chọn **Kiểm tra công cụ** để xem catalog và schema. Endpoint cũ từ `-mcp-url` xuất hiện ở dòng `default`.

## Cài đặt và cập nhật offline

Bản phát hành có portable EXE và `SHA256SUMS`. Cài theo người dùng vào `%LOCALAPPDATA%\Programs\GPTWebGateway` bằng `-package install -package-sha256 <hash-tin-cậy>`. Để cập nhật, dừng Gateway đã cài rồi dùng EXE portable với `-package update -package-file <exe-mới> -package-sha256 <hash-mới>`. Lấy hash từ bản bàn giao đã xác minh.

`-package status` liệt kê SHA của bản đang cài và các bản lưu. Khôi phục bằng `-package rollback -package-sha256 <hash-bản-cũ>`. `-package uninstall` gỡ executable đang hoạt động; dữ liệu Gateway, hồ sơ Edge và bản sao rollback được giữ. Tự build bằng `go run ./scripts/release -gateway-only` với Go 1.27.4 trên Windows x64.

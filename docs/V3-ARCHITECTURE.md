# Kiến trúc Gateway V3 trên Windows

Claude Code gửi Anthropic Messages qua HTTP loopback. Gateway xác thực client key, kiểm tra schema và ràng buộc key với tài khoản đã chọn. Adapter chuyển tool schema của Claude Code thành namespace `claude_code` và gửi lịch sử yêu cầu qua Responses SSE. Scope SIWC và đích HTTPS cố định được xử lý trong `internal/chatgptplan`.

```mermaid
sequenceDiagram
    participant C as Claude Code
    participant G as GPT Web Gateway
    participant P as ChatGPT Plan Responses
    C->>G: Messages và tool schemas
    G->>P: Responses với grant của account đã chọn
    P-->>G: SSE text và function calls
    G-->>C: Messages SSE và tool_use
    C->>C: Áp dụng approval và chạy native tool hoặc MCP
    C->>G: Messages và tool_result
    G->>P: Responses với function_call_output
    P-->>C: Phản hồi qua Gateway
```

Mỗi lượt dùng context của request và một slot giới hạn. Thay account hoặc model hủy route cũ. Kết nối provider được mở trước khi gửi SSE xuống client để phản ánh lỗi admission bằng HTTP. Text flush theo delta. Tool JSON được phát khi hoàn tất item. Tool result giữ nguyên call ID. Gateway yêu cầu terminal event hợp lệ và chỉ ghi metadata thời gian, model và trạng thái. Claude Code quản lý transcript, tool execution và resume.

Launcher đọc thông tin instance được bảo vệ bằng ACL, xác minh listener qua HMAC rồi mở Dashboard bằng vé ngắn hạn dùng một lần. Gateway đổi vé lấy phiên HttpOnly, chuyển về URL sạch và kiểm tra Origin cho POST. Đăng nhập SIWC mở trình duyệt mặc định sau thao tác của operator. Grant nằm trong cây dữ liệu DPAPI riêng của Gateway. Receipt xác minh chỉ chứa định danh account, client, subject và model. Khi restart, Gateway kiểm tra lại binding và catalog bằng grant hợp lệ. Danh sách model quyết định liệu tuyến có phục hồi được.

Chế độ `-provider manual` dùng cùng listener và bộ adapter cục bộ, với queue thao tác bằng Web Admin. Đường dẫn MCP độc lập của CWL vẫn theo ranh giới trong `TestToolServerCannotReachTheModelProvider`.

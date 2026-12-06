# Kiến trúc Gateway V6

```mermaid
flowchart LR
    Launcher[EXE Windows x64] --> Gateway[Gateway Go loopback]
    Gateway --> Dashboard[Dashboard cục bộ]
    Dashboard -->|Người dùng bấm mở| Browser[ChatGPT Web trong hồ sơ Edge riêng]
    Claude[Claude Code native] <-->|Anthropic Messages| Gateway
    Gateway --> Web[Web tự động · BLOCKED]
    Gateway --> Manual[Manual · chọn khi chạy]
    Gateway --> Plan[SIWC · chọn khi chạy]
    Manual <-->|MCP theo lượt| Tools[Workspace harness]
    Dashboard -->|Phê duyệt từng lần| Tools
```

`cmd/gpt-web-gateway` quản lý listener và vòng đời tiến trình. `internal/gateway` phục vụ Admin, auth key, model catalog, Messages, kết quả JSON và SSE. Provider Web mặc định có catalog rỗng. `/health` xác nhận Gateway đang chạy. `/ready` và các endpoint sinh nội dung trả 503 khi tuyến Web thiếu tích hợp đã cấp quyền.

Manual gửi prompt qua người vận hành. Claude Code native giữ phiên, resume và các công cụ client được phép. Gateway nhận nhãn class/compaction theo hợp đồng Messages và hiển thị nhãn hữu hạn trong lịch sử. Trong chế độ workspace harness, mỗi prompt mang capability của lượt và kết quả cuối đi qua `task_deliver`. `internal/mcpserver`, `internal/workspace` và `internal/approval` thực thi chính sách file và phê duyệt cục bộ. Gateway cấp quyền đọc hoặc đọc/ghi theo cấu hình khởi động. Launcher Windows từ chối native shell tools khi chưa có boundary cho lệnh.

Workspace Harness giữ một handle `os.Root` cho mỗi root đã được chấp nhận khi khởi động. Key của client chỉ tới root đã chọn khi cấp khóa. Từng task giữ root từ request đã xác thực; công cụ mượn handle theo capability của task. Các tool ghi yêu cầu quyết định trên Dashboard và đăng ký claim trước khi chờ phê duyệt để loại bỏ yêu cầu lặp.

`-provider plan` giữ adapter SIWC riêng với DPAPI và chọn model rõ ràng. `cwl` và các đường MCP, provider, plan của nó là các entry point riêng đã có từ trước.

MCP Inventory trong Dashboard lưu tối đa tám endpoint HTTP loopback. Mỗi lần kiểm tra mở phiên MCP có deadline để đọc catalog và schema, rồi đóng phiên. Cấu hình endpoint chỉ phục vụ discovery cục bộ của Gateway. Claude Code cấu hình MCP riêng khi thực thi native tools.

# Đăng nhập ChatGPT Web

Double-click `GPT-Web-Gateway.exe` để launcher mở Dashboard cục bộ. Chọn **Mở ChatGPT Web trong hồ sơ riêng** để mở `https://chatgpt.com/` trong Edge. Gateway cấp thư mục `edge-web-profile` trong thư mục dữ liệu được bảo vệ bằng ACL Windows. Mọi lần mở lại đều dùng cùng thư mục. Edge giữ phiên khi ChatGPT và chính sách Edge cho phép. Nếu chính sách Edge `UserDataDir` có thể ghi đè profile hoặc Edge trong Program Files không khả dụng, Dashboard báo lỗi mở hồ sơ. [Microsoft Edge UserDataDir](https://learn.microsoft.com/en-us/deployedge/microsoft-edge-policies/userdatadir).

Đăng nhập, đổi tài khoản và chọn **Đăng xuất** trong menu tài khoản của ChatGPT. Để thu hồi các phiên khác, vào **Settings → Security and login → Active sessions** nếu tài khoản có mục này. Đóng cửa sổ Edge hoặc kết thúc phiên Dashboard vẫn giữ hồ sơ browser cho lần mở sau. EXE đã khởi tạo và mở lại hồ sơ riêng trên Edge 158.0.4370.45. Đăng nhập, duy trì phiên đã xác thực và đăng xuất bằng tài khoản thật còn `NOT-TESTED`. [Quản lý phiên ChatGPT](https://help.openai.com/en/articles/20001257-managing-active-sessions-in-chatgpt).

Quyền Admin đến từ vé một lần của launcher. API key cấp trên Dashboard xác thực ứng dụng cục bộ. Quyền suy luận tự động có trạng thái `AUTOMATIC_WEB_BACKEND_BLOCKED`. Dashboard không đọc danh tính hoặc trạng thái phiên Web từ browser.

Người dùng chọn `-provider plan` nếu muốn chủ động mở đường cấp quyền SIWC. Dashboard tuyến đó dùng nhãn **Cấp quyền ChatGPT Plan (SIWC)**. Kiểm tra login Web cần người vận hành tự đăng nhập trong trình duyệt được hỗ trợ. [Hướng dẫn sử dụng](V5-USER-GUIDE.md).

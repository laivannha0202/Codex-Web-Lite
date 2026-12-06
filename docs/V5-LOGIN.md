# Đăng nhập ChatGPT Web

Double-click `GPT-Web-Gateway.exe` để launcher mở Dashboard cục bộ. Chọn **Mở ChatGPT Web trong hồ sơ riêng** để mở `https://chatgpt.com/` trong Edge. Gateway cấp thư mục `edge-web-profile` trong thư mục dữ liệu được bảo vệ bằng ACL Windows. Mọi lần mở lại đều dùng cùng thư mục. Edge giữ phiên khi ChatGPT và chính sách Edge cho phép. Nếu chính sách Edge `UserDataDir` có thể ghi đè profile hoặc Edge trong Program Files không khả dụng, Dashboard báo lỗi mở hồ sơ. [Microsoft Edge UserDataDir](https://learn.microsoft.com/en-us/deployedge/microsoft-edge-policies/userdatadir).

Đăng nhập, đổi tài khoản và chọn **Đăng xuất** trong menu tài khoản của ChatGPT. Để thu hồi các phiên khác, vào **Settings → Security and login → Active sessions** nếu tài khoản có mục này. EXE đã mở lại hồ sơ riêng trên Edge 158.0.4370.45. Người vận hành xác nhận đăng nhập, mở một cuộc trò chuyện thường và giữ phiên sau cả khởi động lại Gateway lẫn thoát hẳn rồi chạy lại EXE. Trong lượt thoát hẳn EXE, Edge vẫn mở. Đăng xuất và đăng nhập lại chưa nghiệm thu theo yêu cầu giữ phiên. [Quản lý phiên ChatGPT](https://help.openai.com/en/articles/20001257-managing-active-sessions-in-chatgpt).

Quyền Admin đến từ vé một lần của launcher. API key cấp trên Dashboard xác thực ứng dụng cục bộ. Quyền suy luận tự động có trạng thái `AUTOMATIC_WEB_BACKEND_BLOCKED`. Dashboard không đọc danh tính hoặc trạng thái phiên Web từ browser.

Người dùng chọn `-provider plan` nếu muốn chủ động mở đường cấp quyền SIWC. Dashboard tuyến đó dùng nhãn **Cấp quyền ChatGPT Plan (SIWC)**. Kiểm tra login Web cần người vận hành tự đăng nhập trong trình duyệt được hỗ trợ. [Hướng dẫn sử dụng](V5-USER-GUIDE.md).

## Đối chiếu v6.2.1 và nghiệm thu thật

Upstream giao việc đăng nhập cho browser helper và kiểm tra trạng thái Web để cập nhật trạng thái phiên. Gateway giữ trải nghiệm đăng nhập trong Edge với profile dành riêng cho cùng thư mục dữ liệu. Trạng thái phiên thật do người vận hành xác nhận trong ChatGPT. [Upstream `browser-login.ts`](https://github.com/miuuyy/codex-chatgpt-web/blob/7e18e5217b468393b84dbd648fb26def90f468f1/src/browser-login.ts) · [Đối chiếu nguồn](V5-UPSTREAM-AUDIT.md).

1. Mở ChatGPT từ Dashboard của Gateway và tự đăng nhập. Xác nhận giao diện tài khoản đã được xác thực.
2. Đóng toàn bộ cửa sổ Edge của hồ sơ này và chọn **Khởi động lại** trong Dashboard. Từ Dashboard mới, mở lại hồ sơ Edge và xác nhận còn phiên mà không phải đăng nhập lại.
3. Chọn **Đăng xuất** trong ChatGPT, đóng rồi mở lại hồ sơ để xác nhận vẫn ở trạng thái đã đăng xuất. Sau đó đăng nhập lại và xác nhận tài khoản dùng được.
4. Ghi kết quả từng bước bằng trạng thái. `GET /ready` kiểm tra riêng quyền inference và vẫn trả `AUTOMATIC_WEB_BACKEND_BLOCKED` khi chưa có grant tích hợp Web.

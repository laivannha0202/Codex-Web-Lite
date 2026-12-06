# Hướng dẫn GPT Web Gateway V6 cho Windows x64

Mở `dist\gateway\GPT-Web-Gateway.exe`. Dashboard mở trên loopback bằng phiên do launcher cấp. Chọn **Mở ChatGPT Web trong hồ sơ riêng** để mở Edge với profile Gateway. Đăng nhập và đăng xuất trong menu tài khoản của ChatGPT. Endpoint suy luận mặc định báo `AUTOMATIC_WEB_BACKEND_BLOCKED`. [Đăng nhập](V5-LOGIN.md).

Trên máy đã thiết lập shortcut **GPT Web Gateway - Codex Web Lite**, mở shortcut đó từ Desktop. Shortcut dùng lại thư mục dữ liệu Gateway và hồ sơ Edge đã có. Nếu Gateway đang chạy, shortcut mở lại Dashboard của chính phiên đó. Khi đã lưu Runtime API Key và bật khôi phục, Gateway tự thử kết nối tunnel khi khởi động.

Tại GitHub Actions, lấy artifact `gpt-web-gateway-<commit>` của lượt CI đã đạt hoặc tự build một lần bằng `go run ./scripts/release -gateway-only`. Sau đó mở EXE hoặc shortcut để sử dụng.

Để dùng luồng manual với Claude Code, tắt instance V6 đang chạy qua **Thoát Gateway**, rồi chạy EXE với `-provider manual`. Tạo key ở Dashboard, đặt `GATEWAY_CLIENT_KEY` trong terminal và gọi launcher với `-claude`, `-workspace` và `-model chatgpt-web-manual`. Launcher tìm native `claude.exe` hoặc nhận đường dẫn `-claude-bin`. `-resume` chuyển ID phiên do Claude Code lưu. Launcher chặn `Bash`, `PowerShell` và `Monitor` vì Claude Code bản Windows native không có sandbox cho các tool chạy lệnh này. Prompt và kết quả được chuyển qua mục **Yêu cầu đang chờ**. [Hướng dẫn manual và API](GPT-WEB-GATEWAY.md) · [Sandbox của Claude Code](https://code.claude.com/docs/en/sandboxing).

Để thử workspace harness, cấp `GATEWAY_MCP_TOKEN` trong môi trường tiến trình, rồi chạy `-provider manual -workspace-harness <workspace>`. MCP client dùng `/mcp` với bearer riêng. Nếu cần ghi, thêm `-harness-write`. Mở **MCP → Phê duyệt thao tác workspace** trên Dashboard để quyết định từng lần. Cần đưa prompt của đúng lượt vào cuộc trò chuyện, sau đó `task_deliver` đưa text về request đang đợi.

Với nhiều workspace, thêm `-harness-root 'tools=D:\src\tools'`. Trong **API Keys**, chọn `tools` khi cấp khóa cho client dùng thư mục đó. Các root thêm mặc định chỉ đọc. `-harness-write-root tools` cho phép yêu cầu ghi vào `tools` qua Dashboard, còn `-harness-write` chỉ áp dụng cho workspace `default`. `create_file` từ chối tệp đã tồn tại. Khóa đã lưu chỉ dùng được với thư mục đã chọn khi cấp khóa. Khóa không có scope từ phiên bản trước dùng workspace `default`.

## Chạy lệnh trong workspace Windows

Thêm `-harness-exec` để bật lệnh AppContainer của workspace `default`, hoặc `-harness-exec-root tools` cho root có tên `tools`. Mỗi lệnh cần turn hợp lệ và một quyết định **Cho phép lần này** trên Dashboard. `run_command` dùng Windows Command Prompt. Để bật `run_build` và `run_tests`, chỉ định `-harness-go-root <thư-mục-Go-tin-cậy>` trỏ đến bộ Go cài sẵn, chẳng hạn đường dẫn trả về từ `go env GOROOT`. Hai tool chạy `go build ./...` và `go test ./...` ngoại tuyến. Dự án có thể dùng dependency đã vendor trong workspace.

Gateway chạy một lệnh AppContainer tại một thời điểm, trên bản sao tạm tối đa 5.000 mục và 64 MiB. Nó loại các đường dẫn nhạy cảm đã biết và reparse point, không nhập file liên kết cứng. Các cập nhật của lệnh, artifact và cache ở trong bản sao và bị dọn sau lượt chạy. Dùng MCP `apply_patch`, `write_file` hoặc `create_file` cùng phê duyệt nếu cần sửa workspace gốc. Hạn lệnh mặc định là 110 giây và có thể đặt tối đa 115 giây, tính cả chuẩn bị bản sao. [Phạm vi cách ly Windows](V5-UPSTREAM-AUDIT.md#sandbox-cho-gateway-owned-commands).

Trong **MCP**, đặt tên cho từng server và nhập URL dạng `http://127.0.0.1:8765/mcp`. Chọn **Kiểm tra công cụ** để xem catalog và schema. Endpoint cũ từ `-mcp-url` xuất hiện ở dòng `default`.

## MCP & Secure Tunnel

1. Chọn **MCP & Secure Tunnel** trong Dashboard. Gateway kiểm tra SHA-256 của tunnel-client Windows x64 v0.0.22 đã cài. Dùng **Tải và xác minh tunnel-client** nếu chưa có. Gateway chỉ khởi chạy phiên bản có digest đã xác minh và kiểm tra các flag bằng CLI help của chính binary.
2. Điền **Tunnel ID**, **Plugin Name**, Platform Organization ID và tên workspace ChatGPT hiện có. Nhập **Runtime API Key** trực tiếp trong Dashboard. Windows DPAPI lưu key theo Tunnel ID và Platform Organization ID. Để trống ô key khi kết nối lại với cùng cấu hình. Có thể bật khôi phục kết nối khi mở Gateway. **Disconnect Harness** dừng runtime và tắt khôi phục tự động, đồng thời giữ key để dùng lại.
3. Chọn **Connect Harness**. Đợi các mục liveness, readiness, active polling và discovery loopback. HTTP 401/403 ở bước metadata yêu cầu kiểm tra key, tổ chức và quyền Tunnels Read + Use trong Platform. Nếu plugin không thấy tunnel, kiểm tra association của ChatGPT workspace. [Hướng dẫn OpenAI](https://developers.openai.com/api/docs/guides/secure-mcp-tunnels).
4. Chọn **Verify Runtime** và làm mới Dashboard để lấy prompt. Trong hồ sơ Edge đang đăng nhập, chọn đúng ChatGPT workspace và plugin hiện có. Kiểm tra **Connection: Tunnel**, đúng ID, **Authorization: None** và **Allow all** theo policy của workspace. Chỉ cân nhắc làm mới plugin khi phần tool đã lưu lệch tên hoặc trường trong **Tool Inventory**, hoặc ChatGPT báo lỗi discovery cụ thể. [Custom MCP servers trong ChatGPT](https://help.openai.com/en/articles/12584461-connecting-custom-mcp-servers-in-chatgpt).
5. Dán prompt thử vào ChatGPT. Khi ChatGPT trả dòng ngẫu nhiên từ `secure-tunnel-check.txt`, đối chiếu trong Dashboard và chọn **Đối chiếu lượt gọi ChatGPT**. Dùng cùng mã `turn` cho các công cụ còn lại. Chỉ đánh dấu công cụ đã thấy trả kết quả trong chính cuộc chat đó. Gateway kiểm tra cả receipt phía local của từng công cụ trước khi hiển thị `PASS-LIVE`.

Fixture luôn dùng thư mục riêng. Mã lượt hết hạn sau 30 phút và mất hiệu lực khi ngắt tunnel. Mọi lần ghi và chạy lệnh vẫn cần người vận hành chọn **Cho phép lần này** trong mục **MCP**. Bật build/test của fixture bằng `-tunnel-go-root <thư-mục-Go-tin-cậy>` khi chạy EXE. Đối với dự án thật, dùng `-provider manual -workspace-harness` và các cờ cho từng workspace như phần trên, rồi dán prompt của lượt manual vào plugin. Workspaces và quyền của lượt manual do Gateway lấy từ khóa client cục bộ.

Gateway xác minh Tunnels Read từ metadata OpenAI và Tunnels Use từ poll thành công. Thông tin cài đặt plugin, workspace association và quyền trong ChatGPT cần đối chiếu trong UI tương ứng. Đối với plugin đã cache catalog, một lần đọc thành công có thể xuất hiện trước khi có discovery mới. Tunnel chỉ cung cấp MCP, còn Automatic Web Inference và Golden Web Live tiếp tục có trạng thái riêng.

## Cài đặt và cập nhật offline

Bản phát hành có portable EXE và `SHA256SUMS`. Cài theo người dùng vào `%LOCALAPPDATA%\Programs\GPTWebGateway` bằng `-package install -package-sha256 <hash-tin-cậy>`. Để cập nhật, dừng Gateway đã cài rồi dùng EXE portable với `-package update -package-file <exe-mới> -package-sha256 <hash-mới>`. Lấy hash từ bản bàn giao đã xác minh.

`-package status` liệt kê SHA của bản đang cài và các bản lưu. Khôi phục bằng `-package rollback -package-sha256 <hash-bản-cũ>`. `-package uninstall` gỡ executable đang hoạt động; dữ liệu Gateway, hồ sơ Edge và bản sao rollback được giữ. Tự build bằng `go run ./scripts/release -gateway-only` với Go 1.27.4 trên Windows x64.

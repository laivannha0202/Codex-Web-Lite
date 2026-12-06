# Hướng dẫn GPT Web Gateway cho Windows x64

Mở `dist\gateway\GPT-Web-Gateway.exe`. Dashboard mở trên loopback bằng phiên do launcher cấp. Chọn **Mở ChatGPT Web trong hồ sơ riêng** để mở Edge với profile Gateway. Đăng nhập và đăng xuất trong menu tài khoản của ChatGPT. Endpoint suy luận mặc định báo `AUTOMATIC_WEB_BACKEND_BLOCKED`. [Đăng nhập](V5-LOGIN.md).

Trên máy đã thiết lập shortcut **GPT Web Gateway - Codex Web Lite**, mở shortcut đó từ Desktop. Shortcut dùng lại thư mục dữ liệu Gateway và hồ sơ Edge đã có. Nếu Gateway đang chạy, shortcut mở lại Dashboard của chính phiên đó. Khi đã lưu Runtime API Key và bật khôi phục, Gateway tự thử kết nối tunnel khi khởi động.

Tại GitHub Actions, lấy artifact `gpt-web-gateway-<commit>` của lượt CI đã đạt hoặc tự build một lần bằng `go run ./scripts/release -gateway-only`. Sau đó mở EXE hoặc shortcut để sử dụng.

## Di chuyển dữ liệu Gateway

Bản cài mới dùng `%LOCALAPPDATA%\GPT Web Gateway`. Nếu vị trí này chưa có dữ liệu Gateway và bản cũ lưu trong `%APPDATA%\GPT Web Gateway`, Gateway tiếp tục dùng dữ liệu cũ. Cờ `-data-dir` có ưu tiên cao nhất.

Nếu dữ liệu hiện nằm trong thư mục dự án, hãy kết thúc các lượt đang chạy, thoát Gateway và đóng cửa sổ Edge dành riêng cho Gateway. Dùng bản EXE mới để sao chép kho DPAPI, cấu hình tunnel, thiết lập, Recent Projects và hồ sơ Edge sang một thư mục đích mới bên ngoài dự án. Chạy lệnh bằng tài khoản Windows đã lưu kho DPAPI.

```powershell
.\dist\gateway\GPT-Web-Gateway.exe -migrate-data-from 'D:\duong-dan-du-lieu-cu' -data-dir "$env:LOCALAPPDATA\GPT Web Gateway"
```

Gateway xác minh nội dung bản sao và in vị trí bản backup riêng đã xác minh. Mở Gateway bằng vị trí mới, kiểm tra trạng thái tunnel, Recent Projects và phiên đăng nhập trong hồ sơ Edge. Sau đó cập nhật đường dẫn `-data-dir` của shortcut và chạy lại `-claude-launcher enable` với đường dẫn mới cùng các cờ cài đặt đang dùng. Chỉ dọn dữ liệu cũ khỏi dự án khi các kiểm tra đã đạt.

## Gõ `claude` trong terminal

Chạy lệnh sau từ thư mục repo để đăng ký launcher cho tài khoản Windows hiện tại.

```powershell
.\dist\gateway\GPT-Web-Gateway.exe -claude-launcher enable
```

Nếu shortcut Gateway có `-data-dir` riêng, dùng chính thư mục đó khi đăng ký để Gateway đọc cấu hình tunnel và kho DPAPI hiện có. Thêm `-claude-bin "C:\duong-dan\claude.exe"` nếu cần chọn đúng bản Claude Code chính thức đã cài. Nếu shortcut chỉ định bộ Go tin cậy bằng `-tunnel-go-root`, truyền lại cùng đường dẫn để giữ `run_build` và `run_tests`.

Khi nâng cấp từ Gateway cũ, đóng phiên Gateway cũ trong Dashboard sau khi kết thúc lượt đang chạy, rồi chạy lại `-claude-launcher enable`. Phạm vi dự án không được bao trùm thư mục dữ liệu Gateway hoặc executable Claude Code mà launcher sẽ chạy.

Sau khi cài launcher, thoát hẳn VS Code hoặc ứng dụng terminal rồi mở lại từ Start hoặc Explorer. VS Code dùng môi trường của tiến trình VS Code đầu tiên. Hãy tạo terminal mới nếu terminal được khôi phục còn giữ PATH cũ. Trong PowerShell, `Get-Command claude` cho biết lệnh sẽ chạy. Trong CMD, dùng `where claude` để xem thứ tự tìm kiếm. Hai lệnh cần phân giải đến `%LOCALAPPDATA%\Programs\GPTWebGatewayLauncher\claude.exe`. Lệnh `claude --version` in phiên bản Claude Code đã cài. `-claude-launcher status` cho biết vị trí launcher, trạng thái User PATH và lệnh mà tiến trình hiện tại tìm thấy. [Môi trường terminal của VS Code](https://code.visualstudio.com/docs/terminal/advanced).

Gõ `claude` để dùng đúng thư mục hiện tại trên ổ đĩa cục bộ. Thư mục con giữ phạm vi riêng và kế thừa giới hạn của workspace cha đã cấu hình. Git là tùy chọn. Nếu đang ở Desktop, thư mục người dùng hoặc vị trí không đủ điều kiện, Windows mở hộp chọn thư mục dự án. Dùng `claude -p "Yêu cầu thử"` để gửi một lượt từ dòng lệnh. Gateway tự khởi động khi cần, kết nối lại Secure MCP Tunnel bằng cấu hình đã lưu và kiểm tra MCP trước khi mở Claude Code. Khi kết nối chưa sẵn sàng, launcher báo lỗi và dừng. Xem [MCP & Secure Tunnel](#mcp--secure-tunnel) nếu cần kiểm tra kết nối.

Launcher dùng bản Claude Code đã cài, profile tạm và khóa loopback riêng cho phiên. Phiên Gateway không cần đăng nhập Claude hoặc dùng Anthropic API tính phí. Full Autonomous mặc định áp dụng cho đúng thư mục hiện tại và vẫn giữ các giới hạn chặt hơn đã lưu. Gateway xử lý các lệnh trong AppContainer. Cấu hình Claude Code cá nhân giữ nguyên.

Profile tạm vẫn có thể hiện màn hình chọn giao diện và xác nhận bạn tin cậy thư mục. Claude Code 2.1.337 có thể in `API Usage Billing` cạnh model `chatgpt-web-manual`. Đây là nhãn của CLI khi dùng chế độ API, còn endpoint và credential của phiên này chỉ dùng cho Gateway loopback.

Khi đã gửi một yêu cầu, mở **Web handoff thủ công** trong Dashboard, dán prompt vào cuộc trò chuyện ChatGPT có plugin, rồi đợi plugin gọi `task_deliver`. Secure Tunnel mang lời gọi MCP. Automatic Web vẫn báo `AUTOMATIC_WEB_BACKEND_BLOCKED`.

Dùng `-claude-launcher status` để kiểm tra cài đặt hoặc `-claude-launcher disable` để gỡ launcher khỏi PATH người dùng. Sau khi gỡ, mở lại ứng dụng terminal để lệnh `claude` quay về cách phân giải trước đó.

## Open Project

1. Bấm **Open Project** và chọn thư mục cục bộ trong hộp thoại Windows. Gateway dùng đúng thư mục đã chọn, kể cả thư mục trống hoặc không có Git. Có thể mở đồng thời tối đa tám dự án có phạm vi riêng. Trong **Recent Projects**, bấm **Launch Claude Code** để mở lại.
2. Gateway tìm Claude Code đã cài trên PATH và tại các vị trí cài native và WinGet, xác minh chữ ký Anthropic rồi chạy `claude --version`. Khi chưa có bản tương thích, có thể chủ động chạy `-install-claude` để tải bản stable Windows x64, kiểm SHA-256 theo manifest và cài vào `claude-bin` trong thư mục dữ liệu Gateway. Open Project không tự tải. [Cài đặt chính thức](https://code.claude.com/docs/en/setup#binary-integrity-and-code-signing).
3. Open Project mặc định dùng **Full Autonomous** trong thư mục bạn chọn, không cần vào **Diagnostics** hay bấm cấp quyền riêng. Policy Read Only hoặc Manual Approval đã lưu vẫn giới hạn phiên. Shell chạy trong Windows AppContainer và build/test chuyên dụng hiện chỉ hỗ trợ Go. Khoá loopback và cấu hình riêng của Claude Code hết hiệu lực khi dừng dự án. [Cấu hình client qua gateway](https://code.claude.com/docs/en/llm-gateway).
4. Gateway dùng lại tunnel, key DPAPI và plugin đã lưu. Khi trạng thái tunnel đạt liveness, readiness, active polling và MCP discovery, Gateway mở Claude Code trong terminal riêng. Xem **Diagnostics** khi cần kiểm tra kết nối, quản lý policy hoặc tạo fixture live.
5. Nhập yêu cầu trong terminal. Khi Gateway hiện yêu cầu trong **Web handoff thủ công**, gửi nguyên prompt vào chat có plugin. ChatGPT dùng `task_context` và gọi `task_deliver` để trả kết quả cho đúng phiên. Các quyền app của ChatGPT vẫn áp dụng. Suy luận Web tự động báo `AUTOMATIC_WEB_BACKEND_BLOCKED`.
6. **Stop All Tasks** đóng các phiên Claude Code do Gateway quản lý và hủy lượt đang chạy. **Recent Projects** giữ đường dẫn để mở lại. Các quyền workspace cũ và kiểm thử API key có thể quản lý trong Diagnostics.

Trong **Diagnostics**, dùng **Thêm menu Explorer** để đăng ký **Open with GPT Web Gateway** cho tài khoản Windows hiện tại. Chọn **Gỡ menu Explorer** khi cần. Trên Windows 11, menu này có thể nằm dưới **Show more options**. Có thể thả thư mục lên EXE hoặc shortcut trỏ thẳng đến EXE. Từ terminal dùng `GPT-Web-Gateway.exe -claude` để mở thư mục hiện tại hoặc `GPT-Web-Gateway.exe -project "D:\Projects\Project A"` để mở một thư mục cụ thể. Dùng cùng `-data-dir` với shortcut nếu shortcut đã chọn thư mục dữ liệu riêng.

### Execution Mode

| Chế độ | Quyền của Gateway |
|---|---|
| Read Only | Có quyền đọc, xem Git, kiểm tra patch và hoàn tất handoff. Từ chối ghi hoặc chạy lệnh dự án. |
| Manual Approval | Hoạt động đọc chạy trực tiếp. Khi ghi hoặc chạy lệnh, Dashboard hiển thị yêu cầu trong **Hoạt động**. |
| Full Autonomous — Trusted Workspace | Quyền đã cấp được áp dụng theo workspace và lượt. Shell, Go build và Go test chỉ chạy nếu AppContainer phù hợp được cấu hình. |

Trong ChatGPT, mở **Settings → Plugins** (hoặc **Apps**), chọn app đã kết nối, rồi mở **Permission** hoặc **Permissions**. Nếu tài khoản và app cung cấp **Allow all tools** hoặc **Allow all actions**, có thể chọn quyền này cho kết nối đã xem xét. Nếu có thẻ xác nhận **Always allow**, phạm vi cấp quyền phụ thuộc loại tài khoản, app và chính sách workspace. Xác nhận bắt buộc của ChatGPT vẫn áp dụng. Thẻ xuất hiện trong ChatGPT thuộc quyền app, còn hàng đợi trong **Hoạt động** thuộc Gateway. [Quyền app trong ChatGPT](https://help.openai.com/en/articles/20001495-managing-app-permissions-in-chatgpt) · [Custom MCP servers](https://help.openai.com/en/articles/12584461-connecting-custom-mcp-servers-in-chatgpt).

Luồng thủ công tương thích vẫn dùng `-provider manual`. Launcher `-claude` nhận workspace, model và `-resume`, đồng thời chặn `Bash`, `PowerShell` và `Monitor` khi không có sandbox native trên Windows. Gateway Web handoff thực hiện suy luận trong cuộc trò chuyện ChatGPT do bạn mở. [Hướng dẫn manual và API](GPT-WEB-GATEWAY.md) · [Sandbox của Claude Code](https://code.claude.com/docs/en/sandboxing).

Để cấu hình workspace harness qua dòng lệnh, cấp `GATEWAY_MCP_TOKEN` trong môi trường tiến trình, rồi chạy `-provider manual -workspace-harness <workspace>`. MCP client dùng `/mcp` với bearer riêng. Nếu cần ghi, thêm `-harness-write`. Các cờ khởi động đặt giới hạn tối đa cho quyền Dashboard chọn. Lượt đã lưu ở **Manual Approval** nhận quyết định từng lần trong mục **Hoạt động**.

Với nhiều workspace, thêm `-harness-root 'tools=D:\src\tools'`. Trong **API Keys**, chọn `tools` khi cấp khóa cho client dùng thư mục đó. Các root thêm mặc định chỉ đọc. `-harness-write-root tools` cho phép yêu cầu ghi vào `tools` qua Dashboard, còn `-harness-write` chỉ áp dụng cho workspace `default`. `create_file` từ chối tệp đã tồn tại. Khóa đã lưu chỉ dùng được với thư mục đã chọn khi cấp khóa. Khóa không có scope từ phiên bản trước dùng workspace `default`.

## Chạy lệnh trong workspace Windows

Thêm `-harness-exec` để bật lệnh AppContainer của workspace `default` do dòng lệnh cấu hình, hoặc `-harness-exec-root tools` cho root có tên `tools`. Workspace thêm qua Dashboard dùng runner AppContainer của Gateway. `run_command` dùng Windows Command Prompt. Để bật `run_build` và `run_tests`, shortcut hiện có dùng `-tunnel-go-root` trỏ đến bộ Go tin cậy cài sẵn. Với workspace cấu hình qua dòng lệnh dùng `-harness-go-root`. Hai tool chạy `go build ./...` và `go test ./...` ngoại tuyến. Dự án có thể dùng dependency đã vendor trong workspace.

Mỗi runner AppContainer chạy một lệnh tại một thời điểm trên bản sao tạm tối đa 5.000 mục và 64 MiB. Bản sao loại đường dẫn nhạy cảm đã biết và reparse point, đồng thời từ chối liên kết cứng. Job Object dọn cây tiến trình khi hủy hoặc hết hạn. Các cập nhật, artifact và cache trong bản sao bị dọn sau lệnh. Dùng `apply_patch`, `write_file` hoặc `create_file` để sửa workspace gốc theo policy của lượt. Hạn mặc định là 110 giây và tối đa 115 giây, tính cả chuẩn bị bản sao. [Phạm vi cách ly Windows](V5-UPSTREAM-AUDIT.md#sandbox-cho-gateway-owned-commands).

Trong **MCP**, đặt tên cho từng server và nhập URL dạng `http://127.0.0.1:8765/mcp`. Chọn **Kiểm tra công cụ** để xem catalog và schema. Endpoint cũ từ `-mcp-url` xuất hiện ở dòng `default`.

## MCP & Secure Tunnel

1. Chọn **MCP & Secure Tunnel** trong Dashboard. Gateway kiểm tra SHA-256 của tunnel-client Windows x64 v0.0.22 đã cài. Dùng **Tải và xác minh tunnel-client** nếu chưa có. Gateway chỉ khởi chạy phiên bản có digest đã xác minh và kiểm tra các flag bằng CLI help của chính binary.
2. Điền **Tunnel ID**, **Plugin Name**, Platform Organization ID và tên workspace ChatGPT hiện có. Nhập **Runtime API Key** trực tiếp trong Dashboard. Windows DPAPI lưu key theo Tunnel ID và Platform Organization ID. Để trống ô key khi kết nối lại với cùng cấu hình. Có thể bật khôi phục kết nối khi mở Gateway. **Disconnect Harness** dừng runtime và tắt khôi phục tự động, đồng thời giữ key để dùng lại.
3. Chọn **Connect Harness**. Đợi liveness, readiness, active polling và **MCP Health**. HTTP 401/403 ở bước metadata yêu cầu kiểm tra key, tổ chức và quyền Tunnels Read + Use trong Platform. Nếu plugin không thấy tunnel, kiểm tra association với đúng ChatGPT workspace. [Hướng dẫn OpenAI](https://developers.openai.com/api/docs/guides/secure-mcp-tunnels).
4. Trong hồ sơ Edge đang đăng nhập, mở đúng workspace và cấu hình của plugin **Codex Web Lite** hiện có. So **Connection = Tunnel**, **Tunnel ID** và **Authorization = None** với Dashboard. So tên, trường đầu vào và các action được bật với **Tool Inventory**. Chú ý `read_file` dùng `path` và `turn`, `write_file` dùng `path`, `content`, `turn` và hỗ trợ `create_only`, `apply_patch` dùng `patch`, `turn` và cần `apply: true` để ghi. Các lệnh nhận `turn` và `command`. Trường `turn` là bắt buộc khi gọi workspace tool dù schema chung có thể hiển thị là tùy chọn. Nếu catalog đã lưu bị lệch, dùng **Refresh** trên plugin hoặc nhờ người quản trị workspace làm mới và duyệt các action cần thử. Giữ chính sách xác nhận hiện có. [Custom MCP servers trong ChatGPT](https://help.openai.com/en/articles/12584461-connecting-custom-mcp-servers-in-chatgpt) · [Làm mới metadata](https://developers.openai.com/plugins/deploy/connect-chatgpt#refresh-metadata).
5. Để nghiệm thu ghi và lệnh không chờ Gateway, chọn **Full Autonomous — Trusted Workspace** cho fixture rồi chọn **Verify Runtime**. Mở lại phần **Live MCP Test** để lấy prompt vừa tạo. Mở chat mới, chọn `@Codex Web Lite` cho tin nhắn và dán prompt. Kiểm tra action `read_file` đã chạy và ChatGPT trả đúng một dòng từ `secure-tunnel-check.txt`. Đối chiếu dòng đó ở Dashboard và chọn **Đối chiếu lượt gọi ChatGPT**. Chờ `PASS-LIVE · read_file`.

Fixture dùng thư mục riêng. Verify Runtime giữ lượt còn hạn nếu chế độ chưa đổi. Sau 30 phút, chọn lại **Verify Runtime** để nhận prompt và workspace mới. Dashboard chỉ nhận xác nhận cho lượt hiện hành còn hạn. Nếu đã có `PASS-LIVE`, ghi kết quả trước khi tạo lượt mới. Ngắt tunnel thu hồi các mã của phiên thử. Chỉ gửi mã `turn` trong cuộc thử với plugin đã chọn.

| Mốc Dashboard | Bằng chứng |
|---|---|
| Secure Tunnel Connected | Liveness, readiness và active polling của `tunnel-client`. Tunnels Read được kiểm riêng qua metadata. |
| Plugin Discovery | Gateway trả catalog có công cụ qua `tools/list` trên tunnel. `server/discover` chỉ xác nhận capability giao thức. Sau khi Refresh, so thời điểm hiển thị với lượt vừa làm mới. Catalog đã cache có thể cho phép gọi tool trước khi có discovery mới. |
| MCP Full Harness Connected | Gateway trả đúng dòng thử thách fixture cho lượt `read_file` đi qua tunnel trong phiên kết nối hiện tại. |
| Live Tool Verified | Dashboard có kết quả `read_file` qua tunnel và dòng người vận hành đối chiếu từ ChatGPT Web khớp fixture. Mỗi tool tiếp theo có kết quả riêng. |

### Sau khi `read_file` đạt `PASS-LIVE`

Yêu cầu ChatGPT chạy chuỗi dưới đây với cùng `turn`. Ở chế độ Full Autonomous, các lời gọi đủ quyền không vào hàng đợi Dashboard. Chỉ đối chiếu từng receipt sau khi chuỗi hoàn tất và kiểm tra nội dung file thật cùng exit code. Có thể thêm `workspace_status`, `list_files`, `search_files` với `pattern=before` và `git_status` trước khi patch.

| Tool | Tham số và kết quả cần đối chiếu |
|---|---|
| `write_file` | `path=live-note.txt`, `content=mcp ok`, `create_only=true`. Kiểm tra kết quả ghi, rồi dùng `read_file` đọc lại nếu cần. |
| `create_file` | `path=live-create.txt`, `content=mcp created`. Đọc lại file. Lời gọi lặp phải bị từ chối. |
| `apply_patch` | `patch` là diff bên dưới và `apply=true`. Đọc lại `patch-target.txt`, kết quả phải là `after`. |
| `run_command` | `command=echo MCP fixture`. Chờ exit code 0 và dòng `MCP fixture`. |
| `run_build` | `command=go build ./...`. Chờ exit code 0. |
| `run_tests` | `command=go test ./...`. Chờ exit code 0 và trạng thái test `ok`. |

```diff
diff --git a/patch-target.txt b/patch-target.txt
--- a/patch-target.txt
+++ b/patch-target.txt
@@ -1 +1 @@
-before
+after
```

Sau khi nghiệm thu, dùng **Stop All Tasks** hoặc ngắt phiên thử. Với dự án thật, chọn thư mục bằng **Open Project**. Công cụ MCP chạy trong lượt handoff.

## Cài đặt và cập nhật offline

Bản phát hành có portable EXE và `SHA256SUMS`. Cài theo người dùng vào `%LOCALAPPDATA%\Programs\GPTWebGateway` bằng `-package install -package-sha256 <hash-tin-cậy>`. Để cập nhật, dừng Gateway đã cài rồi dùng EXE portable với `-package update -package-file <exe-mới> -package-sha256 <hash-mới>`. Lấy hash từ bản bàn giao đã xác minh.

`-package status` liệt kê SHA của bản đang cài và các bản lưu. Khôi phục bằng `-package rollback -package-sha256 <hash-bản-cũ>`. `-package uninstall` gỡ executable đang hoạt động; dữ liệu Gateway, hồ sơ Edge và bản sao rollback được giữ. Tự build bằng `go run ./scripts/release -gateway-only` với Go 1.27.4 trên Windows x64.

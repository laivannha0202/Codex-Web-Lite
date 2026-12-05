# GPT Web Gateway

[Đặc tả V2 và các gate nghiệm thu](GPT-WEB-GATEWAY-V2.md) mô tả giao thức,
provider, trạng thái lưu và kết quả Claude Code thật. Phần cấu hình dưới đây
áp dụng cho tuyến manual đã phát hành trong Gateway.

## Chạy trên Windows

Chạy `go run ./scripts/release -gateway-only` bằng Go 1.27.4 từ thư mục
gốc. Mở `dist/gateway/GPT-Web-Gateway-windows-amd64.exe` hoặc bản ARM64
tương ứng. Gateway dùng cổng loopback 8787, mở Web Admin và hiển thị mật
khẩu ngẫu nhiên cho lần chạy trong hộp thoại Windows. Dùng **Dừng Gateway**
trong Admin để kết thúc tiến trình.

Trong PowerShell, nhập một mật khẩu quản trị ngẫu nhiên ít nhất 24 byte.
Lệnh dưới đây chuyển mật khẩu qua môi trường tiến trình và xóa biến khi
gateway kết thúc. Cửa sổ terminal không in mật khẩu.

```powershell
$env:GATEWAY_ADMIN_PASSWORD = Read-Host 'Mật khẩu quản trị gateway' -MaskInput
try { .\dist\gateway\GPT-Web-Gateway-windows-amd64.exe -no-browser } finally {
  Remove-Item Env:GATEWAY_ADMIN_PASSWORD -ErrorAction SilentlyContinue
}
```

Mở `http://127.0.0.1:8787/` trong trình duyệt, đăng nhập và chọn **Tạo API
key**. Khóa đầy đủ xuất hiện một lần. Admin hiển thị Base URL
`http://127.0.0.1:8787` và Model Name `chatgpt-web-manual`. Với SDK OpenAI,
chọn `http://127.0.0.1:8787/v1` làm base URL.

Khi client gửi yêu cầu, làm mới mục **Yêu cầu đang chờ**, sao chép prompt
vào cuộc trò chuyện ChatGPT của bạn và dán mảng JSON trả về vào đúng yêu
cầu. Bạn có thể hủy từng yêu cầu. Một yêu cầu không được trả lời sẽ hết hạn.
Dừng Gateway trước khi gỡ bằng cách xóa binary. Giữ thư mục `GPT Web Gateway`
trong thư mục cấu hình người dùng để dùng lại khóa và lịch sử trạng thái.
API key được lưu dưới dạng hash. Phiên admin, prompt và câu trả lời tồn tại
trong bộ nhớ. `-data-dir` chọn thư mục riêng, `-listen` chọn địa chỉ loopback
số, `-timeout` đặt thời gian chờ và `-mcp-url` cấu hình khám phá MCP loopback.
Có thể lưu alias model và endpoint MCP trực tiếp trong Web Admin.

### Gateway Read Harness

Mặc định Claude Code giữ quyền thực thi toàn bộ native tools. Để thử Gateway
Read Harness, chạy Gateway với `-read-harness <thư-mục>` và cung cấp bearer
riêng `GATEWAY_MCP_TOKEN` qua môi trường tiến trình. Dùng đường dẫn workspace
tách khỏi thư mục dữ liệu Gateway. MCP client kết nối `/mcp` với bearer
đó. Khi admin chuyển prompt của một lượt cho đúng cuộc trò chuyện, prompt
có capability riêng để gọi `task_context`, `read_file` và `task_deliver`.
Gateway trả text vào yêu cầu ban đầu. Trong chế độ này Claude Code không
nhận tool calls và Gateway không cung cấp file writes hay shell.

### Kết nối Claude Code ở chế độ thử nghiệm

Trong một terminal khác, cấu hình biến môi trường cho phiên thử nghiệm.
Cấu hình này không sửa file cài đặt của Claude Code.

```powershell
$env:ANTHROPIC_BASE_URL = 'http://127.0.0.1:8787'
$env:ANTHROPIC_MODEL = 'chatgpt-web-manual'
$env:ANTHROPIC_AUTH_TOKEN = Read-Host 'API key của gateway' -MaskInput
$env:ANTHROPIC_CUSTOM_MODEL_OPTION = $env:ANTHROPIC_MODEL
$env:MAX_THINKING_TOKENS = '0'
$env:CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS = '1'
try { claude --model $env:ANTHROPIC_MODEL } finally {
  Remove-Item Env:ANTHROPIC_AUTH_TOKEN -ErrorAction SilentlyContinue
}
```

Anthropic mô tả cấu hình gateway nhưng loại trừ model ngoài Claude khỏi
phạm vi hỗ trợ. Model discovery trong Claude Code có bộ lọc định danh riêng.
Claude Code 2.1.336 đã hoàn thành bài sửa lỗi Go thông qua provider fixture.
Lệnh trên chọn tuyến manual để người vận hành tự chuyển câu trả lời.
[Tài liệu gateway của Claude Code](https://code.claude.com/docs/en/llm-gateway)
· [Giao thức gateway](https://code.claude.com/docs/en/llm-gateway-protocol).

## API

| Endpoint | Hành vi |
|---|---|
| `GET /health` | Trạng thái tiến trình, chế độ thủ công và `AUTOMATIC_WEB_BACKEND_BLOCKED`. |
| `GET /ready` | Sẵn sàng nhận handoff nếu có khóa và còn chỗ trong hàng đợi. |
| `GET /v1/models` | Một tuyến thủ công có nhãn rõ ràng. Dùng header `Anthropic-Version` để chọn định dạng Anthropic, hoặc bearer để gọi theo định dạng OpenAI. |
| `POST /v1/messages` | Text, system, lịch sử do client gửi lại, khai báo tool, tool choice, tool calls song song và tool result dạng text. JSON hoặc SSE. |
| `POST /v1/messages/count_tokens` | Ước lượng đầu vào với header `X-Gateway-Token-Usage: estimated`. |
| `POST /v1/chat/completions` | JSON hoặc SSE, lịch sử text và một kết quả. |
| `POST /v1/responses` | JSON hoặc SSE, input text hoặc mảng message có nội dung chuỗi, `instructions`, `store:false`. |

Client dùng `Authorization: Bearer <key>` hoặc `X-API-Key`. Mỗi request
API được cấp `Request-Id`. ID yêu cầu không chứa credential. `max_tokens`
và các giới hạn output được chuyển thành hướng dẫn cho handoff. Gateway
không đo hay thực thi chính xác giới hạn token. Header
`X-Gateway-Token-Usage: unavailable` chỉ rõ thiếu số liệu. Trường usage
bắt buộc của Anthropic dùng 0 làm giá trị giữ chỗ. Với SSE, gateway mở
stream và ping trong lúc đợi người vận hành. Các content delta bắt đầu
khi người vận hành gửi kết quả.

Tuyến OpenAI hỗ trợ text. Cả ba tuyến từ chối trường
ngoài schema của phần đã triển khai. Hình ảnh, thinking, structured output,
API continuation và context compaction chưa có hỗ trợ trong gateway này.
`chatgpt-web-manual` là định danh tuyến cục bộ. Danh sách không xác nhận
model, gói hay quyền của tài khoản ChatGPT.

## Kiến trúc và ranh giới

`cmd/gpt-web-gateway` chỉ kết nối `internal/gateway` và listener loopback
độc quyền của repo. Admin và client dùng quyền độc lập. Cookie admin
HttpOnly, SameSite Strict, giới hạn 8 giờ và bị thu hồi khi đăng xuất.
Gateway đối chiếu chính xác Host và Origin, giới hạn body 1 MiB và giữ
tối đa 8 tác vụ cùng lúc. Phần bí mật của API key chỉ hiện tại lúc cấp.
Gateway ghi hash của khóa vào thư mục cấu hình riêng. Web Admin dành cho máy cá nhân
đáng tin cậy và trình duyệt giữ cookie localhost theo hostname.

Gateway trả tool calls và nhận tool results theo giao thức Anthropic.
Việc thực thi file, shell, MCP, sandbox và phê duyệt thuộc client. MCP
Manager của Gateway dùng SDK chung để khám phá catalog khi admin yêu cầu.
[Ranh giới bảo mật của CWL](SECURITY.md).

Trong bản thử nghiệm, người vận hành chọn cuộc trò chuyện và model ngay
trong ChatGPT. Gateway không giữ grant hay gọi inference. Luồng SIWC của
`cwl plan` là một sản phẩm cùng repo với nghiệm thu riêng. Tài liệu
SIWC xác nhận giao thức HTTP có giới hạn riêng và không tự suy ra parity
với Messages API. [Giới hạn SIWC Preview](https://developers.openai.com/siwc/token-sharing-open-source/preview-limitations).

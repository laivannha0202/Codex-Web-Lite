# GPT Web Gateway

## Chạy trên Windows

Binary thử nghiệm `dist/GPT-Web-Gateway.exe` phục vụ Web Admin và API từ
cùng một tiến trình. Build lại từ thư mục gốc bằng
`go build -trimpath -o dist/GPT-Web-Gateway.exe ./cmd/gpt-web-gateway`.
Go 1.27.4 là toolchain đã dùng để kiểm chứng.

Trong PowerShell, nhập một mật khẩu quản trị ngẫu nhiên ít nhất 24 byte.
Lệnh dưới đây chuyển mật khẩu qua môi trường tiến trình và xóa biến khi
gateway kết thúc. Cửa sổ terminal không in mật khẩu.

```powershell
$env:GATEWAY_ADMIN_PASSWORD = Read-Host 'Mật khẩu quản trị gateway' -MaskInput
try { .\dist\GPT-Web-Gateway.exe } finally {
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
Dừng gateway bằng Ctrl+C. Gỡ bản thử nghiệm bằng cách xóa binary. Khóa,
phiên admin và dữ liệu handoff nằm trong bộ nhớ và hết hiệu lực khi dừng.
Tùy chọn `-listen` chọn địa chỉ loopback số và `-timeout` đặt thời gian chờ.

### Kết nối Claude Code ở chế độ thử nghiệm

Trong một terminal khác, cấu hình biến môi trường cho phiên thử nghiệm.
Cấu hình này không sửa file cài đặt của Claude Code.

```powershell
$env:ANTHROPIC_BASE_URL = 'http://127.0.0.1:8787'
$env:ANTHROPIC_MODEL = 'chatgpt-web-manual'
$env:ANTHROPIC_AUTH_TOKEN = Read-Host 'API key của gateway' -MaskInput
try { claude --model $env:ANTHROPIC_MODEL } finally {
  Remove-Item Env:ANTHROPIC_AUTH_TOKEN -ErrorAction SilentlyContinue
}
```

Anthropic mô tả cấu hình gateway nhưng loại trừ model ngoài Claude khỏi
phạm vi hỗ trợ. Model discovery trong Claude Code có bộ lọc định danh riêng.
Lệnh trên chỉ là cấu hình thử nghiệm. Bản build này chưa được chạy với
Claude Code thật. [Tài liệu gateway của Claude Code](https://code.claude.com/docs/en/llm-gateway)
· [Giao thức gateway](https://code.claude.com/docs/en/llm-gateway-protocol).

## API

| Endpoint | Hành vi |
|---|---|
| `GET /health` | Trạng thái tiến trình, chế độ thủ công và `AUTOMATIC_WEB_BACKEND_BLOCKED`. |
| `GET /ready` | Sẵn sàng nhận handoff nếu có khóa và còn chỗ trong hàng đợi. |
| `GET /v1/models` | Một tuyến thủ công có nhãn rõ ràng. Dùng header `Anthropic-Version` để chọn định dạng Anthropic, hoặc bearer để gọi theo định dạng OpenAI. |
| `POST /v1/messages` | Text, system, lịch sử do client gửi lại, khai báo tool, tool choice, tool calls song song và tool result dạng text. JSON hoặc SSE. |
| `POST /v1/messages/count_tokens` | HTTP 501 và `TOKEN_COUNT_UNAVAILABLE`. |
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
Gateway lưu hash của khóa trong bộ nhớ. Web Admin dành cho máy cá nhân
đáng tin cậy và trình duyệt giữ cookie localhost theo hostname.

Gateway trả tool calls và nhận tool results theo giao thức Anthropic.
Việc thực thi file, shell, MCP, sandbox và phê duyệt thuộc client. Gateway
không có đường thực thi tool. Các package MCP hiện có nằm ngoài graph
phụ thuộc của binary này. [Ranh giới bảo mật của CWL](SECURITY.md).

Trong bản thử nghiệm, người vận hành chọn cuộc trò chuyện và model ngay
trong ChatGPT. Gateway không giữ grant hay gọi inference. Luồng SIWC của
`cwl plan` là một sản phẩm cùng repo với nghiệm thu riêng. Tài liệu
SIWC xác nhận giao thức HTTP có giới hạn riêng và không tự suy ra parity
với Messages API. [Giới hạn SIWC Preview](https://developers.openai.com/siwc/token-sharing-open-source/preview-limitations).

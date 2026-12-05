# Đặc tả GPT Web Gateway V2

Baseline `e39082589e0f5d0259b7ff766c167477b9e6e53b`. Gateway là tiến trình Go
độc lập cho Claude Code qua Anthropic Messages trên loopback. CWL, các profile
Codex và SIWC vẫn có đặc tả riêng. [Thiết lập và gỡ Gateway](GPT-WEB-GATEWAY.md).

## Giao thức và vòng đời

- Client gửi Base URL, gateway bearer và model ID. Handler kiểm tra Host,
  Origin, credential, giới hạn 1 MiB và schema. Gateway dùng catalog của
  provider đã chọn. `chatgpt-web-manual` là định danh tuyến của provider
  manual. Provider fixture chỉ được biên dịch cho bài kiểm thử.
- `Provider` trả capabilities, catalog, một turn nhận context và cách đếm
  token. Turn phát tuần tự bắt đầu block, text hoặc JSON delta, kết thúc
  block và terminal event. Callback đồng bộ truyền backpressure. HTTP áp
  deadline, hủy context khi disconnect, và giới hạn thời gian ghi mỗi frame.
  Bản manual mở SSE sớm, ping khi chờ và chỉ có delta sau khi admin deliver.
- Client gửi lại toàn bộ lịch sử cần cho turn. Messages giữ thứ tự system
  blocks, tool call và tool result. Handoff tách mỗi yêu cầu theo ID, cho
  phép tối đa tám lượt đang chờ, kiểm tra tên tool đã khai báo và từ chối
  giao kết quả vào lượt cũ. Không dùng lịch sử tự động giữa các request.
- `Anthropic-Version: 2023-06-01` được kiểm tra nếu có. Chuỗi
  `Anthropic-Beta` được đưa vào request nội bộ. Manual chấp nhận cache hints,
  metadata và effort hợp lệ, nhưng các tùy chọn này không tác động inference.
  Gateway bỏ qua metadata khi tạo prompt. Tool choice được xác thực. Thinking
  chủ động và structured output trả lỗi. `max_tokens` là chỉ dẫn cho
  người vận hành. Đếm token dựa trên byte UTF-8 của JSON đầu vào chia bốn,
  làm tròn lên, và được gắn nhãn `estimated`. Usage generation chưa đo được.
- Claude Code quản lý session, context, approval và tool execution.
  Gateway có log trạng thái theo request. Native compaction, quản lý ngữ
  cảnh ở Gateway và subagents cần bài nghiệm thu riêng.

## Dữ liệu và vận hành

Gateway khóa thư mục dữ liệu bằng lock hệ điều hành và dùng listener
loopback độc quyền. Lần mở thứ hai xác minh tiến trình bằng challenge HMAC
trước khi mở trình duyệt. Web Admin dùng cookie HttpOnly, SameSite Strict và
xác thực Origin cho các POST. Windows sinh mật khẩu admin ngẫu nhiên mới
mỗi lần chạy và hiển thị trong hộp thoại riêng. Chế độ headless nhận mật
khẩu từ môi trường. API key lưu hash SHA-256 của giá trị ngẫu nhiên, ID,
tên và ngày cấp. Thay khóa và thu hồi chỉ có hiệu lực sau khi ghi thành công.
Gateway lưu tối đa 256 bản ghi audit và 256 bản ghi trạng thái yêu cầu.
Khi mở lại, yêu cầu Running chuyển Interrupted. Các prompt, tool results,
câu trả lời và giá trị API key đầy đủ nằm ngoài dữ liệu lưu.

MCP Manager dùng MCP Go SDK để khám phá catalog từ một HTTP endpoint
loopback số do operator chọn. Web Admin thực hiện truy vấn theo yêu cầu,
giới hạn số tool và timeout. Read-only hint là khai báo của server. Tool
invocation, policy và approval thuộc Claude Code trong chế độ native.

Gateway Read Harness là một chế độ opt-in của provider manual. Gateway
chỉ mở `/mcp` khi operator chọn workspace riêng và cấp MCP bearer. Mỗi
handle chỉ có hiệu lực cho một request, với ba tool `task_context`,
`read_file` và `task_deliver`. File reads dùng jail của
`internal/workspace`. Delivery và cancellation thu hồi handle. Chế độ
này chỉ trả text về Claude Code.

## Cổng kỹ thuật và phạm vi còn lại

| Hạng mục | Trạng thái | Bằng chứng hoặc phần còn thiếu |
|---|---|---|
| Real Claude Code / Anthropic Messages | PASS-MOCK | Windows amd64, 2.1.336 chính thức, gateway bearer riêng và Claude config cô lập. Quan sát `GET /v1/models` và bốn POST SSE. |
| Native coding loop | PASS-MOCK | Hai Read song song trong một phản hồi, Write thay phép trừ bằng phép cộng, Bash chạy `go test ./...`, xác nhận kết quả sau lượt. Provider dùng script fixture xác định. |
| Protocol validation và khả năng bị giới hạn | PASS-LOCAL | Lịch sử role system, token estimate, version, trường cấu hình được hỗ trợ, tool result ID, HTTP và SSE lỗi. |
| Provider lifecycle và incremental stream | PASS-LOCAL | Interface, catalog fixture tách khỏi manual, text và tool input delta, deadline và ngắt kết nối. |
| Trạng thái restart | PASS-LOCAL | Create/rename/rotate/revoke, hash lưu bền, phục hồi Interrupted. |
| Persistent settings | PARTIAL | Key, audit, task metadata, model aliases và endpoint MCP. Chưa có account metadata, workspace trust, usage ledger và execution policy riêng. |
| MCP Manager | PARTIAL | Khám phá tool qua Streamable HTTP với test server. Chưa có thi hành tool và ràng buộc workspace của Gateway. |
| Web Admin | PARTIAL | Overview, Models, API Keys, Claude Code shell configuration, Manual Handoff, MCP discovery và Activity. Chưa có app launcher của Claude, backup/restore, playground, Accounts, Agents hoặc quản lý workspaces. |
| Launcher | PARTIAL | Binary không đối số trên Windows mở Web Admin trong Edge, có hộp thoại bootstrap, health 200 và lần mở thứ hai dùng lại instance đầu. Đã thử shutdown. Chưa thử thao tác double-click từ Explorer. Auto-start và restart có điều khiển chưa triển khai. |
| Full Harness độc lập | PARTIAL | Opt-in Gateway Read Harness có bearer riêng, capability theo turn, file root jail, task_context và task_deliver. File write, exec, approval UI và connector thật là các gate còn thiếu. |
| Release artifacts | PASS-LOCAL | 6 target CGO=0, checksum tách riêng. Runtime ngoài Windows amd64 chưa chạy. |
| Live account, model, inference, tool use, streaming, Full Harness, subagents và compaction | BLOCKED | Cần provider có điều khoản và quyền rõ cho standalone Gateway, account được cấp quyền, model do operator chọn và phê duyệt billing nếu cần. |

Chạy lại fixture với bản Claude Code chính thức đã xác minh. Trên Windows,
chọn thư mục tạm ngoài repository có tên Windows đầy đủ, vì Claude Code
yêu cầu phê duyệt thủ công khi đường dẫn Write dùng tên rút gọn 8.3.

```powershell
$env:GATEWAY_CLAUDE_BIN = (Get-Command claude).Source
go test -count=1 -v ./internal/gateway -run '^TestClaudeCodeFixtureCodingTask$'
```

Nghiệm thu live bắt đầu bằng xác minh quyền và catalog từ provider được
chọn, sau đó chạy lượt Claude Code trên fixture coding dùng model thật.
Ghi lại evidence cho text stream, tool results, hoạt động hủy và từng
gate Full Harness, subagents, compaction theo các capability đã cấp.
Anthropic công bố rằng họ chỉ hỗ trợ Claude Code với model Claude.
Các model ngoài Claude cần có đánh giá tương thích riêng và không được
gắn nhãn hỗ trợ chính thức. [Phạm vi gateway của Anthropic](https://code.claude.com/docs/en/llm-gateway).

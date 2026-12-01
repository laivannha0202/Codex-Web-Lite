# Bản đồ chuyển đổi upstream v6.2.1 → cwl (Go/WebView2)

Nguồn: `miuuyy/codex-chatgpt-web` @ `7e18e521` (tag `v6.2.1`), đọc trực tiếp
`src/**/*.ts` (94 tệp, trong đó 10 tệp lớn nhất chiếm ~75% mã).

**Kết luận trước, vì nó quyết định phần còn lại:** backend "thật" của upstream
là điều khiển Chromium có sẵn phiên đăng nhập của người dùng. Đó chính là
"AUTOMATIC_WEB_BACKEND_BLOCKED" mà `AGENTS.md` cấm. Xem §0.

## 0. Cơ chế Web tương tác: có được phép tích hợp không?

| Bằng chứng | Vị trí |
|---|---|
| `import { chromium, … } from "playwright-core"` | `src/adapters/chatgpt-web/browser-worker.ts:17` |
| `chromium.launch({ … })` — worker mở Chromium riêng | `browser-worker.ts:2085`, `:2103` |
| `chromium.launchPersistentContext(profileDir, …)` — dùng lại `userDataDir` đã đăng nhập | `src/browser-login.ts:351`, `:468` |
| `assertAuthenticatedChatGptPage`, `assertNewChatPage` — kiểm tra phiên rồi tự động gửi | `browser-worker.ts:52-58` |
| `Page.navigate`, `Page.getFrameTree`, `Network.enable`, `Network.getResponseBody` — CDP để đọc câu trả lời từ DOM/network | `attachment-upload.ts:10,117,140`, `stream-diagnostics.ts:210,260` |
| `https://chatgpt.com/backend-api/f/conversation` — chặn đúng request gửi tin, đọc stream về | `browser-worker.ts:416`, `prompt.ts:200` |
| `https://chatgpt.com/backend-api/codex` — đường "native passthrough": chuyển tiếp request của Codex lên backend Codex của ChatGPT bằng `Authorization: Bearer` của chính Codex | `native-passthrough.ts:10,208-215` |
| `ChatGPT connector`, MCP endpoint riêng + `TurnBroker` — công cụ chạy trong phiên Web đó | `mcp-server.ts:563-1003`, `turn-broker.ts:307` |

Ba cơ chế khả dĩ để "trả lời tự động" một lượt Codex:

1. **Điều khiển browser có phiên đăng nhập** (toàn bộ `adapters/chatgpt-web`
   của upstream). Dùng `userDataDir` + cookie + CDP. Bị cấm: `AGENTS.md`
   "No browser scraping, consumer-web automation, private endpoints, cookie
   extraction, account rotation, quota evasion". Không triển khai.
2. **Native passthrough lên `chatgpt.com/backend-api/codex`** với bearer của
   Codex. Về bản chất là gọi endpoint model của ChatGPT bằng credential của
   Codex — trùng với điều cấm "no inference, no model endpoint, no Codex
   credential". Không triển khai.
3. **Một backend không cần phiên trình duyệt.** Không tồn tại: ChatGPT không
   có API Responses công khai nào chạy bằng gói Web, và `api.openai.com` là
   API trả phí (bị cấm thay thế ngầm).

⇒ **Blocker chính xác:** không có cơ chế Web nào vừa tự động, vừa không dùng
phiên/cookie trình duyệt, vừa không dùng credential hay API trả phí. Mọi thứ
dưới đây là phần parity **còn lại** — đúng nghĩa "authorized and supported", và
chạy được với backend đã có (paste/`task_deliver`).
Vì vậy yêu cầu "một lượt Codex thật nhận câu trả lời tự động từ backend thật"
**không thể PASS** trong khuôn khổ này; nó được báo là BLOCKED, không giả lập.

## 1. Bản đồ chức năng

| Upstream (TS) | Việc nó làm | cwl hiện tại | Việc cần làm |
|---|---|---|---|
| `responses/parser.ts` `parseRequest` | Đọc body Responses: `input` string/array, `instructions`, `tools`, `tool_choice`, `compaction_trigger`, `additional_tools`, `client_metadata` | `internal/localapi/engine.go` `request` + `renderPrompt` | Đã có phần lõi; **thiếu**: `input_file`, `compaction`, `context_compaction`, `agent_message`, `additional_tools`, `compaction_trigger` |
| `responses/compaction.ts` | Envelope `ocx1:` + `SUMMARY_PREFIX` + `COMPACT_PROMPT`; item `compaction` | không có | **Thêm** `internal/localapi/itemize.go` |
| `prompt.ts` `compileChatGptWebPrompt` | Render transcript, đếm ảnh (tối đa 10), budget JSON, bỏ turn handle đã chết | `renderPrompt` (textonly, ảnh chỉ ghi tên) | **Thêm** part ảnh có kiểm soát kích thước |
| `turn-broker.ts` `TurnBroker` | Token lượt, hàng đợi tool, fence hoàn tất, huỷ | `internal/harness` broker + `sink.runCall` | Đã có tương đương (capability + approval + replay guard) |
| `mcp-server.ts` | MCP endpoint riêng của adapter, tool `exec/write/patch` + gateway agent | `internal/mcpserver` 19 tool | Đã có; **không** thêm gateway/subagent giả |
| `turn-execution.ts` `ChatGptTextFeed`/`TraceFeed` | Gom delta, huỷ, retry key | `sink.textOut` + SSE | Đã có; chỉ thiếu delta tới sớm/lặp |
| `bridge.ts` `bridgeToResponsesSSE` | Sinh đúng chuỗi SSE Responses | `sink.emit` | Đã có |
| `server.ts` `modelsRequest`, `responseRequest`, `compactRequest` | `/v1/models`, `/v1/responses`, `/v1/responses/compact` | thiếu `compact` | **Thêm** `/v1/responses/compact` |
| `native-passthrough.ts` | Chuyển tiếp lên backend Codex | không có, cố ý | Không triển khai (§0.2) |
| `usage/totals.ts`, `lib/token-estimate.ts` | `usage` thật/ước lượng | `usage: nil` = "chưa đo" | Giữ nguyên; ước lượng không phải đo |
| `model-catalog.ts`, `chatgpt-web-models.ts` | Catalog động theo tài khoản | `WebCatalog` 2 dòng cố định | Giữ; không bịa model |
| `chatgpt-session.ts`, `browser-login.ts`, `launcher-*` | Đăng nhập + launcher Electron | `internal/host` (WebView2) | Chỉ cửa sổ dashboard; không lái trang |
| `codex-integration*.ts`, `codex-interrupt-hook.ts` | Cài model vào Codex, hook `Ctrl-C` | `internal/integration`, `internal/cli` | Đã có |

## 2. Phần triển khai trong lượt này

1. `internal/localapi/itemize.go` — chuẩn hoá item của Responses (compaction,
   ảnh, file, agent_message, additional_tools) **một lần**, để prompt và
   bộ nhớ hội thoại không lệch nhau.
2. `/v1/responses/compact` — trả `{"output":[…]}`, không bịa bản tóm tắt.
3. SSE: delta tới sớm hoặc lặp lại không được làm mất item đã mở.
4. Test cho từng điểm trên.

## 3. Trạng thái sau lượt này

| Việc | Tệp | Test |
|---|---|---|
| Nhận diện compaction theo cả hai dạng dây (`compaction_trigger`, `request_kind`) | `internal/localapi/compact.go` | `TestCompactionRequestIsRecognisedFromBothShapes` |
| `/v1/responses/compact`: lịch sử thay thế = tóm tắt + tin người dùng gần nhất | `compact.go`, `engine.go` (`serveTurn`, `sink.drive`) | `TestCompactInstallsASummaryAsHistory` |
| Tóm tắt rỗng ⇒ 503, không giả nhận đã nén | `compact.go` | `TestCompactWithoutASummaryFailsLoudly` |
| Replay item `compaction`/`context_compaction` | `internal/localapi/items.go` | `TestCompactionItemIsTextForTheConversation` |
| Ảnh inline ≤1 MiB đúng chữ ký được chép; còn lại nêu tên | `items.go` (`inlineImageOK`), `engine.go` (`itemText`) | `TestImagesRideTheTurnOnlyWhenCarryable` |
| `input_file` được nêu tên | `engine.go` | cùng test trên |

Không triển khai (và vì sao):

- `native-passthrough.ts`: gửi thẳng lên `chatgpt.com/backend-api/codex` bằng
  Bearer của Codex = dùng credential + endpoint model. Cấm.
- `adapters/chatgpt-web/*` (Playwright + CDP + `userDataDir`): tự động hoá trình
  duyệt có phiên. Cấm.
- `codex-integration-journal.ts` (nhật ký và cấp phát token cho Codex): cwl đã có
  `internal/integration` theo đúng interface Codex native, không cần bản sao.
- `usage/totals.ts` ước lượng token: cwl báo `usage: nil` = "chưa đo", không
  dựng số đo giả.
- Subagent/gateway của upstream: đã có Codex native đảm nhận; thêm gateway sẽ là
  engine thứ hai.

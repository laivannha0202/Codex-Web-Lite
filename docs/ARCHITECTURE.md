# Kiến trúc CWL

CWL là một chương trình Go. Composition root trong `cmd/cwl` chọn tuyến theo lệnh. Mỗi tuyến mở những listener và tiến trình cần cho nó.

| Tuyến | Luồng và quyền sở hữu |
|---|---|
| MCP độc lập | MCP stdio hoặc Streamable HTTP trên loopback → `mcpserver` → `workspace`. Máy chủ giữ policy và approval của operator. Tunnel chính thức là tiến trình tùy chọn. |
| Web Handoff | Codex → loopback Responses trong `localapi` → task board → operator đưa prompt vào ChatGPT. `harness` cấp quyền theo turn và workspace. Hội thoại trả kết quả qua `task_deliver`, hoặc operator dùng `web claim/push/finish`. |
| ChatGPT Plan | Codex CLI hoặc app-server → loopback bearer → `chatgptplan.Proxy` → Responses API chính thức với grant SIWC của tài khoản đã chọn. Codex sở hữu thread, tool execution và approvals. CWL sở hữu grant, refresh, kiểm tra model và chuyển tiếp SSE. |
| Native Codex | Codex hoặc `codex-native` dùng cấu hình và provider gốc. |
| ChatGPT Web Direct | `AUTOMATIC_WEB_BACKEND_BLOCKED` cho đến khi có cơ chế tích hợp được phép. |

`internal/app` giám sát Web Handoff và dashboard. Tuyến Plan khởi động hoặc dùng lại proxy đúng tài khoản khi `plan codex` hay `plan app-server` chạy. Proxy Plan giới hạn lượt đồng thời, dùng giá trị mặc định 4. `plan serve --concurrency` cho phép chỉnh trong khoảng 1–16. Request quá tải nhận 503 và `Retry-After`.

`TestToolServerCannotReachTheModelProvider` kiểm tra dependency boundary của MCP. Xem [đặc tả](../PROJECT_SPEC.md), [mô hình đe dọa](SECURITY.md) và [ma trận nghiệm thu](FEATURE-PARITY.md).

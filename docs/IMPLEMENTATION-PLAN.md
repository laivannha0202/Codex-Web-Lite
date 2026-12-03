# Kế hoạch V10 và trạng thái thực hiện

| Pha | Phần đã giao | Điều kiện để đóng pha |
|---|---|---|
| A. Kiểm kê | Repo, nguồn 6.2.1 ghim SHA, tài liệu SIWC, test baseline | Duy trì pin và bằng chứng khi thay Codex. |
| B. Runtime | Terminal SSE, lỗi theo HTTP, deadline, grant-bound cache, giới hạn đồng thời, refresh dedup | Xác minh compaction SIWC và phục hồi yêu cầu dài với Codex thật. |
| C. Tích hợp | Codex CLI fixture, app-server JSON-RPC init, app-server qua proxy, cài profile cô lập | Kiểm thử ứng dụng Desktop và vòng đời thread/turn đầy đủ trên các nền tảng. |
| D. Tự động | Plan có luồng khởi động proxy và test coding opt-in; Web Handoff có smoke hai cách giao kết quả | Chạy test với grant Plan thật. Web Direct cần tích hợp được phép của chính tuyến đó. |
| E. Trải nghiệm | `plan setup`, profile-only install, hướng dẫn troubleshooting | Nghiệm thu OAuth tương tác, dashboard Plan và updater từ xa có xác minh nguồn. |
| F. Hiệu năng | Đo process MCP và xuất artifact CGO-off | Đo lặp startup, p95 dashboard/Plan, tải đồng thời, soak và process tree tương đương upstream. |
| G. Phát hành | RC cục bộ, manifest, các gate Go và fixture | Live Plan, connector/tunnel, installer đầy đủ và runtime của các OS/arch đích. |

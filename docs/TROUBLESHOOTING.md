# Xử lý sự cố

| Dấu hiệu | Kiểm tra |
|---|---|
| Codex chưa được tìm thấy | Chạy `codex --version`; đặt `CWL_CODEX_BIN` tới executable native nếu cần. |
| `AUTOMATIC_WEB_BACKEND_BLOCKED` | Web Direct đang chờ cơ chế tích hợp được phép. Web Handoff dùng prompt operator đưa vào hội thoại và `task_deliver` hoặc `web claim/push/finish`. |
| `plan_unavailable` hoặc 401 | Kiểm tra `cwl plan status`, account label và quyền Plan. Nếu scope bị thu hồi, cấp quyền lại bằng `plan login --account LABEL`. |
| 403, `model_not_available` | Chạy `cwl plan models` cho đúng tài khoản và chọn slug còn được cấp. CWL không chọn model thay khi request lỗi. |
| 429 hoặc 503 với `Retry-After` | Đợi theo chỉ dẫn, hoặc giảm lượt đồng thời. `proxy_busy` chỉ slot của CWL; mã usage từ upstream là giới hạn của plan. |
| `stream_interrupted` hoặc `upstream_timeout` | Lượt chưa kết thúc hợp lệ. Xem trạng thái hiện tại trong Codex và đối chiếu các thay đổi đã xảy ra trước khi yêu cầu lại. |
| Cổng Plan đã có tiến trình | Cấu hình cùng một địa chỉ IP loopback và cổng cho profile/proxy. CWL kiểm tra account, backend và instance trước khi dùng lại listener. |
| HTTP smoke hoặc ACL test lỗi trong AppContainer | Chạy gate bằng tài khoản Windows QA ngoài AppContainer. CWL vẫn giữ kiểm tra ACL và chỉ chạy thao tác unattended khi sandbox xác nhận cô lập phù hợp. |
| Tunnel chưa Ready | Dùng `cwl tunnel doctor` với client chính thức và tunnel ID/key được cấp. Kiểm tra connector đã trỏ đúng MCP endpoint và giữ token riêng. |

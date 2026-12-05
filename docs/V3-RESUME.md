# Tiếp tục Gateway V3

Baseline là `5e75b595c95165369446b6d1e10822dd15277e94`. Đọc [tiến độ V3](V3-PROGRESS.md) và [bảng test](V3-ACCEPTANCE-REPORT.md), rồi kiểm tra `git status --short` và `git diff`. Hai baseline JSONL untracked thuộc workspace từ trước.

Ba entry point là `cmd/gpt-web-gateway`, `internal/gateway` và `internal/chatgptplan`. Upstream pin và đường dẫn source ở [audit](V3-UPSTREAM-FULL-AUDIT.md). Bản phát hành local là `dist/gateway/GPT-Web-Gateway.exe`. Chạy lại build native bằng `go run ./scripts/release -gateway-only`.

Lát cắt cần tiếp tục là Golden account-backed. Operator cần cấp consent SIWC với account/workspace đã chọn rồi chọn model từ catalog thực tế. Thu evidence tại ranh giới Gateway và Claude Code, lọc credential, chạy xác minh độc lập. Workspace tạo sẵn tại `D:\codex-web-lite\.tmp\golden-v3-df5c41e9a7` trong phiên này. Có thể tạo bản mới bằng [hướng dẫn Golden](V3-USER-GUIDE.md#build-và-chạy-golden).

Host sandbox mặc định chặn HTTP loopback và cấp ACL không phù hợp với assertion DPAPI của test. QA native được chạy bằng phê duyệt của môi trường. Dùng đường dẫn TEMP Windows đầy đủ cho Claude fixture vì tên Windows 8.3 có thể khiến Claude yêu cầu xác nhận Write ngoài workspace.

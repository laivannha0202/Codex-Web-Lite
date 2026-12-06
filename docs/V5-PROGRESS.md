# Tiến độ Gateway V6 · 2026-12-06

- Đã xác minh v6.2.1 là release và HEAD của upstream, đọc các module liên quan từ cây tham chiếu, và cập nhật ma trận. [Đối chiếu nguồn](V5-UPSTREAM-AUDIT.md).
- `cmd/gpt-web-gateway`, `internal/gateway/web.go`, `server.go` và `admin.go` đưa Web lên mặc định, mở URL ChatGPT trực tiếp và báo rõ 503 cho Automatic. SIWC và manual chỉ khởi động khi chọn tuyến tương ứng.
- Workspace harness của manual dùng MCP SDK và catalog turn-bound, thêm công cụ file/Git và phê duyệt ghi theo từng thao tác. Đã sửa việc tải danh sách phê duyệt vô tình tiêu thụ quyết định và thứ tự kiểm tra quyền trước khi tạo thư mục cha.
- Dashboard lưu nhiều endpoint MCP loopback, hỗ trợ bật/tắt/gỡ từng server và kiểm tra schema theo yêu cầu. Cấu hình `mcp_url` cũ được nạp vào server `default`.
- `scripts/release` xử lý thay và khôi phục cặp EXE/manifest khi publish lỗi. Đã chạy EXE thật, xác minh tab Edge, HTTP smoke, SHA và shutdown. Native Claude Code fixture, CWL smoke và kiểm thử Go đạt. [Nghiệm thu](V5-ACCEPTANCE-REPORT.md).
- Automatic Web và Golden Web Live `BLOCKED`. Profile Web hiện thuộc trình duyệt. Gateway-owned command isolation, installer/update, compaction, ảnh, attachment và benchmark đầy đủ còn mở. [Điểm tiếp tục](V5-RESUME.md).

## Tiếp tục Full Harness

- Đã kiểm tra lại MCP Events, Workspace Agents và API credits. Chưa có contract ChatGPT Web được xác minh cho Golden Live. [Bảng xác minh](V5-UPSTREAM-AUDIT.md#kiểm-tra-lại-điều-kiện-golden-live).
- Gateway cho phép nhiều workspace có tên tách biệt, chính sách ghi riêng theo root và API key giữ scope qua restart. MCP tool mượn `os.Root` từ root đã được chấp nhận. Khóa scoped không dùng được khi tên trỏ sang thư mục khác.
- Bổ sung `create_file` không ghi đè và chặn thao tác ghi trùng trước khi tạo phê duyệt. Đã kiểm tra bằng SDK MCP qua loopback, unit/race, fixture Claude Code thật và bản EXE vừa build. [Nghiệm thu](V5-ACCEPTANCE-REPORT.md).
- Shell/build/test của Gateway-owned harness vẫn chờ backend Windows có thể kiểm chứng. Không thấy Windows Sandbox CLI trong host thử nghiệm. [Khảo sát sandbox](V5-UPSTREAM-AUDIT.md#sandbox-cho-gateway-owned-commands).

## Final technical gate

- Đã kiểm kê cây source v6.2.1 và chốt điều kiện duy nhất cho Automatic Web. [Đối chiếu cuối](V5-UPSTREAM-AUDIT.md#đối-chiếu-cuối-theo-cây-source-v621).
- Dashboard mở Edge profile riêng có ACL; đã khởi tạo và mở lại profile thật. EXE đã chạy đủ vòng cài đặt, update, rollback và gỡ offline trong thư mục tạm. [Đăng nhập](V5-LOGIN.md) · [Hướng dẫn cài đặt](V5-USER-GUIDE.md).
- Claude Code 2.1.336 resume, tool streaming, subagent foreground và `/compact` qua fixture đạt. Lượt resume sau compaction mang theo summary. Gateway hiển thị nhãn request class và compaction. Native launcher giữ model đã chọn cho subagents và chặn shell tools Windows native theo giới hạn sandbox đã xác minh. [Nghiệm thu](V5-ACCEPTANCE-REPORT.md).
- Đã đo cây Gateway/Edge và cleanup thực tế. Login/logout tài khoản thật, subagent/compaction đầu cuối, command sandbox Windows, updater có chữ ký/kênh tải và benchmark stack Web live vẫn mở. [Benchmark](V5-BENCHMARK.md) · [Tiếp tục](V5-RESUME.md).

## Xác minh bổ sung trên `7eb9d37`

- AppContainer trống capability đã chạy cmd builtin, Go build/test fixture, chặn đọc/ghi tệp đối chứng ngoài scope và TCP/UDP loopback. Job Object đã dọn cây tiến trình. Runner production vẫn tắt vì chưa đạt các kiểm tra boundary còn lại. [Khảo sát Windows](V5-UPSTREAM-AUDIT.md#sandbox-cho-gateway-owned-commands).
- Bổ sung regression cho tool call thiếu định danh, stream bị cắt, phiên Admin hết hiệu lực sau restart và rollback sai hash. Đã build lại EXE, nghiệm thu package offline và chạy lại Claude Code fixture. [Kết quả](V5-ACCEPTANCE-REPORT.md#xác-minh-bổ-sung-trên-7eb9d37).
- Login, restart, sign out và re-login cần người vận hành xác nhận trong Edge. Quyền cho Automatic Web và Golden Live vẫn là gate riêng. [Checkpoint](V5-RESUME.md).

## Nghiệm thu tiếp từ `3b05184`

- Người vận hành xác nhận đăng nhập thật, mở chat thường và giữ phiên sau restart Gateway và thoát/mở EXE. Trình duyệt giữ phiên trong hồ sơ Edge riêng. [Luồng đăng nhập](V5-LOGIN.md).
- Workspace Harness có runner AppContainer opt-in theo root, phê duyệt theo từng thao tác và chặn replay theo turn. EXE release qua MCP và Dashboard thật đã chạy shell, Go build/test, kiểm tra dấu hiệu thoát phạm vi, timeout và hủy cây process. [Nghiệm thu](V5-ACCEPTANCE-REPORT.md#nghiệm-thu-tiếp-từ-3b05184).
- Catalog của tuyến Web mặc định rỗng sau login. Automatic Web và Golden Live vẫn chờ grant tích hợp ChatGPT Web có contract phù hợp. [Checkpoint](V5-RESUME.md).

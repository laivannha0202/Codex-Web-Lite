# Tiếp tục GPT Web Gateway

Gateway V9 mặc định Full Autonomous cho thư mục mở bằng Open Project, giữ
Read Only và Manual Approval đã lưu. Không cần Settings. Lượt đủ quyền có
thể chạy công cụ trong workspace và AppContainer mà không vào hàng chờ
Gateway. Điểm kiểm tra tiếp theo cần người vận hành dùng plugin đã kết nối
trong ChatGPT Web để chạy sáu tool ghi/chạy trên fixture Full Autonomous và
đối chiếu output. Việc đó không nghiệm thu luồng Automatic. [Nghiệm thu V9](ACCEPTANCE-REPORT.md#gateway-v9).

1. Đọc `docs/PROGRESS.md`, tài liệu này và `V5-FEATURE-PARITY.md`. Kiểm tra `git status --short --branch` và diff. Hai file `baseline-native.jsonl` và `baseline-tests.jsonl` đã có trước thay đổi V6.
2. Phần P0 còn mở là OpenAI cấp quyền cho một giao diện ChatGPT Web có contract model discovery, text/tool stream, tool round-trip, cancellation và billing có thể xác minh. Chỉ rà soát lại các hướng đã loại khi có thông tin mới về contract hoặc quyền. [Điều kiện chính xác](V5-UPSTREAM-AUDIT.md#điều-kiện-duy-nhất-của-automatic-web).
3. Khi đường Web đã cấp quyền, chạy Golden trên Windows bằng `go run ./scripts/gateway-golden -dir <đường-dẫn-mới>` với Claude Code thật và model do người vận hành chọn. Giữ nguyên test gốc, lưu bằng chứng theo lượt và dùng `-verify` sau khi hoàn thành.
4. Nhiều endpoint MCP và nhiều root Workspace Harness đã có. Tái hiện bằng `TestNamedHarnessPinsWorkspaceToClientKeyAndTurn` và `TestWorkspaceHarnessRequiresDashboardApprovalForEachWrite` trước khi sửa tiếp logic quyền.
5. Runner AppContainer tạo bản sao tạm cho các lệnh đủ quyền. Nghiệm thu lại bằng `TestPackagedGatewayAppContainer` với `CWL_GATEWAY_EXE` trỏ đến EXE vừa build và `CWL_GATEWAY_COMMAND_GO_ROOT` trỏ đến Go cài sẵn. Test bao phủ cả Manual Approval lẫn Full Autonomous. [Hướng dẫn](V5-USER-GUIDE.md#chạy-lệnh-trong-workspace-windows) · [Phạm vi cách ly](V5-UPSTREAM-AUDIT.md#sandbox-cho-gateway-owned-commands).
6. Người vận hành đã xác nhận login thật, mở chat thường và giữ phiên sau restart và đóng/mở EXE. Giữ phiên đang dùng, chỉ kiểm tra đăng xuất khi thống nhất với người vận hành. Kênh auto-update có xác thực, compaction/agents qua Web live, ảnh/attachment và benchmark stack Web live vẫn mở. [Báo cáo](V5-ACCEPTANCE-REPORT.md).

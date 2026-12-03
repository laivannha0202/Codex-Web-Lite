# Kiểm kê đầu kỳ V10

Mốc nguồn `ece95d4`, nhánh làm việc `codex/v10-runtime-hardening`. Thư mục chưa được theo dõi `cwl-plan-starter/` được giữ nguyên. Mốc đầu kỳ đã có các tuyến MCP, Web Handoff và SIWC, Go SDK 1.8.0, dashboard ba trang, cài profile và rollback cục bộ. [Nghiên cứu upstream](UPSTREAM.md).

| Thành phần | Hiện trạng đầu kỳ và rủi ro quan sát được |
|---|---|
| `cmd/cwl`, `cli`, `integration` | Có lệnh và file profile tách biệt. Installer kiểm tra profile trước bước tạo profile. Installer đầy đủ có tác động lên PATH của user. |
| `chatgptplan` | OAuth, refresh, vault, catalog và proxy đã có. Proxy truyền từng chunk và coi EOF là thành công, gộp status upstream, giữ catalog khi refresh lỗi và truyền access token trực tiếp cho app-server. |
| `app`, `backend`, `localapi` | Web Handoff có giám sát và bộ nhớ theo turn. Tuyến tự động Web Direct chưa có transport được phép. |
| `harness`, `mcpserver`, `workspace`, `approval` | Có binding theo turn/workspace, phê duyệt, kiểm thử ngăn vượt ranh giới và MCP qua HTTP/stdio. Sandbox native vẫn phụ thuộc backend và nền tảng. |
| `config`, `secret`, `security` | DPAPI và kiểm tra ACL trên Windows. Các máy khác đang lưu file riêng tư và cần tích hợp keychain thật nếu muốn nghiệm thu tương đương. |
| `proc`, `tunnel` | Có cleanup tiến trình và giám sát tunnel chính thức. Runtime tunnel cần ID, key và connector đã cấp quyền. |
| `dashboard` | Overview, settings, activity đã có. Điều khiển onboarding và catalog Plan còn ở CLI. |

Windows AppContainer của phiên làm việc từ chối loopback client và cấp ACL kế thừa mà CWL chủ động bác bỏ. Chạy suite ngoài AppContainer để đo môi trường Windows thông thường. Giữ kết quả kiểm thử cũ làm lịch sử và đọc [kết quả RC](ACCEPTANCE-REPORT.md) cho phiên hiện tại.

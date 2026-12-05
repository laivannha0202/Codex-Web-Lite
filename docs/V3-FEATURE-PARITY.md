# Ma trận tính năng Gateway Windows

| Tính năng | Trạng thái V3 | Bằng chứng hoặc điều kiện |
|---|---|---|
| Automatic ChatGPT Plan | BLOCKED live | Tuyến SIWC và adapter đã có. Chờ consent thật, catalog, model chọn và Golden. |
| ChatGPT Web Direct | BLOCKED | Cần cơ chế tích hợp trực tiếp được cấp quyền. |
| Claude Code native và streaming | PASS-MOCK | Claude Code 2.1.336 nhận SSE incremental qua adapter Plan với fixture. |
| Tool calling, parallel tool results | PASS-MOCK | Hai Read trong cùng lượt, Bash thất bại, Write, Bash thành công, MCP, đúng ID. |
| Native MCP | PASS-MOCK | Claude Code gọi `mcp__gateway_fixture__verify_workspace` qua Streamable HTTP thật. |
| Gateway-owned Full Harness | PARTIAL | MCP read-only của manual có test phạm vi. Gateway write/exec còn thiếu. |
| Context nhiều lượt và resume | PARTIAL | Vòng tool fixture có lịch sử. Launcher truyền `--resume`. Chưa chạy resume thật. |
| Context compaction | BLOCKED live | Cần Claude Code và model đã cấp quyền. Gateway không có compaction riêng. |
| Subagents và parallel agents | BLOCKED live | Khả năng phụ thuộc client và model. |
| Models và accounts | PARTIAL | Consent, vault, catalog, refresh, revoke, binding và lưu lựa chọn đã có. Các gate account live chưa chạy. |
| Workspaces và permissions | PARTIAL | Native client chọn workspace và giữ approvals. Gateway read harness có root jail. Chưa có manager nhiều workspace. |
| Security và recovery | PARTIAL | Local tests cho credential, ACL, origin, key, slot và interrupted metadata. Chưa có replay an toàn cho generation đang dở. |
| Web Admin và startup | PARTIAL | EXE phục vụ Dashboard, Accounts, Models, API Keys, MCP, Activity. Có ShellExecute khi khởi động và thao tác restart/exit. |
| Windows autostart | PARTIAL | Registry HKCU Run do người dùng bật. Chưa đo lại sau logon thật. |
| Tray | NOT SUPPORTED | V3 preview dùng terminal và Web Admin. |
| Installer/update/rollback | NOT SUPPORTED | EXE và checksum portable. Cần kênh phát hành xác thực và kiểm tra máy sạch. |
| Golden và benchmark live | BLOCKED | Workspace lỗi đã tạo. Cần clone working state riêng cho lần chạy và bằng chứng model thật. |

[Đối chiếu mã nguồn theo commit](V3-UPSTREAM-FULL-AUDIT.md) · [Nghiệm thu](V3-ACCEPTANCE-REPORT.md)

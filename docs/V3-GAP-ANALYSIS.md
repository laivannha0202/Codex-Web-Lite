# Khoảng cách Gateway V3

Baseline V2 có manual provider, SSE Messages/OpenAI text, key theo hash, model alias, MCP discovery và read harness. V2 dùng Claude Code 2.1.336 với fixture. V3 thêm tuyến Plan SIWC và giữ manual dưới cờ explicit.

| Phạm vi | V3 hiện tại | Việc còn thiếu |
|---|---|---|
| Tài khoản và model | Browser consent, Grant lưu DPAPI, refresh chuẩn, catalog account, operator chọn model, smoke có chủ đích và khôi phục model đã xác minh | OAuth, consent, catalog và refresh thực tế trên account mục tiêu |
| Translation | Text, system thành developer, function schema, tool choice, tool results, effort, usage cuối turn | Thinking block, structured output, ảnh và attachment. SIWC Preview không nhận `max_output_tokens`. |
| Native harness | Claude Code tự giữ lịch sử và thực thi tools. Fixture chứng minh Read, Write, Bash và MCP. | Golden live, Edit/Glob/Grep và tool mới theo capability, approval allow/deny, compaction/resume, subagents |
| Gateway-owned harness | MCP thủ công, read-only, capability theo turn. MCP Manager khám phá một endpoint. | Gateway-owned write/exec với sandbox độc lập, MCP manager đa endpoint, invocation/prompt/resource lifecycle |
| Windows desktop | EXE, Web Admin, shell launcher, một runtime theo data dir, đăng ký Run value opt-in, stop/restart | Tray, logon/Explorer QA, installer và update/rollback đã xác minh |
| Phiên và workspace | Native sessions của Claude Code, đường dẫn workspace chọn khi launch, metadata turn ở Gateway | Workspace trust policy nhiều root, phiên do Gateway quản lý và recovery tự động sau stream bị cắt |

Những hạn chế tương thích ngoại lệ được theo dõi riêng trong [ma trận V3](V3-FEATURE-PARITY.md).

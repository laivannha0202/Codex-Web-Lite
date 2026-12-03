# Xác thực release candidate

1. Dùng Go 1.27.4 theo `go.mod`. Chạy gofmt, `go mod tidy -diff`, `go mod verify`, `go vet ./...`, `go test ./...` và `go test -race ./...`. Race trên Windows cần GCC phù hợp.
2. Fuzz `FuzzPatchPaths` và `FuzzReadFileWindow` trong `./internal/workspace`. Build host với `go build -trimpath ./cmd/cwl`.
3. Tạo sáu binary `CGO_ENABLED=0` và manifest bằng `go run ./scripts/release`. So sánh SHA-256 của file tải về với manifest tương ứng. SHA-256 xác minh dữ liệu truyền tải. Chữ ký release từ xa là mục tiêu riêng.
4. Chạy `mcp-probe --invoke workspace_status` và MCP HTTP smoke có bearer. Chạy native fixture test với `CWL_CODEX_SMOKE=1`, `CWL_PROVIDER_SMOKE=1`, `CWL_CODEX_BIN` và `CWL_SMOKE_BIN` trỏ tới các executable thật. Lệnh test là `go test -count=1 -v ./internal/app ./internal/chatgptplan -run CodexConsumes`.
5. Với tài khoản được operator cho phép, đặt `CWL_LIVE_PLAN=1`, `CWL_LIVE_MODEL`, `CWL_SMOKE_BIN` và nếu cần `CWL_LIVE_ACCOUNT`. Chạy `go test -count=1 -v ./internal/cli -run '^TestPlanLiveCoding$'`. Test dùng workspace và CODEX_HOME tạm, xác nhận lỗi ban đầu, kiểm tra native build/test events, diff file fixture, test độc lập và kết thúc zero handoff. Quy trình này sử dụng plan.
6. Kiểm tra resume, compaction, subagents và cancellation với model thật. Kiểm tra connector với tunnel thật, full install/uninstall trong tài khoản dùng để QA và runtime native trên từng OS/arch. Ghi rõ version, model, exit code, thời gian và trạng thái vào [báo cáo](ACCEPTANCE-REPORT.md).

Giữ Web Direct `BLOCKED` cho đến khi có kết nối được phép và chạy qua bài nghiệm thu trên chính tuyến Web Direct.

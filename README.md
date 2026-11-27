# Codex Web Lite — Go Native Edition

CLI Go (`cwl`) chạy trên **Codex app-server chính thức** qua stdio JSON-RPC, dùng
luồng **Sign in with ChatGPT** đã công bố. Agent engine vẫn là Codex native
(binary Rust cài riêng); `cwl` chỉ điều khiển, không viết lại harness.

Toàn bộ mã mới, test và công cụ phụ trợ là Go, **không có module bên thứ ba**
(`go.mod` không có `require`). Không Electron, không Bun/Node sidecar, không
Gemini/Claude, không scrape browser, không vượt quota, không fallback ngầm giữa
các nhà cung cấp.

## Trạng thái

Đã build và test trên Windows: `go build`, `go vet`, `go test ./...`, fuzz và
benchmark đều đạt. **Đăng nhập thật và suy luận thật chưa chạy** — cần sự đồng ý
rõ ràng của bạn vì nó dùng hạn mức tài khoản. Ma trận chi tiết:
`docs/COMPATIBILITY.md`; nhật ký lệnh và exit code: `docs/PROGRESS.md`.

## Yêu cầu

- Go ≥ 1.24 để build (đã kiểm với Go 1.27.4).
- Codex CLI chính thức cài riêng (đã kiểm với `codex-cli 0.172.0`).
- Tài khoản ChatGPT đủ điều kiện cho chế độ chính; `--mode openai-api` là bill
  riêng và chỉ dùng khi bạn chọn.

## Build

```bash
go mod verify
go vet ./...
go test ./...
go build -trimpath -o bin/cwl ./cmd/cwl     # Windows: -o bin/cwl.exe
```

Chi tiết cài/ghỡ: `docs/INSTALL.md`.

## Dùng

```bash
cwl doctor                 # kiểm tra Go, Codex, state, profile (offline)
cwl login                  # Sign in with ChatGPT qua loopback callback
cwl run  --cwd ./repo -- "sửa test đang fail"
cwl chat --cwd ./repo      # REPL, /exit, /help
cwl sessions               # chỉ mục thread cục bộ
cwl resume <local-id>      # tiếp tục thread; từ chối khác account/provider
cwl models                 # GET /v1/models; fallback catalog của app-server có nhãn
cwl usage                  # in URL trang usage của ChatGPT (không mở browser)
cwl usage --open           # mở trang usage trong browser
cwl logout --yes
cwl uninstall --yes        # chỉ xoá state do cwl tạo
```

Exit code: `0` xong, `1` lỗi/bị từ chối, `2` sai cú pháp, `130` bị ngắt.
Chạy không tương tác thì mọi approval bị **từ chối**, không tự duyệt.
`cwl usage` chỉ in URL; browser chỉ mở khi có `--open`, và mở thất bại là exit 1.
`usage` từ chối mọi tham số khác.

State riêng nằm ở `CWL_HOME` (mặc định `<user config dir>/cwl`): profile từng
tài khoản `0600`, `host.json`, `state.json`, `state.lock`.

## Tài liệu

| File | Vai trò |
|---|---|
| `AGENTS.md` | Quy tắc kỹ thuật Go và bảo mật |
| `PROJECT_SPEC.md`, `BUILD_PROMPT.md`, `MIGRATION.md` | Đặc tả, prompt build, chuyển từ bản TS |
| `docs/UPSTREAM.md` | Pin upstream, license, bằng chứng protocol |
| `docs/COMPATIBILITY.md` | Ma trận tính năng PASS/BLOCKED/NOT SUPPORTED |
| `docs/SECURITY.md` | Mô hình mối đe doạ và biện pháp |
| `docs/BENCHMARK.md` | Cách đo và số đo thật |
| `docs/INSTALL.md` | Cài, nâng cấp, uninstall |
| `docs/PROGRESS.md` | Tiến độ, lệnh đã chạy, blocker |

## Giới hạn

Sign in with ChatGPT là tích hợp chính thức có điều kiện, khác phiên Web chat.
Model, hạn mức và tính năng phụ thuộc tài khoản và trạng thái preview. Dự án chưa
chạy live login/suy luận, chưa chạy `go test -race` hay CI trên Linux/macOS (máy
này thiếu C toolchain và runner). Tunnel chính thức chưa tích hợp; rate-limit
API chưa dùng — `cwl usage` chỉ in URL cài đặt; chỉ `--open` mới mở browser.

License: MIT (`LICENSE`); thành phần bên thứ ba: `THIRD_PARTY_NOTICES.md`.

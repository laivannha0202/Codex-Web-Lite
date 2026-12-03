# Báo cáo nghiệm thu — tuyến ChatGPT Plan chính thức (SIWC)

Ngày: 2026-12-03. Nhánh: `feature/chatgpt-plan-provider`.
Host: Windows 10.0.26100 amd64, Go 1.27.4 (module `go 1.25.0`),
`codex-cli 0.173.0-alpha.4.1`, `tunnel-client` 0.0.21.
Binary đo cuối: `bin/cwl.exe`, 12.612.608 bytes, SHA-256
`F0365BF3ABCDC9826D44E3B57834C99754CFE9151482BBDA70392BEB34D57402`.

`PASS` = đã chạy và đạt trong phiên này. `FAIL` = đã chạy và hỏng.
`BLOCKED` = cần tài khoản, quyền hoặc nền tảng không có trên máy này.
`NOT SUPPORTED` = cố ý không làm hoặc chưa triển khai, không giả vờ đã có.

## 1. Tóm tắt

Đã thêm tuyến thứ ba, tách biệt hoàn toàn với hai tuyến cũ:

- `internal/chatgptplan`: OAuth + PKCE theo SIWC, xác minh ID token bằng
  `go-oidc` (JWKS, issuer, audience, expiry, nonce, subject), lưu grant theo
  từng tài khoản trong keystore HĐH, refresh có khoá liên tiến trình và xoay
  refresh token, thu hồi qua `revocation_endpoint` của discovery.
- Proxy loopback `127.0.0.1:8768` chỉ phục vụ `/v1/models` và `/v1/responses`;
  ép `store:false`, `stream:true`, từ chối `previous_response_id`, chỉ chấp nhận
  model có trong catalog của tài khoản, refresh một lần khi upstream trả 401.
- `cwl plan login/logout/status/list/use/models/infer/serve/codex/install/
  uninstall/app-server`; profile Codex riêng `cwl-plan`, catalog ghép với
  catalog bundled của Codex, ba subagent TOML độc lập.
- Codex ở đường mặc định chỉ nhận bearer loopback `CWL_PLAN_LOCAL_TOKEN`;
  access/refresh/ID token không đi vào argv, log, môi trường Codex hay tool shell.
  Đường nâng cao `cwl plan app-server` là ngoại lệ có tài liệu: chỉ tiến trình
  app-server nhận `ACCESS_TOKEN`, shell policy loại biến dạng token.

Port được chọn để không đụng tuyến Web: provider `8766`, harness MCP `8767`,
plan proxy `8768`.

## 2. Ma trận PASS / FAIL / BLOCKED / NOT SUPPORTED

| # | Hạng mục | Kết quả | Bằng chứng |
|---|---|---|---|
| 2.1 | OAuth + PKCE + state/nonce dùng một lần | PASS | `internal/chatgptplan/signin_test.go`, `auth_test.go`: state sai, code dùng lại, nonce sai, thiếu scope đều bị từ chối |
| 2.2 | Xác minh ID token bằng JWKS/issuer/audience/expiry/nonce/subject | PASS | `oidc_test.go`: token giả và sai audience bị từ chối; không decode JWT thô |
| 2.3 | Dynamic registration + host ID ổn định + tái dùng issued client ID | PASS (local) | `auth_test.go`, `store_test.go`; consent thật vẫn BLOCKED |
| 2.4 | Grant mã hoá theo từng tài khoản, metadata không chứa token | PASS | `store_test.go`: một record `plan-account-<label>` trong vault; `accounts.json` chỉ có label/email/subject/client/host/expiry |
| 2.5 | Refresh xoay token, lưu trước khi dùng, khoá liên tiến trình | PASS | `TestEnsureGrantRefreshesBeforeExpiry` (lưu record xoay trước khi trả), `TestEnsureGrantRefreshIsSerialized` (hai store cùng thư mục, một refresh), `TestRefreshKeepsScopeAndTokenWhenOmitted` |
| 2.6 | Scope gate `chatgpt.tokens.use.direct` | PASS | `TestExchangeKeepsIdentityWithoutPlanScope`, `TestEnsureGrantRefusesDisabledPlan`, `TestEnsureGrantRefusesDowngradedRefresh`: login danh tính vẫn hợp lệ, refresh làm mất scope cũng bị từ chối và metadata được cập nhật |
| 2.7 | `/models` thật của tài khoản, lọc `visibility=list`, giữ thứ tự | PASS (local) | `TestModelsAndStream`: bỏ model `hide`, bỏ trùng, giữ thứ tự, từ chối model không có trong danh sách; danh sách rỗng là lỗi, không bịa catalog |
| 2.8 | Proxy loopback, bearer constant-time, ép `store:false`/`stream:true`, từ chối `previous_response_id`, SSE flush, refresh một lần khi 401 | PASS | `proxy_test.go`, `client_test.go` |
| 2.9 | Chỉ `response.completed` là thành công; `response.failed`/`incomplete`/`error` là lỗi cuối | PASS | `client_test.go`; lỗi quota đến sau khi stream bắt đầu không bị thử lại sang model/account khác |
| 2.10 | Thu hồi qua discovery `revocation_endpoint`, retry 5xx, vẫn xoá local khi remote không xác nhận | PASS (local) | `revoke_test.go`; cảnh báo được in ra |
| 2.11 | Profile Codex riêng, catalog ghép capability bundled | PASS | `codex_test.go`, `TestCatalogMergesBundledCapabilities`; giữ `multi_agent_version`, tool mode, reasoning levels thật |
| 2.12 | Ba subagent TOML được Codex thật nhận | PASS | `TestCodexConsumesPlanProxy` chụp request thật và thấy `cwl_architect`, `cwl_developer`, `cwl_reviewer` |
| 2.13 | Codex thật chạy qua proxy thật, đọc SSE | PASS (mock upstream) | `CWL_CODEX_SMOKE=1 CWL_CODEX_BIN=<codex> go test ./internal/chatgptplan -run CodexConsumes`; in `MOCK_PLAN_OK`; dùng row bundled `gpt-6.2-sol` (code-mode + responses-lite) |
| 2.14 | Cài/gỡ profile, catalog, agent offline | PASS | `internal/cli/plan_install_test.go`; chỉ xoá file có marker `Written by cwl`, từ chối profile lạ |
| 2.15 | Token không rò sang Codex/tool ở đường proxy | PASS | `TestCodexEnvCarriesOnlyLoopbackToken`; allowlist env + `CWL_PLAN_LOCAL_TOKEN` |
| 2.16 | Tunnel runtime key lưu vault, đọc từ stdin, không echo | PASS (local) | `internal/cli/tunnel_key_test.go`; `CONTROL_PLANE_API_KEY` vẫn thắng |
| 2.17 | MXC permission profile qua file + `CODEX_HOME` riêng | PASS | `internal/proc/sandbox_test.go`; inline `-c permissions…` bị Codex 0.173 từ chối |
| 2.18 | Tìm Codex trong WindowsApps bằng registry | PASS | `internal/integration/appPackages_windows.go`; `cwl plan status` thấy `codex-cli 0.173.0-alpha.4.1` |
| 2.19 | Toàn bộ test | PASS | `go test ./... -count=1`: tất cả package `ok` |
| 2.20 | Race detector | PASS | `CGO_ENABLED=1 go test -race ./... -count=1`: tất cả package `ok` |
| 2.21 | Fuzz ngắn | PASS | `FuzzPatchPaths` 548.794 execs; `FuzzReadFileWindow` 64.039 execs; không crash |
| 2.22 | Cross-build `CGO_ENABLED=0` | PASS | linux/amd64, darwin/arm64, windows/arm64 đều exit 0 |
| 2.23 | `go build -trimpath`, `mcp-probe`, HTTP smoke | PASS | binary ở trên; probe 19 tool (14 read-only); `/healthz` 200, `POST /mcp` không bearer 401 |
| 2.24 | `cwl plan status` offline | PASS | JSON có `proxy_addr=127.0.0.1:8768`, `has_account=false`, không in token |
| 2.25 | `cwl plan install` khi chưa login | PASS (fail closed) | exit 1, in `run: cwl plan login`, không ghi file |
| 2.26 | Consent OAuth thật | BLOCKED | cần operator bấm đồng ý trong trình duyệt; phiên này không thực hiện |
| 2.27 | Entitlement plan thật + `/models` thật | BLOCKED | cần tài khoản/workspace có quyền; chưa có token trên máy |
| 2.28 | Suy luận plan thật | BLOCKED | chưa có token; smoke dùng mock upstream có nhãn rõ |
| 2.29 | Subagent thật trên model plan | BLOCKED | phụ thuộc suy luận thật |
| 2.30 | Secure MCP Tunnel thật (control-plane poll) | BLOCKED | cần Platform org, tunnel id, runtime key; key chưa có trong vault |
| 2.31 | Dashboard cho tuyến plan | NOT SUPPORTED | chưa triển khai; tuyến plan hiện là CLI/proxy |
| 2.32 | Tự động điều khiển chatgpt.com / dùng cookie Web | NOT SUPPORTED | `AUTOMATIC_WEB_BACKEND_BLOCKED`; không có DOM automation, cookie extraction hay session reuse |
| 2.33 | Fallback sang API key / tài khoản khác / billing khác | NOT SUPPORTED | không có nhánh fallback; thiếu scope/quota thì báo lỗi |

**FAIL: 0.** Không có hạng mục nào đã chạy mà hỏng.

## 3. So sánh 7 tính năng với `miuuyy/codex-chatgpt-web`

Tham chiếu đọc README/kiến trúc công khai, **không chạy lại** trên máy này.
Đây là hai thiết kế khác nhau: tham chiếu dùng browser automation; `cwl` dùng
OAuth chính thức cho tuyến plan và bàn giao thủ công cho tuyến Web.

| # | Tính năng | `miuuyy/codex-chatgpt-web` | `cwl` | Kết quả |
|---|---|---|---|---|
| 1 | Tự động gửi/nhận trên chatgpt.com | Browser-only tự động | Không làm; `AUTOMATIC_WEB_BACKEND_BLOCKED` | NOT SUPPORTED (cố ý) |
| 2 | Full harness có automation | Browser tự động + MCP tool về task | Handoff thủ công + `internal/harness`; không tự động điều khiển Web | PASS (harness) / BLOCKED (automation) |
| 3 | Zero Risk (dán tay) | Prompt dán tay, xác nhận Sent | `cwl web claim/push/finish`; harness thì `task_context`/`task_deliver` | PASS |
| 4 | Model picker theo tài khoản | Đọc model từ Web session | SIWC `/models` thật + catalog Codex; không bịa model | PASS (code/local) / BLOCKED (live) |
| 5 | Full harness qua `tunnel-client` chính thức | Có | Có; key lưu vault, argv không chứa secret | PASS (offline) / BLOCKED (live poll) |
| 6 | Subagent | Compatibility V1 và Native | Codex native + 3 agent TOML; catalog giữ `multi_agent_version` | PASS (offline, Codex thật + mock upstream) |
| 7 | Đóng gói đa nền tảng | Windows/macOS/Linux installer | Windows runtime; Linux/macOS cross-build | PASS (Windows/build) / BLOCKED (runtime khác) |

Điểm khác biệt cốt lõi: tham chiếu tái sử dụng phiên ChatGPT Web và điều khiển
DOM; `cwl` không làm vậy. Tuyến plan của `cwl` là OAuth + PKCE chính thức, còn
tuyến Web vẫn là bàn giao thủ công có nhãn rõ.

## 4. Việc còn lại

1. Chạy `cwl plan login` trên tài khoản thật, xác nhận `plan status` có
   `plan_enabled=true`, rồi `cwl plan models` thấy danh sách thật.
2. Chạy một lượt `cwl plan codex` thật (không mock) và một lượt có
   `spawn_agent` để đóng các dòng BLOCKED 2.26–2.29.
3. Nhập runtime API key thật (`cwl tunnel key set`) và chạy `cwl tunnel` đến
   `ready` với control-plane poll thật để đóng dòng 2.30.
4. (Tùy chọn) Thêm trang dashboard cho tuyến plan; hiện chỉ có CLI/proxy.
5. (Tùy chọn) Chạy runtime Linux/macOS thật; hiện chỉ cross-build.

## 5. Hạn chế còn lại (tiếng Việt)

- **Chưa có bằng chứng live**: mọi dòng OAuth consent, entitlement, `/models`,
  suy luận, subagent và tunnel thật đều `BLOCKED` vì phiên này không có tài
  khoản/quyền. Smoke Codex dùng upstream mock có nhãn, không được tính là PASS live.
- **Không phải browser automation**: tuyến plan không đọc cookie, không điều
  khiển chatgpt.com, không dùng private endpoint. Nếu tài khoản không được cấp
  scope `chatgpt.tokens.use.direct`, login vẫn giữ danh tính nhưng suy luận bị
  từ chối; không có fallback sang API key hay tài khoản khác.
- **Catalog phụ thuộc Codex bundled**: model lạ không có trong catalog bundled
  nhận row bảo thủ (`tool_mode=default`, `multi_agent_version=v2`). Có thể thiếu
  một số tính năng code-mode riêng của model đó; không bịa capability.
- **`cwl plan app-server` là ngoại lệ token**: chỉ tiến trình app-server nhận
  `ACCESS_TOKEN`; shell policy loại biến dạng token, nhưng một app-server bị
  compromise vẫn đọc được grant. Đường mặc định `cwl plan codex` không có ngoại
  lệ này.
- **Proxy loopback không phải ranh giới OS**: tiến trình cùng user đọc được
  vault qua API của HĐH hoặc chạy `cwl plan codex`; bearer loopback bảo vệ khỏi
  process khác user/trang web, không chống lại tài khoản đã bị compromise.
- **Tunnel key**: đã lưu vault và không lộ argv/log, nhưng chưa chứng minh được
  control-plane poll thật; `cwl tunnel` vẫn báo `starting` khi key sai/không có.
- **Dashboard**: chưa có trang plan; trạng thái plan chỉ xem qua CLI.
- **Nền tảng**: Windows là nền tảng đã chạy; Linux/macOS mới cross-build, chưa
  có runtime test.
- **Fuzz/race**: fuzz chỉ chạy ngắn, race cần CGO/gcc; không phải chứng minh
  hình thức.
- **MXC**: read isolation được đo trên host này; nếu MXC không chạy, fallback
  `unelevated` chỉ chặn ghi/mạng, không chặn đọc, và `isolationGate` sẽ từ chối
  lệnh unattended.

## 6. Lệnh kiểm chứng cuối

| Lệnh | Kết quả |
|---|---|
| `gofmt -l .` | không in gì (sạch) |
| `go mod tidy -diff` | exit 0, không diff |
| `go mod verify` | `all modules verified` |
| `go vet ./...` | exit 0 |
| `go test ./... -count=1` | tất cả package `ok` |
| `CGO_ENABLED=1 go test -race ./... -count=1` | tất cả package `ok` |
| `go test ./internal/workspace -run '^$' -fuzz FuzzPatchPaths -fuzztime 5s` | 548.794 execs, PASS |
| `go test ./internal/workspace -run '^$' -fuzz FuzzReadFileWindow -fuzztime 5s` | 64.039 execs, PASS |
| `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...` | exit 0 |
| `CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build ./...` | exit 0 |
| `CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build ./...` | exit 0 |
| `go build -trimpath -ldflags="-s -w" -o bin/cwl.exe ./cmd/cwl` | 12.612.608 bytes, SHA-256 `F036…7402` |
| `cwl mcp-probe --root <temp> --invoke workspace_status` | 19 tool (14 read-only), JSON `ok` |
| `cwl mcp --transport http --addr 127.0.0.1:8791 --root <temp>` + GET `/healthz` + POST `/mcp` | `/healthz` 200; POST không bearer 401 |
| `CWL_CODEX_SMOKE=1 CWL_CODEX_BIN=<codex> go test ./internal/chatgptplan -run CodexConsumes` | PASS, in `MOCK_PLAN_OK` |
| `cwl plan status --json` với `CWL_HOME`/`CODEX_HOME` tạm | `proxy_addr=127.0.0.1:8768`, `has_account=false` |
| `cwl plan install` khi chưa login | exit 1, fail closed |

## 7. Commit / PR đã chuẩn bị

- Nhánh: `feature/chatgpt-plan-provider`.
- Thêm: `internal/chatgptplan/` (auth, client, signin, oidc, revoke, store,
  codex, proxy + test), `internal/cli/plan.go`,
  `internal/cli/plan_install_test.go`, `internal/cli/tunnel_key_test.go`,
  `internal/integration/appPackages_{windows,other}.go`,
  `docs/BAO-CAO-PLAN.md`.
- Sửa: `cmd/cwl/main.go`, `internal/cli/{cli,doctor,tunnel}.go`,
  `internal/tunnel/tunnel.go`, `internal/proc/sandbox.go`,
  `internal/proc/sandbox_test.go`, `internal/workspace/workspace.go`,
  `internal/integration/integrate.go`, `internal/app/runtime.go`,
  `internal/harness/broker_test.go`, `internal/mcpserver/boundary_test.go`,
  `go.mod`, `go.sum`, `README.md`, `PROJECT_SPEC.md`, `AGENTS.md`,
  `docs/{PROGRESS,COMPATIBILITY,SECURITY,INSTALL,UPSTREAM}.md`.
- Không đưa vào commit: `cwl-plan-starter/` (giữ nguyên, chưa track) và
  `bin/cwl.exe` (build artifact đã ignore).
- Tiêu đề commit gợi ý:
  `feat(plan): add official ChatGPT Plan OAuth provider with loopback proxy`.
- PR: mô tả ba tuyến (MCP tool server, Web handoff, plan), nhấn mạnh không có
  browser automation/cookie/API key fallback; liệt kê PASS/BLOCKED đúng như
  bảng trên; nêu rõ live OAuth/entitlement/tunnel cần operator.

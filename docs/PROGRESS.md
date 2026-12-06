# Implementation progress — one install, one command, one policy

## P0 · Claude Gateway launcher và migration Windows · 2026-12-06

- Đã cài shim và EXE Windows x64, cập nhật User PATH, shortcut Desktop và mục Explorer. Gateway kiểm Secure Tunnel cùng danh sách tool MCP trước khi cấp khóa loopback theo phiên.
- Đã xác nhận từ PowerShell và CMD rằng launcher nhận đúng source repo và các dự án thử trên C, D. Thư mục người dùng mở hộp chọn dự án Windows. Thư mục con giữ đúng phạm vi hiện tại và kế thừa giới hạn đã lưu của thư mục cha.
- Đã sao lưu và chuyển dữ liệu thật sang `%LOCALAPPDATA%\GPT Web Gateway`. Secure Tunnel khôi phục được sau cutover, năm Recent Projects cũ còn nguyên và bản gốc được lưu ngoài repo với ACL cũ.
- Yêu cầu từ Claude Code thật đã tới Web handoff qua localhost. Windows Terminal portable đã chạy shim và mở Claude Code. VS Code đã khởi động lại với PATH mới và mở terminal tại repo, còn thiếu lần chạy `claude` trực tiếp trong terminal đó. Trạng thái đăng nhập ChatGPT trong hồ sơ Edge và `task_deliver` từ ChatGPT live còn chờ nghiệm thu. Suy luận Web tự động vẫn `AUTOMATIC_WEB_BACKEND_BLOCKED`. [Báo cáo nghiệm thu](ACCEPTANCE-REPORT.md#p0--launcher-windows-và-migration--2026-12-06).

## Gateway · Claude Code 2.1.337 trong terminal Windows · 2026-12-06

- `-claude-launcher enable|status|disable` quản lý một launcher riêng trong
  PATH người dùng. Đã bật trên máy Windows, dùng lại đúng EXE Claude Code có
  Authenticode hợp lệ, cấu hình tunnel và Go root từ shortcut hiện có. Không
  tải lại Claude Code hay đổi cấu hình cá nhân.
- Đã kiểm thử trực tiếp qua PowerShell và CMD. Lệnh `claude` cold-start Gateway
  và tunnel đã lưu. Phiên thử CMD đi tới ô nhập mà không có màn hình đăng nhập,
  dùng đúng thư mục đang mở và tạo lượt trong Web handoff. Phiên có khóa
  loopback tạm, mặc định Full Autonomous trong Gateway với AppContainer.
- Kiểm thử fixture xác nhận `task_deliver` hoàn tất đúng Messages SSE và
  thu hồi khóa khi đóng phiên. Chưa xác minh lượt connector ChatGPT thật trả
  kết quả về Claude Code. Web tự động vẫn `AUTOMATIC_WEB_BACKEND_BLOCKED`.
  Xem [nghiệm thu](ACCEPTANCE-REPORT.md#launcher-claude-code-21337-trên-windows--2026-12-06).

## Gateway V9 · Nghiệm thu tiếp từ `35b7131`

- GitHub xác nhận nhánh [review/v9-preview](https://github.com/laivannha0202/Codex-Web-Lite/tree/review/v9-preview)
  trỏ tới `35b71312577e40481d13303d7b41bd361c3f6bb2`. EXE tại shortcut khớp
  manifest của commit này.
- Chuẩn bị dự án Go bốn file trong `.tmp/v9-live-stock-35b7131`. Hai test
  baseline thất bại đúng dự kiến. Gateway chuyển sang `manual_handoff` và đã
  khởi động Claude Code cùng tunnel. Để ghi kết quả live, cần lượt gọi từ
  chat có app Codex Web Lite, marker `V9-STOCK-35B7131` trong đúng cửa sổ
  Claude Code và hậu kiểm stock test gốc.
- Đối chiếu lại profile Open Project và [các khả năng upstream](V5-FEATURE-PARITY.md).
  [Điều kiện Automatic Web](UPSTREAM.md#gateway-v9-follow-up-at-35b7131)
  vẫn thiếu quyền và hợp đồng tích hợp theo lượt từ OpenAI.

## Gateway V9 preview · 2026-12-06

- **Open Project** và **Recent Projects** dùng Full Autonomous nếu chưa có
  hạn chế đã lưu. Policy cũ và giới hạn ghi/chạy của workspace chính xác
  vẫn được giữ. Phạm vi của từng phiên và khóa loopback tiếp tục tách riêng.
  Diagnostics giữ trang quản trị. Có thể dừng riêng một dự án mà không hủy
  lượt của dự án khác.
- Launcher terminal không để khóa kế thừa tự chọn luồng Claude cũ. Dò Claude
  qua các mục PATH tuyệt đối theo thứ tự, vẫn kiểm chữ ký và phiên bản.
  AppContainer kiểm giới hạn snapshot trước khi đọc cả thư mục và kiểm hủy
  trong lúc sao chép file. Không thêm toolchain hay endpoint suy luận.
- Bản thử chạy trên Windows x64. [Ma trận nghiệm thu V9](ACCEPTANCE-REPORT.md#gateway-v9)
  tách fixture local khỏi hosted. Automatic Web, Automatic Prompt Transfer
  và Golden Live vẫn BLOCKED. Không sửa thông tin đăng nhập hay đổi provider.

## Gateway V8 · 2026-12-06

- Open Project gọi Windows Folder Picker, lưu Recent Projects và dùng đúng
  thư mục đã chọn. Explorer và launcher dòng lệnh chuyển yêu cầu tới instance
  đã xác thực dùng cùng data directory. Phiên Claude Code có profile và khóa
  loopback riêng. Stop All Tasks hủy lượt, khóa phiên và cây tiến trình.
- Gateway đã tải, kiểm tra SHA-256 và Authenticode, cài Claude Code Windows
  x64 `2.1.332` khi mở dự án từ Gateway dùng shortcut Desktop. Hai console
  Claude Code đã chạy đồng thời cho hai dự án trống trên C: và D:. Folder Picker,
  Recent Projects và Stop All Tasks đã chạy với console thật. Kho bí mật DPAPI
  và cấu hình Secure Tunnel dùng cơ chế hiện có. Khôi phục có thể tải lại bản
  tunnel-client đã ghim nếu bản thực thi bị thiếu hoặc sai checksum.
- Chọn một execution policy cho các phiên mới trong Settings. Open Project
  áp dụng quyền lên đúng thư mục được chọn. AppContainer xử lý các thao tác
  shell, build và test khác mức quyền của Claude Code native trên Windows.
- Automatic Web Inference và Golden Live vẫn BLOCKED. Tiếp tục nghiệm thu ở
  cuộc trò chuyện ChatGPT có app và đối chiếu receipt qua tunnel.
  [Ma trận Windows](ACCEPTANCE-REPORT.md#gateway-v8).

## Gateway Full Autonomous · 2026-12-06

- Chế độ Read Only, Manual Approval và Full Autonomous được lưu theo
  workspace. Secure MCP và Workspace Harness dùng policy gắn với lượt.
  Full Autonomous bỏ hàng chờ Gateway đối với thao tác được cấp quyền.
- Dashboard mở lại workspace đã lưu, cập nhật trạng thái tunnel, handoff và
  hoạt động MCP. Đổi hoặc thu hồi quyền hủy lượt cũ. Stop All Tasks hủy cả
  fixture đang hoạt động.
- Bản EXE phát hành khớp SHA-256. Shortcut Desktop dùng lại đối số và dữ liệu
  hiện có. Khi mở từ shortcut, tunnel thật tự phục hồi với liveness 200,
  readiness 200 và active polling.
- Bước tiếp theo cho live là chọn fixture Full Autonomous trong Dashboard và
  gọi plugin hiện có từ ChatGPT Web. Đối chiếu file và output của sáu công cụ
  ghi/chạy trước khi đánh dấu PASS-LIVE. Tuyến suy luận tự động và Golden Live
  vẫn BLOCKED. [Bằng chứng và giới hạn](ACCEPTANCE-REPORT.md#gateway-full-autonomous).

## Gateway P0 Secure MCP Tunnel · 2026-12-06

Windows x64 Dashboard quản lý official tunnel-client, DPAPI, Connect,
Disconnect, Verify Runtime và fixture ChatGPT với receipt từng tool.
Gateway dùng loopback riêng và các phê duyệt/AppContainer hiện có.
Shortcut Desktop đã khởi động Gateway sau khi dừng phiên cũ. Tunnel thật
đạt Read, Use và active polling. Từ `0582aa0`, Verify Runtime giữ lượt
còn hạn và cấp workspace, challenge, `turn` mới khi lượt cũ hết hiệu lực.
Dashboard tách catalog qua tunnel, lượt đọc thành công qua tunnel và đối
chiếu `PASS-LIVE`. Mốc tiếp theo là Refresh plugin hiện có nếu schema lệch,
rồi thử `read_file` trên ChatGPT Web. EXE thử riêng đã qua AppContainer smoke.
Đóng gói phát hành và cập nhật GitHub chờ người vận hành xác nhận.
[Hướng dẫn](V5-USER-GUIDE.md#mcp--secure-tunnel) ·
[Nghiệm thu](ACCEPTANCE-REPORT.md#gateway-p0-secure-mcp-tunnel).

## Standalone Gateway V6 · 2026-12-06

Default startup opens the Dashboard for ChatGPT Web and reports
`AUTOMATIC_WEB_BACKEND_BLOCKED`. Verified the packaged Windows x64 EXE, the
manual workspace harness approval flow, and a real Claude Code client with
an explicitly scripted provider. Live Web inference and the Golden run
remain blocked on an authorized integration. [Gateway progress](V5-PROGRESS.md)
· [Resume](V5-RESUME.md) · [Acceptance evidence](V5-ACCEPTANCE-REPORT.md).

The follow-up verified scoped API keys across restarts, access to independent
roots in concurrent MCP turns, per-root write permission, explicit create-only
files, and duplicate mutation refusal before Dashboard approval. The Windows
command sandbox gate and live inference remain open.

The final technical gate records dedicated interactive Edge profile startup,
offline package install/update/rollback/uninstall, Claude Code fixture resume,
foreground subagents and manual compaction,
and Windows process-tree measurements. See the [final upstream comparison](V5-UPSTREAM-AUDIT.md#đối-chiếu-cuối-theo-cây-source-v621)
and [acceptance evidence](V5-ACCEPTANCE-REPORT.md).

The `7eb9d37` follow-up verified scoped AppContainer shell/build/test fixtures
and Job Object cleanup on Windows 11. The production shell gate remains open.
The rebuilt package and stream, admin session and rollback regressions passed.
See the [updated checkpoint](V5-RESUME.md).

The `3b05184` follow-up adds opt-in AppContainer commands to the packaged
Gateway's workspace MCP broker and records operator-confirmed Web login and
session persistence. Web inference still requires an OpenAI-authorized
integration. See the [Gateway acceptance report](V5-ACCEPTANCE-REPORT.md).

## V10 RC · 2026-12-03

Branch `codex/v10-runtime-hardening`, base `ece95d4`, build `0.6.2-rc.1`.
Plan proxy uses grant-bound catalog caching, validates SSE completion, carries
HTTP refusal details, bounds concurrent turns and keeps OAuth tokens out of
Codex app-server. The new smoke paths exercise native Codex and isolated
profile installation. [Acceptance report](ACCEPTANCE-REPORT.md) records the
current gate status. Continue with authorized Plan live coding, then
connector/tunnel, Desktop, native runtime on other platforms and full installer.
Web Direct remains `AUTOMATIC_WEB_BACKEND_BLOCKED`.

Status: the everyday surface is **one installer, one dashboard, one provider**.
`cwl install` copies the release into `%LOCALAPPDATA%\Programs\CodexWebLite`;
`cwl.exe` with no arguments opens the dashboard and never installs itself, so a
stray test binary cannot overwrite a working install; `cwl install --check`
compares the installed file with the binary it is running. The same install writes
the `cwl` profile and model
catalog, creates `cwl`, `codex` and `codex-native` launchers, and prepends its `bin` to
the user PATH with a `WM_SETTINGCHANGE` broadcast. In any project directory
`codex` starts native Codex directly on the cwl profile — no shim between the
shell and Codex — and `codex-native` stays the untouched original; the runtime
(`cwl up`) is a separate supervised process, so a crash in one is not a crash in
the other. Every Codex turn is a ChatGPT Web handoff: cwl renders the
turn, the operator pastes it into their own conversation, and the conversation
finishes the turn itself — `task_context` reads the exact turn and
`task_deliver` pushes the answer back into the same Codex task, so no
`cwl web claim/push/finish` is needed with the harness on. The `cwl` connector is installed once:
its tool catalog (`ToolCatalogVersion = "1"`) and its bearer are fixed for the
whole process, and each turn is named by the secret `turn` argument printed in
that turn's own prompt. A ChatGPT connector cannot set `Authorization` from a
prompt, so a per-turn bearer was the defect this replaces. No inference, no OpenAI or Codex
credential, no browser automation.

**MCP Events is removed, not switched off.** `internal/events`, `cwl events`,
`cwl connector`, the per-turn capability grant and the `task.ready` publication
no longer exist in this build: the server advertises no `events` capability and
no Work chat can subscribe. The supported Web route is the handoff the operator
pastes into their own conversation, and `cwl web claim|push|finish` stays the
labelled manual fallback. Driving a browser into chatgpt.com is still refused
(`AUTOMATIC_WEB_BACKEND_BLOCKED`).

The execution policy collapsed to one setting (`read-only`, `manual`,
`autonomous`) shared by the provider, the harness broker and the workspace, so
the dashboard cannot show one thing while another enforces a different one.
The dashboard is three pages: overview, settings, logs.

**Update 2026-12-01 (STABILIZE-2):** read isolation is enforced, not blocked.
`proc.Sandbox` probes the `mxc` backend first (`windows.sandbox="mxc"`,
`windows.allow_mxc=true`, one inline `default_permissions="cwl"` profile with
`:root` read, workspace/cache write and `Deny` entries) and measures a refused
read of a sentinel written there. Rows that describe reads as unconfined belong
to the legacy `unelevated` backend, which remains the fallback.
**Update 2026-12-01 (STABILIZE-3):** the resume path and the automatic path
stopped contradicting each other.
- Continuity: a turn carrying `previous_response_id` is rendered with the
  conversation that response answered (`internal/localapi/store.go`, bounded
  in-memory, 64 threads / 400 items / 8 MiB), so Codex's delta turns no longer
  reach ChatGPT as an orphan message. Unknown id = no context, never an error.
  `TestDeltaTurnCarriesPriorConversation`.
- Unattended exec is fail-closed: `workspace.Policy.ExecRequiresIsolation` plus
  `mcpserver.isolationGate` refuse a trusted or remembered command on a host
  whose sandbox has no read isolation. `TestUnattendedExecNeedsReadIsolation`.
- MCP Events is gone (2026-12-01): the package, both CLI commands and the
  capability grant are deleted, so there is no flag left to leave in the wrong
  state. `PROVIDER-4` still describes the turn itself, which is unchanged.
- `cwl ui` opens a WebView2 window (`internal/host`, Windows) and falls back to
  the browser elsewhere; either way the one-time `?t=` link and the bearer are
  unchanged.
- `loopnet` splits `SO_EXCLUSIVEADDRUSE` behind `//go:build windows`, so
  `GOOS=linux` and `GOOS=darwin` builds compile.

## Resume instructions

Read `AGENTS.md`, `PROJECT_SPEC.md` (v8.0), `docs/COMPATIBILITY.md` §B/§B3/§B4,
then this file. The Web provider package is `internal/localapi` (`discover.go` =
two fixed slugs, `jobs.go` = task board, `engine.go` = Responses surface + control
plane, `token.go` = profile + bearer). The plan provider package is
`internal/chatgptplan` (`signin.go` = OAuth + PKCE, `oidc.go` = JWKS verification,
`store.go` = per-account encrypted grants + refresh lock, `proxy.go` = loopback
Responses proxy, `codex.go` = profile/catalog/agents, `revoke.go` = discovery
revocation). `internal/harness` is the opt-in broker that gives the Web
conversation the native tools. The product path is `cmd/cwl` → `internal/cli` →
`internal/mcpserver` + `internal/workspace` + `internal/tunnel` + `internal/proc`.
`internal/localapi` and `internal/chatgptplan` stay unreachable from the tool
packages, and `TestMCPPathHasNoInferenceOrCredentials` proves the tool server
holds no model client. `cmd/cwl` is the composition root and reaches both
providers.

## Phase table

| Phase | State | Evidence |
|---|---|---|
| MCP-1 MCP server + tool engine | DONE | `internal/mcpserver` (19 tools, 2 resources, 3 prompts), `internal/workspace` on `os.Root` |
| MCP-2a Zero inference in the binary | DONE | legacy packages `git rm`-ed from `main`; `go list -deps ./cmd/cwl` shows only `internal/{config,security,proc,workspace,mcpserver,tunnel,cli}`; boundary test green |
| MCP-2b Process extraction | DONE | `internal/proc`: tree kill (job object / process group), bounded stderr, `ChildEnv` allowlist |
| MCP-2c Per-action approval | DONE | two channels: SEP-2322 `inputRequests` with a `requestState` digest bound to the operation's arguments for elicitation-capable clients; local console approval (`internal/approval`; `CONIN$` on Windows, `/dev/tty` elsewhere; single-use 12-hex ids, 100 s window, `y <id>` / `n <id>`) for clients without the capability, which is the live ChatGPT Web case. No console, timeout, cancellation, replay or mismatched state ⇒ `isError`, no side effect. No tool exposes an approval |
| MCP-2d HTTP hardened | DONE | loopback-only, constant-time bearer, 16 MiB body cap, header/idle timeouts, `/healthz` without secrets |
| MCP-2e Official tunnel integration | DONE (offline) | `internal/tunnel`: discovery, secret-free argv (`env:`/`file:`), `doctor`, health/ready split, restart backoff, token file removed at exit; proven with a Go-built fake client |
| MCP-2f CLI | DONE | `install`, `uninstall`, `setup`, `mcp`, `mcp-probe`, `tunnel`, `doctor`, `provider`, `web`, `codex`, `version`, `help` in `internal/cli` |
| MCP-2g Verification | DONE (offline) | commands and exit codes below |
| MCP-2h Docs | DONE | this file, `PROJECT_SPEC.md` v4.0, `README.md`, `docs/{COMPATIBILITY,SECURITY,INSTALL,BENCHMARK,UPSTREAM}.md`, `THIRD_PARTY_NOTICES.md`, CI |
| PROVIDER-1 Native Codex provider | DONE (protocol PASS, inference BLOCKED) | `internal/localapi` (discover, convert, engine, catalog, token, transport), `internal/integration` (one-file profile), `cmd/cwl provider|codex`, dashboard Provider/Codex pages; real `codex-cli 0.171.0-alpha.13.2` completed a text turn and an `exec_command` round trip against it — upstream was a **labelled stub**, no LM Studio/Ollama on this host |
| PROVIDER-2 account-signed hosted inference | REMOVED | the OAuth account client (`siwc.go`) and the API forward were deleted with their tests; no hosted inference path remains |
| PROVIDER-3 ChatGPT Web handoff provider | DONE (protocol PASS, manual step by design) | `internal/localapi`: `jobs.go` (task board with `ClaimTTL`/`TaskTTL`, answer cap, once-only finish, replay refusal), `engine.go` (Responses surface emitting message and `function_call` items, SSE + buffered, `/control/{tasks,claim,push,finish,cancel}`, `/prompt/{id}`, `/healthz` with `inference:"none"`), `discover.go` (two fixed slugs); `internal/cli/web.go` (`tasks`, `claim`, `push`, `finish`, `cancel`, `harness …`); dashboard Provider page rewritten to the task queue with claim/cancel; tests in `internal/localapi/provider_test.go` |
| PROVIDER-3 Full Harness broker | DONE (protocol PASS, tool execution opt-in) | `internal/harness`: one turn handle per task (`MintTurn`, 15 min, dies on delivery), an in-memory MCP session on the same 19 tools for the harness path, workspace resolved per turn against the trusted roots, mutation replay refused, every write/command answered through `/harness/approval`; tests in `internal/harness/{broker,task}_test.go` |
| CONNECTOR-1 stable connector catalog | DONE (offline + loopback) | `internal/mcpserver/conn.go`: `NewConnServer` advertises one fixed 18-tool catalog (`ToolCatalogVersion "1"`) resolved from the secret `turn` argument; `internal/mcpserver/turn.go` (handle → task/root/policy, workspace opened per call); `internal/app/mcp.go` serves that one server behind the one saved bearer; `TestConnectorTurnHandleEndToEnd` proves a call with no handle is refused, the turn's write lands in its own root, a command runs inside the Codex sandbox and cannot write outside its root or read the install's state, and `task_deliver` completes the Codex turn |
| PRODUCT-1 one install, one command | DONE | `internal/integration/install.go` (`InstallSelf`, copies with SHA-256 compare, `State.CWL`), `global.go` (`InstallGlobal`, `cwl.cmd`, `codex.cmd`, `codex-native.cmd`, `legacyBin` cleanup, `installPATH`/`uninstallPATH` test seams), `path_reg_windows.go` (prepended entry + `WM_SETTINGCHANGE`), `internal/cli/install.go` (`install`, `--check`, `uninstall`, PASS/FAIL lines), `internal/app/runtime.go` (`EnsureProvider`, detached spawn), `codex.command` (`-p cwl` only for sessions), `Discover` skips cwl's own shim |
| PRODUCT-2 one execution policy | DONE | `config.SettingsVersion = 5`; old write/exec checkboxes migrate into `PolicyManual` and are never written again; `Provider.AllowWrite/AllowExec`; `mcpserver.Trust` (`Trusted`, `Remembered`, `Remember`) asks once per tool under `manual`, never under `autonomous` |
| PRODUCT-3 dashboard three pages | DONE | `web/index.html`, `app.js`, `style.css`: overview cards, sessions (Codex's own directory), task table with claim/cancel, approvals box, wizard, settings (policy, roots, provider, Codex, diagnostics, optional tunnel), logs with search/filter/export; SSE carries `status`, `provider`, `logs` events |
| SANDBOX-1 unattended commands inside real containment | DONE (local proof) | `internal/proc/sandbox.go` (`Sandbox.Detect/Command/Env`, `codex sandbox -c windows.sandbox="unelevated"`), `workspace.Policy{Sandbox,Home}`, `mcpserver.Trust.Contained`, `harness.Options{CodexBin,Home}`. Measured on this host: write inside root allowed; write to `D:\tmp\sbxout.txt` and `%APPDATA%\cwl\pwn.txt` → `Access is denied.`; `Invoke-WebRequest` → `WebException`; child write outside → blocked; `go build` + `go test` inside the sandbox with `GOCACHE=<root>\.cwl-cache` → exit 0. Consent is `Trusted && (!command || Contained)`. Read restriction NOT claimed (`deny_read` ineffective in `unelevated`; `elevated` needs admin). Tests: `TestSandboxConfinesACommand`, `TestSandboxBuildsAndTests`, `TestTrustedCommandNeedsContainment`, `TestRunAsksWhenNothingContainsIt`, `TestConnectorTurnHandleEndToEnd` |
| PRODUCT-4 harness round trip in the provider | DONE | when the broker is on, `engine.go` runs the Web conversation's tool call itself (`Grant` per task, `cwl_` prefix, `WorkspaceOf`) and pushes the result back into the same task; text that arrives with a `tool_call` is marked delivered so rounds never replay |
| MCP-4 Live discovery fix | DONE (offline + real tunnel-client dev proxy) | stateless Streamable HTTP; `server/discover`, sessionless `tools/list`, `tools/call` all succeed through the real dispatcher (`TestStatelessTunnelDiscoverySequence`); ChatGPT connector gate still BLOCKED on the operator |
| PLAN-1 official SIWC plan provider | DONE (code + offline/mock PASS, live account BLOCKED) | `internal/chatgptplan`: dynamic registration + PKCE + state/nonce, `go-oidc` JWKS/issuer/audience/expiry/nonce/subject, encrypted per-account grant, cross-process refresh lock with rotation, discovery `revocation_endpoint`, account `/models` filter, loopback Responses proxy forcing `store:false`/`stream:true`, one 401 refresh retry, terminal `response.*` handling; `cwl plan login/logout/status/list/use/models/infer/serve/codex/install/uninstall/app-server`; profile + merged catalog + three standalone agent TOMLs; real `codex-cli 0.173.0-alpha.4.1` consumed a streamed mock upstream through the real proxy (`TestCodexConsumesPlanProxy`) |
| TUNNEL-2 vault-backed runtime key | DONE | `internal/tunnel.VaultKey`, `cwl tunnel key set|status|forget` (stdin, no echo), `CONTROL_PLANE_API_KEY` still wins, `cwl doctor` reports the saved source without printing it (`TestTunnelKeyVaultRoundTrip`) |

## Current environment

- Windows 10.0.26100 amd64; Go 1.27.4 at `D:\tools\go\bin\go.exe` (not on PATH)
- mingw-w64 gcc 16.2.0 at `D:\tools\mingw\mingw64\bin\gcc.exe` (race gate only)
- Direct modules: `github.com/modelcontextprotocol/go-sdk` v1.8.0,
  `github.com/coreos/go-oidc/v3` v3.16.0 (pinned transitive
  `github.com/go-jose/go-jose/v4` v4.1.3); `go mod verify` clean
- `tunnel-client` v0.0.21 (`714f2d6`) installed at
  `%LOCALAPPDATA%\Programs\tunnel-client\`; SHA-256 of the release zip matches
  `SHA256SUMS.txt`; `--version` and `doctor --explain` run clean
- Test workspace: `%LOCALAPPDATA%\cwl-testws` (read-only run, no real project)
- Codex CLI used for the plan profile/smoke:
  `codex-cli 0.173.0-alpha.4.1` at
  `C:\Program Files\WindowsApps\OpenAI.Codex_26.1123.12889.0_x64__2p2nqsd0c76g0\app\resources\codex.exe`
  (not on PATH; discovered through the per-user package registry because
  `WindowsApps` refuses directory enumeration)
- No Platform org/tunnel id and no runtime key on this host; no ChatGPT plan
  OAuth consent was performed, so no live token, entitlement or model list exists
  here

## Execution log (PRODUCT session: install, policy, dashboard, real Codex turn)

| # | Action | Command | Result |
|---|---|---|---|
| P1 | Install for real | `bin\cwl.exe install` | `0`; `cwl.exe` copied to `%LOCALAPPDATA%\Programs\CodexWebLite`; `config.toml` marker, `codex-catalog.json` (2 cwl rows + 5 native rows merged) |
| P2 | Launchers | `where cwl`, `where codex`, `where codex-native` in a fresh PowerShell 5.1 and a fresh `cmd.exe`, then `cwl version`/`cwl help`/`cwl <unknown>` and `codex-native --version` | all three resolve in both shells; `cwl` exit `0` on a real subcommand and `2` on an unknown one (arguments forwarded verbatim); `codex-native --version` prints `codex-cli 0.172.0`; `cwl install --check` six PASS after the repair. The cwl launcher was the gap: PATH holds only `bin` while `cwl.exe` lives in the install root, so before this slice `cwl` was not a command at all in a new shell |
| P3 | PATH precedence | `[Environment]::GetEnvironmentVariable('PATH','User')` | cwl `bin` is first, the stale `%APPDATA%\Programs\cwl\bin` is gone; without prepending, the OpenAI `bin` would win and `codex` would run the native binary |
| P4 | Recursion guard | `codex --version` from a shim-first PATH | `Discover` found cwl's own `codex.cmd`; it now skips its own `bin` and uses the recorded native path |
| P5 | Real Codex turn | `cwl codex launch exec --skip-git-repo-check "Ghi done.txt mot dong: cwl e2e ok"` in `D:\Code\cwl-e2e` | task registered with that workspace; three defects found and fixed (see P6) |
| P6 | Defects found by the live turn | `engine.go`, `jobs.go` | harness calls were echoed to Codex as `cwl_write_file` (`unsupported call`) → provider now runs them itself; per-response text index went negative after a tool round (`slice bounds out of range [1:0]` panic) → `Texts` marks delivered; `EnsureProvider` made `codex --version` block → skipped for meta commands |
| P7 | Round trip proof | `cwl web push <id> --json '{"kind":"tool_call",…write_file…}'`, then `--text …`, `cwl web finish <id>` | `done.txt` = 11 bytes in the project directory, tool result back in the next prompt, `exit=0`, no `Reconnecting`, no panic |
| P8 | Dashboard in a real browser | Chromium tab on `127.0.0.1:8799` | overview/ settings/ logs render, policy radio round-trips to the provider state, trusted root `D:\Code` listed, launcher `đã cài`, no console error |
| P9 | Gates | `gofmt -l .`, `go mod tidy -diff`, `go mod verify`, `go vet ./...`, `go test -count=1 ./...`, `CGO_ENABLED=1 go test -race ./internal/{app,localapi,harness}`, `FuzzPatchPaths` 5 s, `FuzzReadWindow` 5 s, `CGO_ENABLED=0` builds for linux/amd64 and darwin/arm64, `go build -trimpath -ldflags="-s -w"` | clean; `bin\cwl.exe` 11,168,768 bytes, SHA-256 `35ad5c02…d5e167` |

## Execution log (PROVIDER-3: ChatGPT Web handoff provider, this session)

| # | Action | Command | Result |
|---|---|---|---|
| R1 | Delete the account-signed route | `git rm internal/localapi/siwc.go`, `rm internal/localapi/provider_test.go`, `rm internal/app/account.go` | OAuth client, JWKS, refresh, hosted-API forward and its tests are gone; `grep -ri siwc` over `internal`/`cmd` is empty |
| R2 | Task board | `TestTextHandoffRoundTrip`, `TestPushAfterFinishIsRefused`, `TestParsePieceRejectsEmptyAndMultiCall` | one turn ⇒ one task ⇒ one answer; a finished task refuses later pushes; an empty turn is not an answer |
| R3 | Tool round trip | `TestToolCallBecomesAFunctionCall` | `tool_call` from the conversation becomes a native `function_call` item; the second turn's prompt carries `[tool result from my machine]` |
| R4 | Honesty | `TestEmptyAnswerFailsLoudly`, `TestUnknownModelIsRefusedWithTheList`, `TestHealthzReportsNoInference`, `TestEveryRouteNeedsTheProviderBearer` | empty answer ⇒ 503 naming the reason; unknown model ⇒ 400 naming a usable slug; `inference:"none"`; 401 without the bearer |
| R5 | Full Harness broker | `TestBrokerServesTheNativeTools`, `TestCapabilityIsTheGate`, `TestUnadvertisedToolIsRefused`, `TestWritesNeedTheOperator` | 19 tools reachable under a capability; unknown/released capability refused; unadvertised tool refused; write refused until the operator answers, then runs once |
| R6 | Formatting / vet / tests | `gofmt -l .` (empty), `go vet ./...`, `go test -count=1 ./...` | 0 |
| R7 | Dashboard | Provider page rewritten (task queue, claim, emergency stop, harness switches); `internal/dashboard/server_test.go` updated | no sign-in button remains; the page carries no token |

## Execution log (PROVIDER-1, this session)

| # | Action | Command | Exit / result |
|---|---|---|---|
| P1 | gofmt | `gofmt -l .` | 0 — empty after formatting `internal/cli/ui.go` |
| P2 | Tidy | `go mod tidy -diff` | 0 — no diff, still one module |
| P3 | Verify | `go mod verify` | 0 |
| P4 | Vet | `go vet ./...` | 0 |
| P5 | Tests | `go test -count=1 ./...` | 0 — 13 packages `ok` |
| P6 | Race | `CGO_ENABLED=1 CC=…gcc.exe go test -race -count=1 ./internal/{localapi,integration,app,dashboard,config}` | 0 |
| P7 | Fuzz parsers | `go test -run=NONE -fuzz=Fuzz{PatchPaths,ReadFileWindow} -fuzztime=5s ./internal/workspace/` | 0 — no crasher |
| P8 | Cross-builds | `CGO_ENABLED=0 GOOS={linux,darwin,windows} GOARCH=…` | 0 — linux/amd64, darwin/arm64, windows/arm64 |
| P9 | Release build | `go build -trimpath -ldflags="-s -w" -o bin/cwl.exe ./cmd/cwl` | 0 — 10 882 560 bytes |
| P10 | Provider auth | `curl /v1/models` without/with bearer | 401 / 200; dashboard Test reports `401 → 200 · OK` |
| P11 | Codex install | `cwl codex install` (isolated `CODEX_HOME`) | 0 — `cwl.config.toml` + catalog only; `config.toml`, `auth.json` untouched |
| P12 | Real Codex text turn | `codex -p cwl exec 'say hi'` | 0 — `tokens used 220`, provider streamed `response.completed` |
| P13 | Real Codex tool round trip | `codex -p cwl exec 'run the echo test'` | 0 — Codex ran PowerShell `echo CWL_E2E_OK` (930 ms) and re-streamed the output; 2.05 s wall |
| P14 | No-backend honesty | `cwl codex install` with nothing on `:1234`/`:11434` | 1 — exact dial error, no profile written |
| P15 | Dashboard E2E | Playwright against `127.0.0.1:8790` | PASS — Provider tab: Start, Test (`401 → 200 · OK`), model table, Save; Codex tab: detect `0.171.0-alpha.13.2`, Remove (dialog), Install |
| P16 | Layout fix | card spans + button row measured in the browser | 2-line endpoint card → single line, `Save` row spans the grid |
| P17 | Latency | 5×`/v1/responses`, 10×`/v1/models` | 2.5 ms min text turn, 2.2 ms tool turn, 0.5 ms models |
| P18 | Real local model | `curl 127.0.0.1:1234/api/v0/models`, `:11434/api/tags` | BLOCKED — nothing installed/listening |

## Execution log (MCP-2, this session)

| # | Action | Command | Exit / result |
|---|---|---|---|
| 1 | Format | `go fmt ./...` | 0 — no files left unformatted |
| 2 | Tidy | `go mod tidy -diff` | 0 — no diff |
| 3 | Verify modules | `go mod verify` | 0 — all modules verified |
| 4 | Vet | `go vet ./...` | 0 |
| 5 | Tests | `go test -count=1 ./...` | 0 — 7 packages `ok` (cli, config, mcpserver, security, tunnel, workspace; proc has no tests; cmd has none) |
| 6 | Race | `CGO_ENABLED=1 CC=…gcc.exe go test -race -count=1 ./internal/...` | 0 — all packages `ok` |
| 7 | Fuzz patch parser | `go test -run=NONE -fuzz=FuzzPatchPaths -fuzztime=10s ./internal/workspace/` | 0 — 1 726 413 execs, 121 entries, no crasher |
| 8 | Fuzz read window | `go test -run=NONE -fuzz=FuzzReadFileWindow -fuzztime=10s ./internal/workspace/` | 0 — 320 951 execs, no crasher |
| 9 | Cross-build linux | `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o .xbuild/cwl-linux ./cmd/cwl` | 0 |
| 10 | Cross-build darwin | `CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -o .xbuild/cwl-darwin ./cmd/cwl` | 0 |
| 11 | Build host | `go build -trimpath -o bin/cwl.exe ./cmd/cwl` | 0 |
| 12 | Dependency proof | `go list -deps ./cmd/cwl \| grep codex-web-lite` | 8 packages, none of `auth/session/rpc/codex`; the banned-grep count is 0 |
| 13 | Probe | `bin/cwl.exe mcp-probe --invoke workspace_status` | 0 — "19 tools (14 read-only)", inline `workspace_status` JSON |
| 14 | HTTP smoke | `bin/cwl.exe mcp --transport http --addr 127.0.0.1:8791` + curl | `/healthz` 200 with `{ok,server,version,health}`; unauthenticated `POST /mcp` 401 |
| 15 | Bench | `go test -run=NONE -bench=BenchmarkResolve -benchmem -count=3 ./internal/workspace/` | 165–193 ns/op, 24 B/op, 2 allocs/op |
| 16 | Startup | 15 × `bin/cwl.exe version` | min 11.5 ms, median 12.5 ms, max 18.9 ms |
| 17 | Live ChatGPT | not run | BLOCKED — needs an eligible account |
| 18 | Live tunnel | not run | BLOCKED — needs a Platform org, tunnel id and runtime key |
| 19 | Linux/macOS runtime | not run | BLOCKED — no runner on this host |

## Blocked rows (never reported as PASS)

| # | Step | Needs |
|---|---|---|
| 1 | Add the server in `chatgpt.com/plugins` | an account whose plan permits custom MCP |
| 2 | Confirm ChatGPT lists 19 tools | step 1 |
| 3 | Confirm the host renders the approval dialog and it is honoured | step 1 + a write-capable plan |
| 4 | `run_tests` end to end from a chat | step 1 + `--allow-exec` + a usable Codex sandbox (local proof: `TestSandboxBuildsAndTests`) |
| 5 | Secure MCP Tunnel end to end | Platform org, tunnel id, runtime API key, installed `tunnel-client` |
| 6 | Progress notifications received | a host that sends a `progressToken` |
| 7 | Automatic Web backend (send the prompt into chatgpt.com and read the answer back) | a legal non-manual mechanism; refused by design, reported `AUTOMATIC_WEB_BACKEND_BLOCKED` |
| 8 | Real Codex turn through the handoff on this host (`codex -p cwl exec`) | the Codex binary on PATH (not found here) + the operator pasting into their own chat |
| 9 | Full Harness round trip in a live chat | steps 8 plus the operator's `/harness/approval` answers |

## Known gaps

- Containment comes from the operator's Codex CLI (`codex sandbox -c
  windows.sandbox="unelevated"`), not from cwl. It bounds writes (workspace and
  `.cwl-cache` only), network (blocked) and children, and a trusted root runs a
  contained command unattended. It does **not** bound reads: `unelevated`
  accepts `deny_read` without enforcing it, so a contained command can still read
  this install's state. That needs the `elevated` backend (admin, untested here).
  No usable Codex ⇒ no containment ⇒ commands ask a human, fail closed.
- The supervisor is proven against a fake client and against the real v0.0.21
  flag surface (verified by `run --help`), but no live control-plane poll has
  been observed: that needs the operator's tunnel id and runtime key.
- Fuzz runs are short (5–10 s each), not a proof.
- The handoff provider needs a human in the loop by construction: cwl cannot
  send the prompt or read the answer itself. Every inference claim is therefore
  about the routing, never about the model.
- The real Codex turn was driven by hand (`cwl web claim`/`push`/`finish` in a
  terminal). The dashboard buttons call the same control routes, but no browser
  turn was played against a live ChatGPT conversation.
- Start-at-login is a saved setting (`Provider.Autostart`) with no scheduled task
  created by cwl; a tray icon does not exist. Both are reported NOT SUPPORTED
  rather than faked.
- Local approval is a process-level gate, not an OS one: a program running as
  the same user can type `y <id>` into the console or read the bearer token.
  `ponytail:` upgrade path — require the console answer from a separate Windows
  session or a hardware token when the operator account itself is untrusted.
- Approval prompts are plain console text: a terminal that closes mid-request
  turns into an expiry, which the model sees as a refusal.

## MCP-3 execution log (live-connection preparation, this session)

| # | Action | Command | Exit / result |
|---|---|---|---|
| 1 | Build | `go build -trimpath -o bin/cwl.exe ./cmd/cwl` | 0 |
| 2 | Vet + CLI tests | `go vet ./...`; `go test -count=1 ./internal/cli/` | 0 — `ok` |
| 3 | Checksum | `sha256sum tunnel-client-v0.0.21-windows-amd64.zip` vs `SHA256SUMS.txt` | match `2faf80ae…c575a` |
| 4 | Client version | `tunnel-client --version` | `0.0.21+714f2d6…` |
| 5 | Client flags | `tunnel-client run --help` | every flag `internal/tunnel.Build` emits exists (`--control-plane.tunnel-id`, `--control-plane.api-key`, `--mcp.server-url`, `--mcp.extra-headers`, `--mcp.discovery-extra-headers`, `--mcp.oauth-discovery`, `--mcp.startup-wait-timeout`, `--health.listen-addr`) |
| 6 | Doctor (clean env) | `bin/cwl.exe doctor --root %LOCALAPPDATA%\cwl-testws` | 0 — tunnel-client pass; tunnel id and key correctly `warn` (bug fixed below) |
| 7 | Client doctor | `tunnel-client doctor --explain --control-plane.tunnel-id=dummy…` | 0 — rejects a malformed id with the real grammar `tunnel_<32>` |
| 8 | Probe | `bin/cwl.exe mcp-probe --root %LOCALAPPDATA%\cwl-testws --invoke workspace_status` | 0 — 19 tools (14 read-only), `write:false exec:false inference:none credentials:none` |
| 9 | HTTP smoke | `cwl mcp --transport http --addr 127.0.0.1:8765` (read-only) | `/healthz` 200, unauthenticated `POST /mcp` 401 |
| 10 | Tunnel dry run (fake key) | `cwl tunnel --root %LOCALAPPDATA%\cwl-testws` + `tunnel_0123…`/`sk-fake…` | client starts; `/healthz` 200 `live`, `/readyz` 200 but `tunnel-client health --require-control-plane-poll` FAILs (`startup catalog failed`) — a fake key cannot poll |
| 11 | Full tests | `go test -count=1 ./internal/...` | 0 — 6 packages ok |
| 12 | Live tunnel | not run | BLOCKED — operator enters a real tunnel id + runtime key |

Fixed this session:

1. `cwl doctor` reported `pass tunnel id`/`pass runtime api key` with both
   variables unset (`firstEnv` returned `filepath.Base("")` = `"."`).
   Regression test: `TestDoctorReportsUnsetTunnelIdentity`.
2. `cwl tunnel --doctor` printed nothing and returned 0 on failure: the client
   writes its report to **stdout** while the supervisor read only stderr.
   One-shot capture now returns both streams redacted and propagates the exit
   code (`TestDoctorReportsStdoutAndExitStatus`).
3. Supervisor readiness was tautological: `/readyz` answers 200 as soon as the
   daemon is up, so `tunnel ready: control-plane polling confirmed` was logged
   with an invalid key. Readiness now requires
   `commands_poll_last_successful_timestamp_seconds > 0` from the client's own
   `/metrics` (`TestCheckUsesHealthEndpoints`), and every state transition is
   published to `/healthz`, so an unpolled tunnel shows `starting`, never
   `ready`.

## MCP-4 live discovery failure (root cause, this session)

ChatGPT answered "The server could not complete MCP setup" while the tunnel
was healthy. Root cause is not the tunnel: the local listener ran the SDK's
**stateful** Streamable HTTP handler, and `tunnel-client` v0.0.21 forwards each
control-plane command as its own POST without replaying `Mcp-Session-Id`.

Evidence, `tunnel-client source @714f2d6` + live `tunnel-client dev proxy` with
the real dispatcher against the real listener (read-only test workspace):

| Probe | Stateful (before) | Stateless (after) |
|---|---|---|
| `server/discover`, `Mcp-Protocol-Version: 2026-07-28` | HTTP 400 `-32022 protocol version "2026-07-28" is not supported by this server` | 200, `supportedVersions` includes `2026-07-28` |
| sessionless `tools/list` | 200 with `{"code":0,"message":"method \"tools/list\" is invalid during session initialization"}` | 200, 19 tools |
| `tools/call read_file` over a self-contained POST | not reachable | 200, file text returned |
| legacy `initialize` (2025-06-18) | 200 + `Mcp-Session-Id` (session dies before the next command) | 200, no session id |
| bogus `Mcp-Session-Id` | 404 | n/a |

Why the diagnostic said `unsupported_transport`: `internal/mcpserver`'s
observation channel only records same-child evidence for stdio, so any HTTP
main channel stays `not_observed` — it never meant "Streamable HTTP is
unsupported". `protocol_observation.go:86-92` is the whole reason.

Fixed:

1. `internal/mcpserver/transport.go` serves `StreamableHTTPOptions{Stateless:
   true}`; the session map in `bindings` was deleted with it (nothing depended
   on a session surviving between commands).
2. `internal/tunnel/tunnel.go` `DoctorArgs` now passes `--mcp.server-url`, so
   `cwl tunnel --doctor` validates the MCP target instead of skipping it
   (`CHECK mcp_target PASS`, `mcp_server_reachable PASS HTTP 401`).
3. Regression test `TestStatelessTunnelDiscoverySequence` replays the failing
   sequence over a real listener (discover, tools/list, sessionless legacy
   tools/list, no session id in any response).

Gates: `gofmt -l` clean, `go mod verify`, `go vet ./...`, `go test -count=1
./...`, `go test -race ./internal/...`, `go build -trimpath -o bin/cwl.exe
./cmd/cwl`, `mcp-probe --invoke workspace_status` (19 tools, 14 read-only).

Still blocked on the operator: creating the ChatGPT connector and invoking a
read-only tool from a real chat.

## MCP-5 live write failure: elicitation (root cause, this session)

Live ChatGPT Web, read-only tools verified. `write_file` failed with
`UNAVAILABLE / McpServerError: MCP input requires an elicitation-capable caller`
even after the user approved in ChatGPT.

Root cause: `confirm()` returned an `inputRequests` result unconditionally.
That is SEP-2322 elicitation, and the live caller advertises no elicitation
capability, so the tunnel/client refused the result rather than answering it.
The server had no other channel, so every write and command was unreachable
from ChatGPT Web.

Fixed:

1. `internal/approval`: local operator engine. One scan loop owns the answer
   stream, so answers cannot interleave. Requests carry a 12-hex single-use id,
   a TTL, and are retired on poll, deny, expiry or withdrawal. `Close` expires
   everything and releases the console.
2. `internal/approval/terminal_{windows,other}.go`: `CONIN$`/`CONOUT$` versus
   `/dev/tty`. Opening fails when there is no console, which is what makes a
   headless runtime fail closed instead of blocking.
3. `internal/mcpserver/approval.go`: `confirm` picks the channel from
   `session.InitializeParams().Capabilities.Elicitation`. Native path keeps
   `inputRequests` and now also sets `RequestState` to a SHA-256 digest of the
   tool name and its arguments; a retry whose state does not match is refused,
   which is the replay guard for the protocol path. Local path submits to the
   engine and polls for at most 100 s, under the tunnel's 120 s deadline.
4. `New`/`RunStdio`/`ServeHTTP`/`HTTPOptions.Approvals` thread the engine;
   `cwl mcp` and `cwl tunnel` open it whenever `--allow-write`/`--allow-exec` is
   set and refuse to start when no console is available. `mcp-probe` always
   passes nil, so probing can never approve anything.
5. `cancel_operation` reports pending approvals (id, tool, risk, target) — read
   only; no tool can decide one.

Regression tests: `internal/approval` (approve, deny, expiry, withdrawal,
duplicate id, concurrent requests, close, digest binding) and
`internal/mcpserver/approval_test.go` (local approve/deny, timeout, replay,
argument binding, concurrent separation, headless fail-closed, elicitation
decline, stale state, cancellation) plus
`TestTunnelShapedClientWithoutElicitation`, which replays the live shape: a
sessionless POST with empty client capabilities gets no `inputRequests`, waits
on the console, and runs only after `y <id>`.

Gates after the change: `gofmt -l` clean, `go mod tidy -diff` clean, `go mod
verify`, `go vet ./...`, `go test -count=1 ./...`, `CGO_ENABLED=1 go test -race
./internal/approval/ ./internal/mcpserver/`, linux/darwin `CGO_ENABLED=0`
cross-builds, `go build -trimpath -o bin/cwl.exe ./cmd/cwl`.

Still blocked on the operator: the live ChatGPT Web write/exec acceptance
(needs a running tunnel, a real tunnel id and runtime key, and a human at the
console for each write).

## MCP-6 product finalization: dashboard, keystore, saved connections

Goal: the everyday path no longer needs PowerShell, environment variables or a
memorised command line. Double-click `cwl.exe` → dashboard → pick a saved
connection → Start.

| Requirement | State | Evidence |
|---|---|---|
| Versioned persistent config | DONE | `internal/config/settings.go`: `settings.json` schema 2, atomic write, older schema migrated, newer refused, unsafe/duplicate names and relative paths pruned on load |
| Credentials in the OS keystore | DONE (Windows) | `internal/secret`: DPAPI `CryptProtectData` + app entropy on Windows (`dpapi`); off Windows an atomic `0600` file (`file`). The active backend is reported by `/api/diagnostics`, never implied away |
| Saved connections + workspaces | DONE | `Settings.Connections`/`Workspaces`, dashboard CRUD, key status only (`has_key`) — the key is never returned |
| Lifecycle manager | DONE | `internal/app`: `Start`/`Stop`/`Restart`, one run at a time, `stopped/starting/running/failed`, log ring with redaction |
| Embedded dashboard | DONE | `internal/dashboard` + `web/{index.html,app.js,style.css}` in `embed.FS`, CSP `script-src 'self'` |
| Dashboard approvals | DONE | `/api/approvals`, `/api/approvals/decide` reuse `internal/approval`: single-use, 100 s, argument-bound |
| Live status, tool registry, logs, diagnostics | DONE | SSE `/api/stream`; `/api/tools` reads a real in-memory MCP session; `/api/logs` redacted; `/api/diagnostics` reports paths, Go version, backend, tunnel state |
| First-run wizard | DONE | `/api/session` `first_run` → the page opens the connections tab and states the three steps |
| Double-click startup | DONE | no arguments runs `cwl ui`; the usage text documents it |
| Secret migration | DONE | the plaintext `profiles/`/`state.json` store was deleted, not migrated: `state.json` is renamed `state.json.v1.bak` and nothing is copied forward |

### What broke and was fixed

1. `approval.Engine.Close` hung for 30 s on Windows. `os.File.Close` on
   `CONIN$` waits for the pending `ReadConsole` to return, which only happens
   when the operator types something. `Stop` therefore timed out and the page
   reported "connection did not stop within 30s". Fixed in
   `internal/approval/terminal_windows.go`: `CancelIoEx` cancels the read and the
   input handle is left to the process. `POST /api/stop` now returns in ~1 ms.
2. `cwl` with no arguments printed usage and exited 2. It now starts the
   dashboard; `TestHelpVersionAndUsage` checks the dispatch with a cancelled
   context so no port is bound in tests.
3. `golang.org/x/sys` became a direct dependency (DPAPI, `CancelIoEx`);
   `go mod tidy` records that honestly.

### Verification (this session)

| # | Check | Result |
|---|---|---|
| 1 | `gofmt -l .` | clean |
| 2 | `go mod tidy -diff` | clean |
| 3 | `go mod verify` | all modules verified |
| 4 | `go vet ./...` | 0 |
| 5 | `go test -count=1 ./...` | 0 — 10 packages, `cmd/cwl` and `proc` have no tests |
| 6 | `go test -race` on `app`, `dashboard`, `approval`, `secret`, `config` | 0 |
| 7 | `CGO_ENABLED=0` linux/amd64 + darwin/arm64 | 0 |
| 8 | `go build -trimpath -o bin/cwl.exe ./cmd/cwl` | 0 — 15 502 848 bytes |
| 9 | `bin/cwl.exe mcp-probe --invoke workspace_status` | 0 — 19 tools, 14 read-only |
| 10 | Dashboard bootstrap `/?t=` | 303 + `cwl_session` cookie; the same link replayed ⇒ 401 |
| 11 | Dashboard `Host: evil.example:8788` | 421 |
| 12 | Dashboard POST without `X-CWL-CSRF`, or with a foreign `Origin` | 403 |
| 13 | Save workspace + connection + key through the page | 200; key file exists, plaintext absent from every file under `CWL_HOME` |
| 14 | `/api/start` then `/api/status` | `starting`, tunnel `starting`, `no successful control-plane poll yet` (fake key, honest state) |
| 15 | `write_file` from a real MCP session with bearer token | pending on `/api/approvals`; dashboard approve ⇒ `dash-approve.txt` = `DASH OK`; same id replayed ⇒ 409 |
| 16 | `/api/stop`, `/api/restart` | ~1 ms and 28 ms; state returns to `stopped`, then `starting` again |
| 17 | `/api/tools` | 19 tools from a real in-memory session |
| 18 | `/api/diagnostics` | paths, Go 1.27.4, `dpapi`, tunnel state; no key, no file content |

### Still BLOCKED

| # | Item | Needs |
|---|---|---|
| 1 | Live ChatGPT Web write/exec through a real tunnel | a Platform org, real tunnel id, real runtime key, a human to approve |
| 2 | Linux/macOS runtime | a runner; only cross-builds are proven, and off Windows the keystore backend is a `0600` file |
| 3 | OS-level sandbox | out of scope by design; documented as a limit |
## MCP-6 product finalization: dashboard, keystore, saved connections

Goal: the everyday path no longer needs PowerShell, environment variables or a
memorised command line. Double-click `cwl.exe` → dashboard → pick a saved
connection → Start.

| Requirement | State | Evidence |
|---|---|---|
| Versioned persistent config | DONE | `internal/config/settings.go`: `settings.json` schema 2, atomic write, older schema migrated, newer refused, unsafe/duplicate names and relative paths pruned on load |
| Credentials in the OS keystore | DONE (Windows) | `internal/secret`: DPAPI `CryptProtectData` + app entropy on Windows (`dpapi`); off Windows an atomic `0600` file (`file`). The active backend is reported by `/api/diagnostics`, never implied away |
| Saved connections + workspaces | DONE | `Settings.Connections`/`Workspaces`, dashboard CRUD, key status only (`has_key`) — the key is never returned |
| Lifecycle manager | DONE | `internal/app`: `Start`/`Stop`/`Restart`, one run at a time, `stopped/starting/running/failed`, log ring with redaction |
| Embedded dashboard | DONE | `internal/dashboard` + `web/{index.html,app.js,style.css}` in `embed.FS`, CSP `script-src 'self'` |
| Dashboard approvals | DONE | `/api/approvals`, `/api/approvals/decide` reuse `internal/approval`: single-use, 100 s, argument-bound |
| Live status, tool registry, logs, diagnostics | DONE | SSE `/api/stream`; `/api/tools` reads a real in-memory MCP session; `/api/logs` redacted; `/api/diagnostics` reports paths, Go version, backend, tunnel state |
| First-run wizard | DONE | `/api/session` `first_run` → the page opens the connections tab and states the three steps |
| Double-click startup | DONE | no arguments runs `cwl ui`; the usage text documents it |
| Secret migration | DONE | the plaintext `profiles/`/`state.json` store was deleted, not migrated: `state.json` is renamed `state.json.v1.bak` and nothing is copied forward |

### What broke and was fixed

1. `approval.Engine.Close` hung for 30 s on Windows. `os.File.Close` on
   `CONIN$` waits for the pending `ReadConsole` to return, which only happens
   when the operator types something. `Stop` therefore timed out and the page
   reported "connection did not stop within 30s". Fixed in
   `internal/approval/terminal_windows.go`: `CancelIoEx` cancels the read and the
   input handle is left to the process. `POST /api/stop` now returns in ~1 ms.
2. `cwl` with no arguments printed usage and exited 2. It now starts the
   dashboard; `TestHelpVersionAndUsage` checks the dispatch with a cancelled
   context so no port is bound in tests.
3. `golang.org/x/sys` became a direct dependency (DPAPI, `CancelIoEx`);
   `go mod tidy` records that honestly.

### Verification (this session)

| # | Check | Result |
|---|---|---|
| 1 | `gofmt -l .` | clean |
| 2 | `go mod tidy -diff` | clean |
| 3 | `go mod verify` | all modules verified |
| 4 | `go vet ./...` | 0 |
| 5 | `go test -count=1 ./...` | 0 — 10 packages, `cmd/cwl` and `proc` have no tests |
| 6 | `go test -race` on `app`, `dashboard`, `approval`, `secret`, `config` | 0 |
| 7 | `CGO_ENABLED=0` linux/amd64 + darwin/arm64 | 0 |
| 8 | `go build -trimpath -o bin/cwl.exe ./cmd/cwl` | 0 — 15 502 848 bytes |
| 9 | `bin/cwl.exe mcp-probe --invoke workspace_status` | 0 — 19 tools, 14 read-only |
| 10 | Dashboard bootstrap `/?t=` | 303 + `cwl_session` cookie; the same link replayed ⇒ 401 |
| 11 | Dashboard `Host: evil.example:8788` | 421 |
| 12 | Dashboard POST without `X-CWL-CSRF`, or with a foreign `Origin` | 403 |
| 13 | Save workspace + connection + key through the page | 200; key file exists, plaintext absent from every file under `CWL_HOME` |
| 14 | `/api/start` then `/api/status` | `starting`, tunnel `starting`, `no successful control-plane poll yet` (fake key, honest state) |
| 15 | `write_file` from a real MCP session with bearer token | pending on `/api/approvals`; dashboard approve ⇒ `dash-approve.txt` = `DASH OK`; same id replayed ⇒ 409 |
| 16 | `/api/stop`, `/api/restart` | ~1 ms and 28 ms; state returns to `stopped`, then `starting` again |
| 17 | `/api/tools` | 19 tools from a real in-memory session |
| 18 | `/api/diagnostics` | paths, Go 1.27.4, `dpapi`, tunnel state; no key, no file content |

### Still BLOCKED

| # | Item | Needs |
|---|---|---|
| 1 | Live ChatGPT Web write/exec through a real tunnel | a Platform org, real tunnel id, real runtime key, a human to approve |
| 2 | Linux/macOS runtime | a runner; only cross-builds are proven, and off Windows the keystore backend is a `0600` file |
| 3 | OS-level sandbox | out of scope by design; documented as a limit |

## MCP-7 — audit cycle 2026-11-29

Full audit of the double-click product path: automatic first-run setup, real
browser end-to-end of the dashboard, defect fixing, security and performance
measurement, docs, release.

### Defects found and fixed

| # | Defect | Root cause | Fix | Evidence |
|---|---|---|---|---|
| D1 | First run died with `Cannot read properties of undefined (reading '0')` | `/api/settings` omits empty slices, so `settings.connections` was undefined | `renderSettings` assigns the shape it consumes | fresh `CWL_HOME`, Chromium console clean |
| D2 | `decide()` lost its `async function` header during an edit | scripted edit deleted the line; syntax gate caught it | restored; `node -e new Function(app.js)` is now the gate | JS parses |
| D3 | `saveConnection` answered two JSON bodies on a validation error | `return` inside a `switch` case instead of after it | one `msg` + single `badRequest` | duplicate-connection POST returns one body |
| D4 | Wizard could not be completed from the page | derived state lived in the wrong place | wizard derives from real missing pieces (workspace/connection/key); `Settings.SetupDone` persisted when a connection saves | wizard hides after the key arrives |
| D5 | Workspace delete silently deleted nothing | wrong request field | `{name}` accepted, refused while a running connection uses it, never touches files | 409 `stop the running connection before removing its workspace` |
| D6 | `/api/reconnect` hung for 45 s | wait deadline above the client's own 30 s startup wait | 20 s bound | measured 20.0 s worst case, 200 with honest `starting` |
| D7 | **Orphaned `tunnel-client` after a crash; token file left in `%TEMP%`** | `JOBOBJECT_EXTENDED_LIMIT_INFORMATION` had a 16-byte `IO_COUNTERS` instead of 48, so `SetInformationJobObject` failed, `attachTree` returned an error that was discarded, and kill-on-close was never armed | correct struct; make the failure visible; close the handle on wait too | `TestJobObjectKillsTreeWhenHandleCloses`; hard-kill run leaves no client, ports free |
| D8 | Bearer token written to a world-readable-ish `%TEMP%` file per run | `file:` header reference was the only documented shape | the client resolves `env:` header values; token now travels by environment only; `WriteTokenFile` deleted | stub server captured `Authorization: Bearer <token>` from `env:`; no temp file |
| D9 | `cwl doctor` printed `(-rw-rw-rw-)` for the token file | Windows synthesizes `0666` from the read-only bit | report the profile ACL on Windows, real POSIX mode elsewhere | doctor row now `owner-only by the profile ACL` |
| D10 | Dashboard page widened to 428 px in a 390 px viewport | `<select>`/labels had no `max-width` | `max-width:100%; min-width:0` on form controls | 390 px, `scrollWidth == clientWidth` |

### Gates (all after the last edit)

| # | Command | Result |
|---|---|---|
| 1 | `gofmt -l .` | clean |
| 2 | `go mod tidy -diff` | clean |
| 3 | `go mod verify` | all modules verified |
| 4 | `go vet ./...` | 0 |
| 5 | `go test -count=1 ./...` | 0 — 11 packages |
| 6 | `go test -race ./internal/...` (mingw gcc) | 0 |
| 7 | `CGO_ENABLED=0` linux/amd64, darwin/arm64, windows/arm64 | 0 |
| 8 | `go build -trimpath -ldflags="-s -w" -o bin/cwl.exe` | 0 — 10 678 272 bytes, SHA-256 `1d9c53575b0d3485b92b998e30510b4a1281df7a0d82486b68ee1ac468197639` |
| 9 | `bin/cwl.exe doctor` | 0 — ACL-truthful token row |
| 10 | `bin/cwl.exe mcp-probe -invoke workspace_status` | 0 — 19 tools, 14 read-only |
| 11 | MCP latency over Streamable HTTP | `tools/list` 1.27 ms, `workspace_status` 0.91 ms, `list_files` 0.89 ms |
| 12 | Dashboard latency | `/api/status` 0.68 ms, `/api/tools` 4.9 ms, `/api/diagnostics` 12.3 ms |
| 13 | Cold start / stop | 92 ms to `/healthz`, 13–15 ms to stop |
| 14 | Approval round trip | approve ⇒ file written; deny ⇒ `declined by the operator`, no file; stale id ⇒ 409 |
| 15 | Secret sweep | canary key absent from `CWL_HOME`, logs, DOM, `localStorage`, argv |
| 16 | `#log-copy` | `navigator.clipboard.writeText` spied: 26 lines, 1 416 chars, head `saved workspace proj` |
| 17 | `#log-export` | click appends one anchor, `download="cwl-logs.txt"`, `href` a live `blob:` URL |
| 18 | `/api/reconnect` / `/api/stop` on a running instance | reconnect 200 after 20.0 s with honest `starting`; stop 200 in 4 ms, state `stopped` |

### Still BLOCKED

| # | Item | Needs |
|---|---|---|
| 1 | Live ChatGPT Web write/exec through a real tunnel | a runtime API key in the vault (the tunnel id is already configured), then a human to approve in the dashboard |
| 2 | Linux/macOS runtime | a runner; only cross-builds are proven, and off Windows the keystore backend is a `0600` file |
| 3 | OS-level sandbox | out of scope by design; documented as a limit |
| 4 | Native folder picker (`/api/workspaces/pick`) | NOT TESTED: an OS modal cannot be driven from a headless tab; only the non-Windows 501 path is code-verified |

## PROVIDER-4 — native Codex loop on Windows, multi-root, autonomous policy (2026-11-30)

Target: the operator's daily loop — per-user install on any drive, `cwl-codex`,
Codex `-p cwl`, `/model` shows `cwl-web`, one coding turn through their own
ChatGPT Web conversation, answer back in the same task.

### What changed

| Area | Change |
|---|---|
| Credentials | two bearers: model bearer (Codex's `CWL_LOCAL_TOKEN`) opens only `/v1/*`; control bearer (keystore only) opens `/control/*`, `/prompt/`, `/harness/*`. `?token=` removed. |
| Workspace | resolved from Codex's own turn data (`<cwd>` in environment context, then `thread_id` table, then turn metadata `workspaces`), never from model arguments. |
| Harness | `Options.Roots []string`; `AcquireIn(ctx, session, dir)`; `resolveRoot` accepts a trusted root or any directory under it (case-insensitive), refuses everything else naming the roots. |
| Policy | `read-only` / `manual` / `autonomous` in `settings.json` v4; trusted root + autonomous ⇒ no per-call question, at both gates (`mcpserver.confirm` and `workspace.Policy.Approve`); OS sandbox untouched. |
| Install | `cwl codex install --global`: marked block appended to `config.toml` (never replacing it), `.cwl-backup` kept, `cwl-codex.cmd` in `%LOCALAPPDATA%\Programs\cwl\bin`, HKCU `Environment\Path`; `uninstall` removes exactly those, `restore` returns the original file. |
| Discovery | a shell whose PATH predates the Codex install still finds it: `LOCALAPPDATA\Programs\OpenAI\Codex\bin\codex.exe` is probed after `CWL_CODEX_BIN`/`PATH`. |
| Status | `GET /status` (control bearer) reports version, uptime, harness, policy, roots, write, exec, tasks, sessions, `inference:"none"`; the dashboard shows it live. |
| Dashboard | Trusted roots table + add/remove, policy radio; both refuse relative paths, files and drive roots. |

### Defects found and fixed

| # | Defect | Root cause | Fix | Evidence |
|---|---|---|---|---|
| D1 | Autonomous write still blocked with `was not approved ... in time` | the trusted early-return had been patched into `server.go`, but `confirm` lives in `approval.go`, so the patch silently no-op'd | early return at the top of `confirm` | `write_file notes.txt` through `/harness/invoke` wrote the file, no prompt |
| D2 | Same write also waited 100 s | second gate: `workspace.Policy.Approve` was the silent dashboard engine, which never answers | nil approver (documented unattended behaviour) when the root is trusted | write completed in <1 s |
| D3 | `cwl codex launch` failed with "stdin is not a terminal" | the launcher ran before the profile was installed in the isolated `CODEX_HOME`, so the child exited on a missing profile | not a defect: the profile install precedes the launch; re-run with the profile installed succeeds | `codex install` then `codex launch`, exit 0 |
| D4 | `curl -d "$VAR"` sent ids with a trailing `\r` | Windows shell quoting | payload built by a program into a file, `--data-binary @file` | push/finish accepted |

### Gates (all after the last edit)

| # | Command | Result |
|---|---|---|
| 1 | `gofmt -l internal cmd` | clean |
| 2 | `go mod tidy -diff` / `go mod verify` | clean / all modules verified |
| 3 | `go vet ./...` | 0 |
| 4 | `go test -count=1 ./...` | 0 — 12 packages |
| 5 | `go test -race -count=1 ./internal/{localapi,harness,dashboard,config,app}` (mingw gcc) | 0 |
| 6 | `go test -fuzz FuzzPatchPaths -fuzztime 10s` / `FuzzReadFileWindow` 8 s | 1 686 037 / 138 162 execs, no crash |
| 7 | `CGO_ENABLED=0` linux/amd64, windows/arm64 | 0 |
| 8 | `go build -trimpath -o bin/cwl.exe` | 0 — 14 872 064 bytes |
| 9 | `cwl codex diagnose` | `profile on`, catalog 2 slugs (`cwl-web`, `cwl-web-thinks`) from Codex itself |
| 10 | `cwl mcp-probe --root . --invoke workspace_status` | 19 tools (14 read-only), `ok:` output |
| 11 | `/v1/models` with model bearer | `["cwl-web","cwl-web-thinks"]`; `/healthz` 200 |
| 12 | Cross-bearer matrix | model→`/control/tasks` 401, control→`/v1/models` 401, `?token=` 401, no bearer 401 |
| 13 | Real Codex turn (0.172.0) from `D:\.tools\t1` | task registered with `session` and `workspace`, push+finish ⇒ Codex streamed the text, `exit=0`, zero `Reconnecting` |
| 14 | `/harness/acquire` matrix | second drive 200 with that root; `D:\Code`, `C:\Windows` 503 naming the trusted roots |
| 15 | Autonomous `write_file` then `run_command` through the broker | file written, command output `autonomous write ok`, no approval; `../../Windows/win.ini` refused as outside the root |
| 16 | `manual` policy | write blocked, no file, no pending approval left behind |
| 17 | `cwl codex install --global` (sandbox `CODEX_HOME` + `CWL_BIN_DIR`) | launcher written, HKCU `Path` gained the entry, marker appended, backup kept |
| 18 | `cwl codex uninstall` | launcher gone, `Path` back to its previous value, marker removed, `config.toml` byte-identical to the original |
| 19 | Dashboard (Chromium, signed-in) | Provider page shows policy `hỏi từng lần`, live status `từ tiến trình đang chạy`, roots table with both drives; policy radio saved and re-rendered |
| 20 | `TestConfigMarkerIsReversible`, `TestRestoreConfigPutsTheOriginalBack`, `TestLauncherRunsTheOperatorsCodex` | PASS |

### Still BLOCKED

| # | Item | Needs |
|---|---|---|
| 1 | Live ChatGPT Web conversation driven by the automatic path | `AUTOMATIC_WEB_BACKEND_BLOCKED` by design; the operator pastes and returns the answer |
| 2 | `cwl codex uninstall` on the operator's real `config.toml` | it was proven on a sandbox home; touching the real file is the operator's call |
| 3 | Linux/macOS runtime | only cross-builds are proven |
| 4 | Start-at-login / tray | field exists (`Autostart`), not wired; unchanged |

## TURN-1 — the conversation finishes its own turn (2026-11-30)

Goal: remove the last manual step after the answer. The operator still pastes
the prompt into their own ChatGPT Web conversation (submission stays
`AUTOMATIC_WEB_BACKEND_BLOCKED`: no DOM automation, no cookies), but the
conversation now reads the exact turn and returns its answer itself — no
`cwl web claim`, `cwl web push` or `cwl web finish`.

### What changed

| Area | Change |
|---|---|
| Tool surface | `internal/mcpserver/bridge.go`: `TaskBridge` (`TaskContext`, `TaskDeliver`) and the two tools `task_context` / `task_deliver`, registered only in a turn's own session — a generic `cwl mcp` client still sees 19 tools and is never offered one that would fail. |
| Turn binding | `internal/mcpserver/turn.go` + `internal/harness/task.go`: one **capability** per waiting turn — token, task, resolved root, policy, 15-minute expiry. `Broker.MintTurn(task, dir)` mints it; `Endpoint.Server(ctx, bearer)` resolves the session from the caller's own bearer. The task identity comes from that bearer alone, so no tool argument can name another turn, and a token whose task already ended binds nothing. |
| Workspace | The capability's root, never "the first configured root": `Endpoint` opens one `workspace.Open` per live turn. Two Codex sessions in two projects get two tokens, two roots and no shared file handle (`TestTwoTurnsNeverCross`). |
| Delivery | `internal/localapi/turn.go`: `Provider.TaskPrompt` (handoff prompt + mirrored tool results), `Provider.Deliver` (push + finish), `Provider.Ready` (the turn-liveness the capability checks), and `Board.SetCapability`, which writes the token and the endpoint paragraph into **that turn's** prompt. A round with nothing queued no longer ends an automatic turn — only `task_deliver` or the operator's finish does. |
| Endpoint | `internal/app/mcp.go`: `mcpserver.NewEndpoint` behind `mcpserver.Handler` on `providerAddr+1` (8767 by default). The shared bearer (`mcpserver.LoadOrCreateToken()`) gets a read-only shared root; every capability bearer gets its own turn. Loopback enforced by `mcpserver.LoopbackListenAddr`. `LaunchCodex` exports `CWL_MCP_URL`. |
| Tunnel | `Manager.serveTunnel`: the saved connection (`Active`, else the first) forwards `http://<8767>/mcp` through the official `tunnel-client`, so the ChatGPT Web connector reaches the same capabilities. Best effort and logged; provider state carries `tools_url`, `tunnel`, `tunnel_detail`. |
| Transport | `internal/mcpserver/transport.go`: `HTTPOptions.Endpoint` wins over `Server`; `bearerE` accepts the shared token or any token that binds to a live turn, and answers the same static 401 otherwise. |

### Gates (after the last edit)

| # | Check | Result |
|---|---|---|
| 1 | `go build ./...`, `go vet ./...`, `gofmt -l internal cmd` | clean |
| 2 | `go test -count=1 ./internal/{app,harness,localapi,mcpserver,cli,dashboard}` | PASS |
| 3 | `TestToolServerCannotReachTheModelProvider` | PASS (no `internal/localapi` dependency in `mcpserver`/`workspace`/`tunnel`/`proc`) |
| 4 | `TestCapabilityAnswersOnlyItsOwnTurn`, `TestTwoTurnsNeverCross` | PASS — a capability's `tools/list` carries `task_context`+`task_deliver`; the token reads and delivers only its own turn; after delivery it binds nothing; two concurrent turns wrote into their own roots only, delivered only their own task, and neither ended the other |
| 4b | `TestProviderTurnCapabilityEndToEnd` | PASS — real provider process wiring: `/v1/responses` → minted capability written into the turn's prompt → that bearer's `tools/list`, `write_file` into its own project, `task_deliver` → Codex receives the delivered text; the shared bearer carries no task tool |
| 5 | `TestTaskDeliverCompletesTheCodexTurn` | PASS — `Deliver` ends a live `/v1/responses`; Codex receives exactly the delivered text; task state `delivered` |
| 6 | `TestTaskPromptCarriesTheToolResults` | PASS |
| 7 | Live smoke on 8767: real Codex 0.172.0 turn + a simulated conversation (Go MCP client, SDK `StreamableClientTransport`) — `task_context`, `write_file` (autonomous, file created), `task_deliver` | PASS — task `delivered`, `auto.txt` = 11 bytes, `codex exec` printed the delivered answer, `exit=0`, no `cwl web push`/`finish` |
| 8 | Submission of the prompt into chatgpt.com | `AUTOMATIC_WEB_BACKEND_BLOCKED` (unchanged, by design) |

Residual: a late tool call can no longer answer a newer turn — it presents the
older turn's capability, which binds nothing once that turn ended. The connector
still caches `tools/list` per token, so a conversation that reuses a stale token
must be re-listed; the token is written into each turn's prompt for that reason.
`cwl web` still works as the labelled manual fallback.

## STABILIZE-1 — one identity, one task per turn, honest containment (2026-11-30)

| Area | Change |
|---|---|
| Install identity | `integration.ReleaseHash` was self-referential: `-X` writes the hash into the bytes it hashes, so the embedded value could never equal the final file. Removed; `install --check` now hashes the installed file and the running binary (`integration.SelfHash`) and compares them, which needs no build-time self-reference. `notTestBinary` keeps the name/`go-build` refusal. |
| Test isolation | `internal/cli/isolate_test.go` points `CWL_HOME`, `CWL_INSTALL_DIR`, `CODEX_HOME`, `USERPROFILE`, `HOME` at a temp dir for every CLI test; before this, `TestHelpVersionAndUsage` wrote a temp catalog path into the operator's real `~/.codex/cwl.config.toml`, which then failed every real `codex` launch. |
| Bare `cwl` | opens the dashboard; only `cwl install` installs. Removed the self-installing path that let `go test` overwrite `cwl.exe`. |
| Task identity | `TurnView.Key` from Codex's `x-codex-turn-metadata` (`turn_id`/`call_id`/`request_id`/`response_id`); `Board.Register` returns `(id, created, err)` and reuses a live turn, and replays a finished turn that has an answer or failed. A retried request no longer queues a second paste and no longer loops on an empty reply. |
| Lifecycle | `sink.drive`: `done` with no undelivered text falls back to `task.Answer`; `delivered` re-emits the recorded answer instead of nothing. |
| Claim | `dashboard.providerTaskClaim` decodes the JSON `{id}` body the dashboard actually POSTs (query fallback), instead of reading a query parameter it never got. |
| Tunnel | `Settings.Tunnel` feeds `StatusReport.Tunnel`/`TunnelWhy` (`tunnel`, `tunnel_detail`); `Manager.Status` probes a provider owned by another process (`/healthz`, `/status`, 2 s) instead of reporting zeros. |
| Containment | `proc.Sandbox` measures two halves, `Detect()` and `ReadIsolated()`, from one backend probe (`mxc` first, `legacy` fallback). With `Deny` roots (`CODEX_HOME`, this install's state) the `mxc` profile refuses those reads, so `ReadIsolated` is true on this host and `workspace_status.confinement` says so. |
| Prompt | `renderPrompt(in, harness)` describes one protocol: the MCP connector in harness mode, a labelled "no tool connector" fallback otherwise. |

### Gates (after the last edit)

| # | Check | Result |
|---|---|---|
| 1 | `gofmt -l ./cmd ./internal`, `go mod tidy -diff`, `go mod verify`, `go vet ./...` | clean |
| 2 | `go test -count=1 ./...` | PASS (all packages) |
| 3 | `CGO_ENABLED=1 go test -race -count=1 ./internal/{app,harness,proc,dashboard,mcpserver,integration,localapi}` | PASS |
| 4 | `TestTextHandoffRoundTrip`, `TestRetriedTurnReturnsTheRecordedAnswer`, `TestRegister*`, `TestDeliveredAnswerSurvivesAReplay` | PASS — a retried turn returns the recorded answer and stays one task |
| 5 | `FuzzPatchPaths` 15 s (2.54 M execs), `FuzzReadFileWindow` | PASS, no crasher |
| 6 | `CGO_ENABLED=0` cross-builds `linux/amd64`, `darwin/arm64` | PASS |
| 7 | `cwl mcp-probe --invoke workspace_status` | PASS — 19 tools, 14 read-only, `exec: false` |
| 8 | `cwl install --check` after repairing the installed exe | PASS 7/7 (exe sha256 matches the running binary) |
| 9 | Provider smoke, isolated `CWL_HOME=D:\tmp\cwlx`/`CODEX_HOME=D:\tmp\codexx`: real `codex-cli 0.172.0` turn → harness capability → native `read_file` → answer pushed+finished → `codex exec` printed `github.com/laivannha0202/codex-web-lite`, `exit=0` | PASS |
| 10 | `TestSandboxConfinesACommand` (3.1 s), `TestSandboxBuildsAndTests` (12.0 s) under `unelevated` | PASS — write inside allowed, outside denied (`Access is denied.`), network denied |

### Residual

- Read isolation: **PASS on `mxc`** (2026-12-01). `mxc` with a profile that
  denies `~/.codex` and `%APPDATA%\cwl` refuses those reads (measured by
  `TestSandboxConfinesACommand`), and the probe reports `read_isolated: true`.
  The legacy `unelevated` fallback accepts `deny_read` and does not enforce it,
  and `elevated` cannot be reached from `codex sandbox` 0.172 here
  (`requires effective ':root' read access`), so a host without `mxc` still
  reports reads as unconfined rather than claiming containment it cannot measure.
- Dashboard Claim is covered by the handler test; the browser path (cookie +
  CSRF) was not exercised live in this slice.
- Approval asked once per kind, but the answer was never remembered:
  `awaitLocal`'s withdraw defer ran before the remember defer and polled the
  request it had just removed, so `b.trust.Remember` never fired and a 40-file
  refactor asked 40 times. Now a local `approved` flag decides both. Caught by
  `TestManualApprovalIsAskedOncePerToolKind` (new).
- Acceptance report: `docs/BAO-CAO.md` (Vietnamese, per-section PASS/FAIL/PARTIAL/
  BLOCKED/NOT TESTED with the command that proves each row).

## MANAGER-1 — the runtime is a supervised process (2026-12-01)

The everyday route is now a manager, not a dashboard that happens to serve.
`cwl up` verifies the configured backend, starts the provider, supervises it
(backoff restart), and after a release fails three times rolls back once to
`state.json.previous` and reports instead of looping. `cwl down` stops the
provider only after a control-bearer `/control/shutdown` proves the request is
the operator's; nothing is killed by port guesswork (`waitDown` waits for the
health route to stop). `cwl status` prints endpoint, backend verdict, release and
trusted roots, as text or `--json`.

| Item | State | Evidence |
|---|---|---|
| `cwl up` starts and supervises | DONE | `internal/app/runtime.go` `Run`, `Manager.servable` |
| `cwl up --detach` survives the shell | DONE | `Manager.Spawn` → one detached `cwl up`, waits on `/health` |
| `cwl down` uses the control route | DONE | `localapi` `/control/shutdown`, `Manager.Shutdown`, `waitDown` |
| `cwl status` | DONE | `cwl status [--json]` |
| Backend refusal before listen | DONE | `TestStartProviderRefusesAnUnverifiableBackend`, `StartProvider` calls `requireBackend` |
| Supervisor refuses and stops | DONE | `TestRunStopsWhenTheBackendCannotBeVerified` |

## BACKEND-1 — replaceable backend with measured capabilities (2026-12-01)

`internal/backend` is the interface (`Backend{ID, Title, Verify, Manual}`,
`Capability{Name, Holds, Why}`, `Report.Check`). `internal/app/backend.go` builds
a registry with exactly one entry, `chatgpt-web`, whose capabilities are measured
on this host each time: the discovered Codex binary, and the loopback endpoint
(answering, or held by a process that does not answer its health route). The
error names the failing capability, and `cwl backend set` refuses an id this
build cannot serve, so no silent switch to another provider is possible.

| Item | State | Evidence |
|---|---|---|
| Unknown id refused | DONE | `TestRegistryRefusesAnUnknownBackend` |
| Capabilities carry reasons | DONE | `TestRegistryReportsAFailedCapability` |
| CLI `backend list|check|set` | DONE | `internal/cli/manager.go` |

## VERSION-1 — release store, verification and rollback (2026-12-01)

`<CWL_HOME>/dist/ver-<v>/cwl.exe` + `running/cwl.exe` + `state.json{current,previous}`.
`install` copies this build, runs the copy's own `version` as proof, and only
then makes it current (`InstallAndVerify`); a candidate that does not start
leaves the working release current and says so. `Collect` keeps the current and
one rollback target and never deletes a directory another process runs
(rename probe, portable on Windows). `Reconcile` adopts an existing install,
repairs `running`, and completes an interrupted swap; `cwl rollback` returns to
`previous` after the same launch proof.

| Item | State | Evidence |
|---|---|---|
| Install → activate → rollback | DONE | `TestVersionStoreActivatesAndRollsBack` |
| `Collect` keeps two | DONE | `TestCollectKeepsCurrentAndPrevious` |
| Broken candidate cannot replace current | DONE | `TestInstallAndVerifyLeavesCurrentOnAFailedCandidate` |
| Start repairs the tree | DONE | `TestReconcileRestoresTheRunningCopy` |

## EVENTS-1 — MCP Events removed from the default path (2026-12-01)

`internal/events` (7 files), `cwl events`, `cwl connector`, the capability
resolver, `task.ready` publication and the dashboard's events card are deleted,
not disabled. The server advertises no `events` capability. The labelled handoff
(`task_context`/`task_deliver` with the harness on, `cwl web claim|push|finish`
otherwise) is the whole Web route; `AUTOMATIC_WEB_BACKEND_BLOCKED` still holds.

| Item | State | Evidence |
|---|---|---|
| Package and commands gone | DONE | `git rm internal/events`, `internal/cli/events.go`, `internal/cli/connector.go` |
| No capability advertised | DONE | `mcpserver.Streamable` with the plain server; `TestEventsRideBehindTheBearer` deleted with the feature |
| Provider state has no events | DONE | `ProviderState` has no `Events` field |
| Turn still finishes itself | PASS (harness path) | `internal/localapi` turn tests, `docs/UPSTREAM.md` |

## PLAN-1 — official ChatGPT Plan (SIWC) route (2026-12-03)

The third route is implemented as a separate package, not a branch of the Web
handoff engine. Codex keeps its own harness, sandbox, approvals and subagents;
`cwl` only supplies a loopback Responses endpoint and keeps the account's OAuth
grant. Nothing in the MCP tool path imports `internal/chatgptplan`, and the plan
route never reads a ChatGPT Web cookie, calls a private endpoint, rotates an
account, or falls back to an API key or another billing path.

| # | Action | Command / file | Result |
|---|---|---|---|
| PL1 | Branch and starter inspection | `git switch -c feature/chatgpt-plan-provider`; read `cwl-plan-starter/` | starter kept untracked and preserved; only its OAuth/PKCE/OIDC ideas were integrated into the existing tree |
| PL2 | OAuth + PKCE | `internal/chatgptplan/signin.go` | dynamic registration, PKCE S256, single-use state/nonce, loopback callback, 5 min bound; tests cover wrong state, reused code, wrong nonce, missing scope |
| PL3 | OIDC verification | `internal/chatgptplan/oidc.go` | `go-oidc` verifies JWKS signature, issuer, audience = issued client id, expiry, nonce and subject; a raw JWT decode is refused (`TestOIDCVerify`, `TestOIDCVerifyNeedsAllInputs`) |
| PL4 | Grant custody + refresh | `internal/chatgptplan/store.go` | one encrypted record per account in `internal/secret`; `accounts.json` holds only metadata; refresh serialized by `config.Lock` at `plan/plan.lock`, rotated record saved before use; `TestEnsureGrantRefreshesBeforeExpiry`, `TestEnsureGrantRefreshIsSerialized`, `TestRefreshKeepsScopeAndTokenWhenOmitted` |
| PL5 | Scope gate | `internal/chatgptplan/auth.go` | inference requires `chatgpt.tokens.use.direct`; identity-only login is retained with `PlanEnabled=false` and every model call refuses it (`TestExchangeKeepsIdentityWithoutPlanScope`, `TestEnsureGrantRefusesDisabledPlan`, `TestEnsureGrantRefusesDowngradedRefresh`) |
| PL6 | Model discovery | `internal/chatgptplan/client.go` | account `/models` filtered to `visibility=="list"`, server order kept; empty list is an error, never a fabricated catalog (`TestModelsAndStream`) |
| PL7 | Loopback proxy | `internal/chatgptplan/proxy.go` | loopback-only, constant-time bearer, `/v1/models` cache 5 min, `/v1/responses` forces `store:false` and `stream:true`, refuses `previous_response_id`, forwards SSE with flushing, one 401 refresh retry with the same body, terminal `response.failed`/`incomplete`/`error` (`proxy_test.go`) |
| PL8 | Revocation | `internal/chatgptplan/revoke.go` | discovery `revocation_endpoint` only, form `token` + `token_type_hint=refresh_token` + `client_id`, retries 5xx/transport, local record cleared even when remote revocation is unconfirmed and the warning says so (`revoke_test.go`) |
| PL9 | Codex profile/catalog/agents | `internal/chatgptplan/codex.go`, `internal/cli/plan.go` | separate `cwl-plan.config.toml`, catalog merged with Codex's bundled rows so `multi_agent_version`/tool mode/reasoning are real, three standalone agents under `CODEX_HOME/agents/` (`cwl-architect`, `cwl-developer`, `cwl-reviewer`); `TestCatalogMergesBundledCapabilities`, `internal/cli/plan_install_test.go` |
| PL10 | Codex receives only a loopback bearer | `internal/chatgptplan/codex.go` | child env is built from an allowlist and adds only `CWL_PLAN_LOCAL_TOKEN`; access/refresh/ID tokens are excluded from Codex and its shell tools (`TestCodexEnvCarriesOnlyLoopbackToken`) |
| PL11 | Real Codex through the real proxy | `CWL_CODEX_SMOKE=1 CWL_CODEX_BIN=<codex> go test ./internal/chatgptplan -run CodexConsumes` | `codex-cli 0.173.0-alpha.4.1` completed a streamed turn against a **labelled mock upstream** and printed `MOCK_PLAN_OK`; the catalog merged the bundled `gpt-6.2-sol` row (code-mode + responses-lite), so this proves the profile/proxy/SSE contract on a real capability row, not live plan inference |
| PL12 | Subagent discovery | `codex -p cwl-plan debug prompt-input 'hello'`; `TestCodexConsumesPlanProxy` captures the real request body | with the merged catalog the prompt carries the native `<multi_agent_role>` and `spawn_agent`; without `multi_agent_version` Codex never exposed it — fixed by merging bundled capabilities, not by inventing rows. The captured plan request also names `cwl_architect`, `cwl_developer` and `cwl_reviewer`, proving the three standalone TOMLs are discovered |
| PL13 | Offline install/uninstall | `cwl plan install` / `uninstall` in isolated `CWL_HOME`/`CODEX_HOME` | profile, catalog and three agent files written; uninstall removes only files carrying the cwl marker, including the catalog; foreign profile refused (`TestPlanInstallWritesProfileCatalogAndAgents`, `TestProfileAndAgentsRespectForeignFiles`) |
| PL14 | MXC sandbox repair | `internal/proc/sandbox.go` | the permission profile is written to a private config file and passed through an explicit `CODEX_HOME`, because inline `-c permissions...` shapes are rejected by Codex 0.173; paths are canonicalised with `EvalSymlinks`; `TestSandboxConfinesACommand`, `TestSandboxBuildsAndTests`, `TestConnectorTurnHandleEndToEnd` green |
| PL15 | Codex discovery repair | `internal/integration/appPackages_windows.go` | per-user package registry instead of enumerating `C:\Program Files\WindowsApps` (enumeration is denied to a standard user); glob kept as fallback |
| PL16 | Tunnel key in the vault | `internal/cli/tunnel.go`, `internal/tunnel/tunnel.go` | `key set` reads stdin (no argv, no echo), `key status` prints only the source, `forget` deletes; an explicit `CONTROL_PLANE_API_KEY` still wins (`TestTunnelKeyVaultRoundTrip`, `TestTunnelKeyEnvironmentWins`) |
| PL17 | Boundary test made honest | `internal/mcpserver/boundary_test.go` | the old test claimed `cmd/cwl` held no model client while `cmd/cwl` is the composition root; it now checks the four tool packages and forbids both `localapi` and `chatgptplan` |

Live rows are **BLOCKED**, not PASS: OAuth consent, plan entitlement, the real
`/models` list, real inference, live subagent runs and a real tunnel
control-plane poll all need the operator's account and organisation.

| Blocked row | Why | What would prove it |
|---|---|---|
| `cwl plan login` against the real account | needs the operator to consent in a browser | a printed account label + `plan status` with `plan_enabled=true` |
| Live `/models` and model pick | account entitlement unknown | `cwl plan models` listing real slugs |
| Live plan inference | no token on this host | one `cwl plan codex` turn ending with real model text |
| Live subagent run | depends on the live model turn | a `spawn_agent` round trip on a plan model |
| Live tunnel readiness | no runtime API key in the vault | `cwl tunnel` reaching `ready` with a real control-plane poll |
| Dashboard plan page | not implemented; the plan route is CLI/proxy only | a dashboard page that reads `plan status` without exposing tokens |

## GPT Web Gateway — standalone manual preview · 2026-12-04

Added `cmd/gpt-web-gateway` and `internal/gateway` on top of
`b13c481be36821b8d0228f82bce6386cf84c81e0` and preserved the existing
working-tree changes. The standalone command owns its loopback listener,
client keys, bounded handoff tasks and server-rendered Web Admin.
Messages tool blocks carry results across client-driven rounds. Chat
Completions and Responses support text in JSON and SSE. The reference
source pin and protocol sources are recorded in [UPSTREAM.md](UPSTREAM.md).

- PASS in fixtures — key issue/revoke, host/origin gates, operator-only task
  operations, concurrent request isolation, cancellation, timeout, Anthropic
  tool round trip, SSE lifecycle and OpenAI text handoffs.
- PASS with the Windows binary and a local HTTP fixture — Web Admin login,
  client key, model routing, handoff timeout and SSE delivery.
- BLOCKED — live Claude Code and account-backed tests. The binary remains a
  preview. See the [acceptance report](ACCEPTANCE-REPORT.md) for evidence and
  [feature matrix](FEATURE-PARITY.md) for remaining scope.

## GPT Web Gateway V2 · 2026-12-04

- Continued from `e39082589e0f5d0259b7ff766c167477b9e6e53b` with existing
  worktree changes. Read the reference tag at
  `7e18e5217b468393b84dbd648fb26def90f468f1`.
- Claude Code 2.1.336 reached the local Gateway in a credential-isolated
  fixture. It discovered the catalog, consumed incremental SSE, read two
  files, wrote the Go correction and ran the fixture tests through Bash.
  The Go project passed independently after the CLI exited. PASS-MOCK.
- Added provider-owned routing, manual event adapter, stream cancellation,
  bounded persistence for keys, aliases and MCP settings, MCP catalog
  discovery and a turn-bound read harness, standalone admin views,
  launcher instance ownership and six Gateway release targets.
- Live inference remains blocked on explicit provider authorization and
  model selection. Gateway write/exec approvals, live compaction/subagents,
  Explorer double-click acceptance and broader settings work are tracked in the
  [V2 specification](GPT-WEB-GATEWAY-V2.md) and
  [acceptance report](ACCEPTANCE-REPORT.md).

## GPT Web Gateway V3 Windows x64 · 2026-12-05

Standalone Windows preview from `5e75b595c95165369446b6d1e10822dd15277e94`.
The executable uses ChatGPT Plan through SIWC after explicit account and
model verification. Claude Code owns native approvals, tools and sessions.
The standalone manual mode remains separately selectable.

- Native Windows EXE, account UI, DPAPI, account-bound client keys, verified
  model restore, SSE translation, native Claude launcher and opt-in logon start.
- Windows 11 24H2 HTTP smoke passed on the packaged EXE. Claude Code 2.1.336
  passed the tool workflow with a deterministic Responses fixture and a
  real local MCP transport.
- Live Golden requires operator consent and an explicitly selected model.
  See [V3 progress](V3-PROGRESS.md) and [V3 acceptance](V3-ACCEPTANCE-REPORT.md).

## GPT Web Gateway V3 P0 · 2026-12-06

Reproduced `POST /admin/plan` returning 403 in Windows Edge with correct Host,
an admin cookie and `Origin: null` under the Dashboard's referrer policy.
The authenticated Dashboard now emits same-origin form requests with a
session-bound CSRF token. Bootstrap and the dedicated SIWC callback keep
`no-referrer`. The Gateway derives its address from the bound listener, and
Edge verified Explorer launch, a new port after restart and OpenAI sign-in
launch. The operator then completed live consent and Edge reached the local
callback. The exchange at OpenAI's token endpoint failed before the account
could be verified. The Gateway now reports redacted token endpoint failure
classes. Live catalog and Golden remain blocked on a valid grant.
See [V3 acceptance](V3-ACCEPTANCE-REPORT.md).

## P0 · Gateway ChatGPT Web hai chiều · 2026-12-06

Prompt Full Harness khởi động `task_context` bằng capability riêng của
request. MCP trả transcript, kết quả công cụ và nhận câu trả lời cuối qua
`task_deliver`. Gateway từ chối giao sớm khi tool còn chạy và xác nhận lại
cùng nội dung nếu phản hồi MCP bị mất. Bộ nhớ giữ tối đa 32 biên nhận bằng
hash, mỗi biên nhận có hiệu lực 2 phút. Đóng request hủy lượt và các
tool đang chạy. Claude Code giữ transcript và gửi lại trong request tiếp theo.

Fixture Windows xác minh hai lượt đồng thời, `task_context`, mutation scoped,
đọc kết quả qua MCP và kết thúc đúng Anthropic SSE. Bản Gateway hiện tại đang
giữ thư mục dữ liệu và tunnel. Nghiệm thu ChatGPT thật trên bản thử đang chờ bàn giao phiên đang
chạy. Automatic Prompt Transfer còn `AUTOMATIC_WEB_BACKEND_BLOCKED`.
[Đối chiếu nguồn](UPSTREAM.md#p0--bidirectional-chatgpt-web-bridge--2026-12-06) · [Nghiệm thu](ACCEPTANCE-REPORT.md#p0--gateway-chatgpt-web-hai-chiều--2026-12-06).

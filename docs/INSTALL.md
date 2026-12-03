# Install, run and uninstall

## Requirements

- Go 1.25+ to build (tested 1.27.4). The built binary needs no Go.
- ChatGPT **web** with custom-MCP entitlement for the remote flow; local MCP
  clients need no account.
- Optional: official `tunnel-client` for the tunnel, or any HTTPS endpoint you
  control.
- Optional for the Codex provider: Codex CLI/Desktop installed, plus a local
  signed-in ChatGPT account whose plan grants inference. No OpenAI API key
  is used on that path.

## Build

```bash
go mod verify && go vet ./... && go test ./...
go build -trimpath -ldflags "-s -w" -o bin/cwl ./cmd/cwl   # Windows: -o bin/cwl.exe
```

On Windows, `scripts\release.cmd` runs that same build and prints the sha256;
`cwl install --check` compares the installed copy against the running binary,
so a stale install shows as `FAIL cwl.exe ... KHÁC binary đang chạy`.

Only module: `github.com/modelcontextprotocol/go-sdk`.

## Verify offline

```bash
./bin/cwl mcp-probe --root . --invoke workspace_status
```

Real in-memory MCP session: lists the 19 tools with their kind and invokes one.
No network, no account, no credential.

## Install once

Double-click `cwl.exe`, or run `cwl install`. It copies the executable to
`%LOCALAPPDATA%\Programs\CodexWebLite` (`CWL_INSTALL_DIR` overrides), writes the
`cwl` profile and the model catalog into `CODEX_HOME` (default `~/.codex`),
creates `bin\cwl.cmd`, `bin\codex.cmd` and `bin\codex-native.cmd`, records the native Codex
path, and prepends that `bin` to the per-user PATH with a `WM_SETTINGCHANGE`
broadcast so a newly opened terminal sees it.

```bat
cwl install           :: install or repair; running it again is the repair
cwl install --check   :: PASS/FAIL lines, changes nothing
cwl setup             :: dashboard on the first-run wizard
```

Exit codes: `0` installed, `1` failed step (the line names it), `2` usage.

`cwl` is a shim for the installed `cwl.exe` (the executable lives in the install
root while PATH holds only `bin`, so the command needs its own launcher).
`codex` is a shim that runs `cwl codex launch %*`. Both keep the current
directory, the environment and the exit code; `codex-native` runs the recorded
original binary. `cwl` never copies or renames Codex.

## Everyday flow

```bat
cd D:\any\project
codex                          :: interactive Codex on the cwl provider
codex exec "add a test"        :: one non-interactive turn
```

Each turn becomes a task. With the Full Harness on, the conversation itself
finishes it: the provider serves the turn's tools on `127.0.0.1:8767` (provider
port + 1) and adds two of its own — `task_context` (read the exact turn and every
tool result so far) and `task_deliver` (send the final answer into the Codex task
and end the turn). Configure your ChatGPT connector / Secure MCP Tunnel **once**,
at `http://127.0.0.1:8767/mcp`, with the bearer in `<CWL_HOME>\mcp-token`:
the catalog (18 tools, `ToolCatalogVersion 1`) and that bearer never change
between turns. What changes is the secret `turn` argument, which the provider
prints inside each turn's own prompt (`Handle: …`, also exported to the Codex
session as `CWL_MCP_URL`). A call without it is refused, and a handle stops
resolving the moment its turn is delivered, cancelled or expires (15 min).

Without the harness, or to drive it by hand (dashboard **Overview**, or a
terminal):

```bat
cwl web tasks                  :: what is waiting
cwl web claim <id>             :: paste-ready prompt for your ChatGPT Web chat
cwl web push <id> --text "..." :: the conversation's answer, back into the task
cwl web finish <id>            :: end the turn
```

With the Full Harness on, the conversation may ask for one tool call per reply
(`tool_call write_file {"path": "x", "content": "..."}`). The provider runs it
through the broker inside a trusted root and sends the result back to the same
task, so one Codex turn can span several rounds. The tool's policy is the one
explained below; text sent together with a tool call is dropped, so the
conversation should finish with prose only.

## ChatGPT Plan route (official SIWC, opt-in)

The Web handoff above needs you to paste each turn. The plan route is the
official OAuth alternative: Codex still runs its own harness, sandbox, approvals
and subagents, but the model comes from your ChatGPT plan through a loopback
proxy that `cwl` owns.

```bat
cwl plan login                 :: opens the system browser for your own consent
cwl plan status                :: account, model, proxy, profile; never prints tokens
cwl plan models                :: the account's real, visible models
cwl plan install               :: writes cwl-plan profile + catalog + 3 subagents
cwl plan codex                 :: starts the proxy if needed, then native Codex
cwl plan logout                :: remote revocation, then local deletion
```

The proxy listens on `127.0.0.1:8768` by default, separate from the Web provider
(`8766`) and its harness MCP endpoint (`8767`), so both routes can run at once.
Codex receives only `CWL_PLAN_LOCAL_TOKEN`, a loopback bearer; the ChatGPT access,
refresh and ID tokens stay in the OS keystore and never enter argv, logs, Codex's
environment or a shell tool. The generated catalog merges your account's model
slugs with Codex's own bundled capability rows, which is what keeps
`multi_agent_version` and the native `spawn_agent` harness enabled.

`cwl plan login` requires the `chatgpt.tokens.use.direct` scope. A login without
it is kept as identity-only (`plan_enabled=false`) and every inference call is
refused until you reauthorize. There is no API-key, cookie, private-endpoint,
account-rotation, quota-evasion or model/billing fallback. Live consent,
entitlement, `/models` and inference need your account and are reported
`BLOCKED` until you run them; the source, offline profile and a real-Codex mock
smoke are covered by tests.

Tunnel runtime key (optional, used by `cwl tunnel`):

```bat
cwl tunnel key set       :: reads the key from stdin, never argv
cwl tunnel key status    :: prints only the source
cwl tunnel key forget
```

An explicit `CONTROL_PLANE_API_KEY` environment variable still wins over the
saved key.

## The one policy

`read-only` refuses writes and commands. `manual` asks once per tool kind and
then applies that answer for the rest of the run. `autonomous` runs inside a
trusted root without asking. Trusted roots are parent directories: every
project below them is accepted, including ones created later, and anything
outside is refused at the broker. None of these modes widen Codex's own sandbox.

## Uninstall

```bat
cwl uninstall          :: both launchers, PATH entry, marker, cwl profile
cwl uninstall --all    :: and the installed cwl.exe
```

The operator's own Codex, `auth.json`, `models_cache.json` and every PATH entry
cwl did not write stay untouched; a backed-up `config.toml` is restored
byte-identical. Private state lives in `%APPDATA%\cwl` and can then be deleted
by hand if you want it gone too. There is no service and no start-at-login item
unless you created one.

## Troubleshooting

| Symptom | Cause and fix |
|---|---|
| `401 unauthorized` on `/mcp` | missing/wrong `Authorization: Bearer …`; read the token file |
| `--addr must be a loopback address` | pass `127.0.0.1:PORT`; reach the machine through the tunnel |
| `denied: writes are off` / `commands are off` | the execution policy is `read-only`; choose `manual` or `autonomous` in **Cài đặt** |
| `codex: the cwl profile is not installed` | run `cwl install` once |
| `'codex' is not recognized` in a new terminal | the install wrote PATH but the shell predates it; open a new terminal, or `cwl install` again (it broadcasts the change) |
| `codex --version` prints the native version | the OpenAI bin sits earlier on PATH; `cwl install` prepends its own, so re-run it |
| a task never answers | nothing claimed it: run `cwl web tasks`, then `cwl web claim <id>` |
| `outside <root>` / `no trusted root` | add the project's parent directory in **Cài đặt → Thư mục tin cậy** |
| `declined by the operator` | the confirmation was refused (or the host cannot prompt) |
| `tunnel-client not found` | install the official client or pass `--tunnel-client PATH` |
| `cwl.exe` killed, `8790` still listening | cannot happen with a normal build: the child sits in a kill-on-close job object. If it does, the build predates that fix — end the process manually |
| `no tunnel id` | set `CWL_TUNNEL_ID` or pass `--tunnel-id` |
| `no runtime API key` | set `CONTROL_PLANE_API_KEY` |
| `outside <root>` | the model asked for a path outside `--root` |
| `/healthz` shows `tunnel: starting` with `no successful control-plane poll yet` | the client is up but the control plane rejects it: wrong or revoked runtime key, wrong tunnel id, or a tunnel not bound to your org. Run `cwl tunnel --doctor`, then `tunnel-client health --port 8790 --require-control-plane-poll` |

## Cài RC V10

`go run ./scripts/release` tạo executable theo OS/arch và `dist/SHA256SUMS`.
Trên Windows, chạy binary với `install` để tích hợp launcher và PATH của user.
Để thử Web Handoff bằng hai thư mục `CWL_HOME` và `CODEX_HOME` độc lập, dùng
`install --profile-only`, rồi mở `cwl provider`. Lệnh profile-only chỉ tạo
catalog và profile của CWL. Dùng `cwl codex remove` để gỡ profile.

Với Plan, chạy `cwl plan setup` (một lượt smoke có sử dụng quyền plan), sau
đó `cwl plan codex`. `cwl plan uninstall` gỡ profile và catalog. Dùng
`cwl plan logout` khi muốn thu hồi quyền và xóa grant đã lưu.


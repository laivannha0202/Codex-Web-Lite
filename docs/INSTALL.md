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
go build -trimpath -o bin/cwl ./cmd/cwl      # Windows: -o bin/cwl.exe
```

Only module: `github.com/modelcontextprotocol/go-sdk`.

## Verify offline

```bash
./bin/cwl mcp-probe --root . --invoke workspace_status
```

Real in-memory MCP session: lists the 19 tools with their kind and invokes one.
No network, no account, no credential.

## Everyday flow: the dashboard

Double-click `cwl.exe`, or run `cwl` with no arguments. A browser opens
`http://127.0.0.1:8788` through a one-time sign-in link printed on the console;
everything else happens in the page:

1. **Workspace** → add a name and the absolute path the model may see, or use
   the sample workspace seeded at `$CWL_HOME\workspace` on first run. **Chọn…**
   opens the native folder picker (Windows); typing the path always works.
2. **Kết nối** (connections) → name, the tunnel id from
   `platform.openai.com/settings/organization/tunnels`, that workspace, and the
   write/exec switches. Save it.
3. **API key** (same tab) → paste the runtime key for that connection. It is
   encrypted with DPAPI under your Windows account (`dpapi` in *Chẩn đoán*), is
   never shown again, and never appears in `settings.json` or a log.
4. **Tổng quan** (overview) → pick the connection, press **Bắt đầu**. The tunnel
   moves `starting` → `ready`; the logs tab shows every transition.
5. In ChatGPT add the plugin once (`chatgpt.com/plugins` → **Add custom MCP
   server** → pick the tunnel). It stays valid across restarts of `cwl`.

Every write or command the model asks for appears in **Duyệt** (approvals) with
the exact path or command and a preview. **Cho phép một lần** runs it once;
**Từ chối** refuses it. Nothing can be approved twice and an unanswered request
expires after 100 s.

The dashboard listens on loopback only and is not part of the tunnel, so it
cannot be reached through ChatGPT. Stop `cwl.exe` and the connection, the tunnel
client and the listener stop together. If the port is taken,
`cwl ui --addr 127.0.0.1:9788` picks another, and *Cài đặt* saves it.

## Codex with your own ChatGPT Web conversation

Two extra steps, both reversible, both inside the same dashboard.

1. **Provider** tab → press **Start**. The endpoint is
   `http://127.0.0.1:8766/v1`; **Test Provider** proves the gate (same URL
   without the bearer answers `401`, with it `200`). Nothing is signed in here:
   cwl never holds a ChatGPT, OpenAI or Codex credential.
2. **Codex** tab → **Install Codex Integration**. Only two files appear:
   `$CODEX_HOME/cwl.config.toml` and `$CWL_HOME/codex-catalog.json`. The page
   shows the exact profile text; nothing else in `CODEX_HOME` is touched.
3. **Launch Codex** opens `codex -p cwl --cd <workspace>`; the bearer reaches it
   as `CWL_LOCAL_TOKEN` in its environment, never in argv.

In Codex, select `cwl-web` (or `cwl-web-thinks`). The first turn does not answer
by itself: it becomes a task waiting for you.

```bash
cwl web tasks                          # what Codex is waiting on
cwl web claim resp_…                   # the paste-ready prompt
# paste it into your own chatgpt.com conversation and send it
cwl web push resp_… --file answer.txt  # hand the answer back
cwl web push resp_… --json '{"kind":"tool_call","tool":{"call_id":"c1","name":"read_file","arguments":{"path":"go.mod"}}}'
cwl web finish resp_…                  # done, no more text
cwl web cancel resp_…                  # end it; Codex reports the reason
```

The same flow lives in the dashboard's Provider tab: each task row has **Claim**
(shows the prompt) and **Huỷ** (emergency stop). If nothing claims a turn within
10 minutes, Codex gets an explicit failure naming `cwl web claim` — never a
silent empty answer.

**Full Harness** (Provider tab, opt-in) lets that same conversation use the
native tools inside the first saved workspace. Every write and command still
needs your answer:

```bash
cwl web harness acquire resp_…         # mint a 15-minute capability
cwl web harness invoke <cap> read_file --json '{"path":"go.mod"}'
cwl web harness pending <cap>          # side effects waiting for you
cwl web harness allow <cap> <approval-id>
cwl web harness release <cap>
```

Automatic submission to chatgpt.com is **not** implemented and is reported
`AUTOMATIC_WEB_BACKEND_BLOCKED`: it would need DOM automation and session reuse,
which this project refuses.

```bash
cwl provider --addr 127.0.0.1:8766     # headless equivalent of the tab
cwl codex install | status | profile   # what the buttons do
cwl codex launch D:\code\project       # codex -p cwl --cd …
cwl codex remove
```

There is no fallback model: with the provider stopped Codex reports a connection
error, and with no answer pushed the turn fails with a reason.

## Run without the dashboard

The CLI stays complete for CI and for a machine with no browser.

## Run locally (stdio)

```bash
cwl mcp --root /path/to/workspace                    # reads only
cwl mcp --root /path/to/workspace --allow-write --allow-exec
```

Stdout carries the protocol; human messages go to stderr. Every write and command
needs a human: an elicitation-capable host shows its own dialog, every other host
(ChatGPT Web included) gets the request on **this terminal**, where you type
`y <id>` to allow once or `n <id>` to deny. A runtime with no console refuses to
start alongside `--allow-write`/`--allow-exec`, and a request nobody answers
expires after 100 s as a refusal.

## Run for ChatGPT (Streamable HTTP)

```bash
cwl mcp --root /path/to/workspace --transport http \
        --addr 127.0.0.1:8765 --allow-write --allow-exec
```

- `--addr` must be loopback; a non-loopback host is refused.
- Bearer token: `CWL_MCP_TOKEN` if set (≥32 chars), otherwise generated once at
  `$CWL_HOME/mcp-token` in the private state dir.
- `GET /healthz` → `{ok, server, version, health:{listen, tunnel, detail, uptime_s}}`.
- `POST /mcp` is the Streamable HTTP endpoint.

### Install the client (Windows, verified on this host)

```powershell
$v = "v0.0.21"; $zip = "tunnel-client-$v-windows-amd64.zip"
curl.exe -LO "https://github.com/openai/tunnel-client/releases/download/$v/$zip"
curl.exe -LO "https://github.com/openai/tunnel-client/releases/download/$v/SHA256SUMS.txt"
(Get-FileHash $zip -Algorithm SHA256).Hash.ToLower()   # must equal the line in SHA256SUMS.txt
Expand-Archive $zip -DestinationPath "$env:LOCALAPPDATA\Programs\tunnel-client" -Force
& "$env:LOCALAPPDATA\Programs\tunnel-client\tunnel-client.exe" --version
```

`cwl` discovers that directory without any flag. Keep `cloudflared.exe` beside
`tunnel-client.exe`; the client uses it for the outbound tunnel.

### Start read-only (first connection)

```powershell
$env:CWL_TUNNEL_ID = "<tunnel_… from platform.openai.com/settings/organization/tunnels>"
$env:CONTROL_PLANE_API_KEY = "<runtime key from the same page>"
cwl tunnel --root "$env:LOCALAPPDATA\cwl-testws" --addr 127.0.0.1:8765
```

No `--allow-write` and no `--allow-exec` means every write and command tool stays
denied. Leave the command running: the connector in ChatGPT only exists while the
tunnel is up.

## Run with the official tunnel

```bash
# PowerShell
$env:CONTROL_PLANE_API_KEY = "<runtime key from Platform tunnel settings>"
$env:CWL_TUNNEL_ID = "<tunnel id>"
cwl tunnel --root . --addr 127.0.0.1:8765 --allow-write --allow-exec

cwl tunnel --doctor          # the client's own diagnostics, secrets redacted
```

`cwl tunnel` starts the loopback MCP listener with the install's bearer token
and runs the official `tunnel-client` with:

```
run --control-plane.tunnel-id=<id> --control-plane.api-key=env:CONTROL_PLANE_API_KEY
    --mcp.server-url=http://127.0.0.1:8765/mcp
    --mcp.extra-headers=Authorization: env:CWL_MCP_AUTH
    --mcp.discovery-extra-headers=Authorization: env:CWL_MCP_AUTH
    --mcp.oauth-discovery=disabled --mcp.startup-wait-timeout=30s
    --health.listen-addr=127.0.0.1:8790
```

Neither secret is in argv and neither touches disk: the client resolves both
`env:` references from its own environment, which only its own process sees. The
supervisor restarts a dead client with capped backoff (1 s → 30 s, 20 attempts)
and decides readiness from three signals: the client's `/healthz`, its `/readyz`,
and `commands_poll_last_successful_timestamp_seconds > 0` on its `/metrics`.
`/readyz` alone is not enough — it answers 200 as soon as the daemon is up, even
when the control plane rejects the key, so only a successful poll shows `ready`.

Then in ChatGPT: `chatgpt.com/plugins` → **Add custom MCP server** → pick the
tunnel → install → `@`-mention it in a conversation.

## Private state

| Path | Contents |
|---|---|
| `$CWL_HOME/mcp-token` | MCP bearer token (never copied for the tunnel client) |
| `$CWL_HOME/settings.json` | dashboard settings: saved connections and workspaces, never a secret |
| `$CWL_HOME/secrets/<name>.key` | runtime API key, DPAPI-encrypted (Windows) or `0600` file (other OS) |
| `$CWL_HOME/secrets/provider-token` | provider bearer, DPAPI-encrypted; handed to Codex only as an environment variable |
| `$CWL_HOME/codex-catalog.json` | generated model catalog Codex reads via `model_catalog_json` |
| `$CODEX_HOME/cwl.config.toml` | the one Codex profile cwl writes; the only file removal touches |

`CWL_HOME` overrides the directory (default `<user config dir>/cwl`).

## Doctor

```bash
cwl doctor              # build, workspace, token file, tunnel-client, tunnel id, key, running listener
```

Offline: it never contacts a model provider. Exit 0 when no row failed.

## Upgrade

Replace the binary. After changing tool names or schemas, press **Refresh** on the
plugin in ChatGPT so the snapshot updates.

## Uninstall

Delete the binary and the private state directory:

```bash
rm -rf "$CWL_HOME"       # or the default <user config dir>/cwl
```

Nothing else is touched; there is no service and no registry entry.

If you installed the Codex profile, remove it first (or delete
`$CODEX_HOME/cwl.config.toml` by hand): `cwl codex remove`.

## Troubleshooting

| Symptom | Cause and fix |
|---|---|
| `401 unauthorized` on `/mcp` | missing/wrong `Authorization: Bearer …`; read the token file |
| `--addr must be a loopback address` | pass `127.0.0.1:PORT`; reach the machine through the tunnel |
| `denied: writes are off` | relaunch with `--allow-write` |
| `denied: command execution is off` | relaunch with `--allow-exec` |
| `declined by the operator` | the confirmation was refused (or the host cannot prompt) |
| `tunnel-client not found` | install the official client or pass `--tunnel-client PATH` |
| `cwl.exe` killed, `8790` still listening | cannot happen with a normal build: the child sits in a kill-on-close job object. If it does, the build predates that fix — end the process manually |
| `no tunnel id` | set `CWL_TUNNEL_ID` or pass `--tunnel-id` |
| `no runtime API key` | set `CONTROL_PLANE_API_KEY` |
| `outside <root>` | the model asked for a path outside `--root` |
| `/healthz` shows `tunnel: starting` with `no successful control-plane poll yet` | the client is up but the control plane rejects it: wrong or revoked runtime key, wrong tunnel id, or a tunnel not bound to your org. Run `cwl tunnel --doctor`, then `tunnel-client health --port 8790 --require-control-plane-poll` |


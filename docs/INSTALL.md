# Install, run and uninstall

## Requirements

- Go 1.25+ to build (tested 1.27.4). The built binary needs no Go.
- ChatGPT **web** with custom-MCP entitlement for the remote flow; local MCP
  clients need no account.
- Optional: official `tunnel-client` for the tunnel, or any HTTPS endpoint you
  control.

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

## Run locally (stdio)

```bash
cwl mcp --root /path/to/workspace                    # reads only
cwl mcp --root /path/to/workspace --allow-write --allow-exec
```

Stdout carries the protocol; human messages go to stderr. Every write and command
is confirmed by the host before it runs; a host that cannot prompt gets a refusal.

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

## Run with the official tunnel

```bash
# PowerShell
$env:CONTROL_PLANE_API_KEY = "<runtime key from Platform tunnel settings>"
$env:CWL_TUNNEL_ID = "<tunnel id>"
cwl tunnel --root . --addr 127.0.0.1:8765 --allow-write --allow-exec

cwl tunnel --doctor          # the client's own diagnostics, secrets redacted
```

`cwl tunnel` starts the loopback MCP listener with a fresh bearer token, writes it
to a private temp file, and runs the official `tunnel-client` with:

```
run --control-plane.tunnel-id=<id> --control-plane.api-key=env:CONTROL_PLANE_API_KEY
    --mcp.server-url=http://127.0.0.1:8765/mcp
    --mcp.extra-headers=Authorization: file:<tmp>
    --mcp.discovery-extra-headers=Authorization: file:<tmp>
    --mcp.oauth-discovery=disabled --mcp.startup-wait-timeout=30s
    --health.listen-addr=127.0.0.1:8790
```

The key never enters argv. The token file is deleted when the run ends. The
supervisor restarts a dead client with capped backoff (1 s → 30 s, 20 attempts)
and reports state from the client's own `/healthz` and `/readyz`.

Then in ChatGPT: `chatgpt.com/plugins` → **Add custom MCP server** → pick the
tunnel → install → `@`-mention it in a conversation.

## Private state

| Path | Contents |
|---|---|
| `$CWL_HOME/mcp-token` | MCP bearer token |
| `host.json`, `state.json`, `profiles/` | leftovers of the retired SIWC path; never read by `cwl` |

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

## Troubleshooting

| Symptom | Cause and fix |
|---|---|
| `401 unauthorized` on `/mcp` | missing/wrong `Authorization: Bearer …`; read the token file |
| `--addr must be a loopback address` | pass `127.0.0.1:PORT`; reach the machine through the tunnel |
| `denied: writes are off` | relaunch with `--allow-write` |
| `denied: command execution is off` | relaunch with `--allow-exec` |
| `declined by the operator` | the confirmation was refused (or the host cannot prompt) |
| `tunnel-client not found` | install the official client or pass `--tunnel-client PATH` |
| `no tunnel id` | set `CWL_TUNNEL_ID` or pass `--tunnel-id` |
| `no runtime API key` | set `CONTROL_PLANE_API_KEY` |
| `outside <root>` | the model asked for a path outside `--root` |

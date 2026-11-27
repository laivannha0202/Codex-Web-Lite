# Install, run and uninstall — MCP-native

## Requirements

- Go 1.25 or newer to build (tested with Go 1.27.4). The built binary needs no Go.
- ChatGPT **web** with custom-MCP entitlement to use the remote flow (see
  `docs/COMPATIBILITY.md` §B). Local MCP clients need no account.
- Optional: official `tunnel-client`, or any HTTPS endpoint you control, to let
  ChatGPT reach a machine that is not publicly reachable.

## Build from source

```bash
go mod verify
go vet ./...
go test ./...
go build -trimpath -o bin/cwl ./cmd/cwl        # Windows: -o bin/cwl.exe
```

The only module is `github.com/modelcontextprotocol/go-sdk`.

## Verify offline

```bash
cwl mcp-probe --root .
```

It opens a real in-memory MCP session, lists all tools with their
`readOnlyHint`, and prints how many are read-only. No network, no account, no
credential.

## Run locally (stdio)

Give any MCP-capable local client this command:

```bash
cwl mcp --root /path/to/workspace --transport stdio
```

Add `--allow-write` to permit `write_file`/`apply_patch`, `--allow-exec` to
permit `run_command`/`run_build`/`run_tests`. Without them the tools exist but
answer `denied by workspace policy`.

## Run for ChatGPT web (Streamable HTTP)

```bash
cwl mcp --root /path/to/workspace --transport http \
        --addr 127.0.0.1:8765 --allow-write --allow-exec
```

- The listener is loopback. `--addr` with a non-loopback host is refused unless a
  token is configured, and it never opens an inbound port for you.
- Auth is a bearer token: `CWL_MCP_TOKEN` if set, otherwise generated once at
  `$CWL_HOME/mcp-token` (0600). Send it as `Authorization: Bearer …`.
- Health check: `GET http://127.0.0.1:8765/healthz`.
- MCP endpoint: `POST /mcp` (Streamable HTTP).

Expose it either

1. **Secure MCP Tunnel** (official): create a tunnel in Platform tunnel settings,
   associate it with your ChatGPT workspace, then run `tunnel-client` with
   `--mcp-command "cwl mcp --root … --transport stdio"` (the tunnel-client starts
   the process) or `--mcp-server-url http://127.0.0.1:8765/mcp`. `tunnel-client`
   needs a Platform API key — that is account infrastructure, not a model key for
   this product.
2. **Your own HTTPS endpoint**: put a reverse proxy in front of the loopback
   listener, terminating TLS at `/mcp`.

Then in ChatGPT: `chatgpt.com/plugins` → **Add custom MCP server** → **Tunnel**
(or the URL) → paste the bearer token → **Create as a plugin** → install it and
`@`-mention it in a conversation.

## Private state

| Path | Contents |
|---|---|
| `$CWL_HOME/mcp-token` | bearer token for the HTTP transport, 0600 |
| `profiles/`, `host.json`, `state.json`, `state.lock` | legacy codex-native state, unused by `cwl mcp` |

`CWL_HOME` overrides the directory (default `<user config dir>/cwl`).

## Upgrade

Replace the binary. After changing tool names, descriptions or schemas, use
**Refresh** on the plugin in ChatGPT so the frozen snapshot updates.

## Uninstall

```bash
cwl uninstall --yes
```

Removes only cwl-owned state under `CWL_HOME`; your Codex configuration is
untouched. Delete `bin/cwl` yourself.

## Troubleshooting

| Symptom | Cause and fix |
|---|---|
| `401 unauthorized` on `/mcp` | missing or wrong `Authorization: Bearer …`; read `$CWL_HOME/mcp-token` |
| ChatGPT cannot connect | tunnel not associated with the workspace, `tunnel-client` not running, or endpoint not public HTTPS with the `/mcp` path |
| Tool answers `denied by workspace policy` | relaunch with `--allow-write` / `--allow-exec` |
| Tool answers `outside <root>` | the model asked for a path outside the workspace root; run with `--root` covering it, or refuse |

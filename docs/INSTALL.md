# Install, upgrade and uninstall

## Requirements

- Go 1.24 or newer to build (tested with Go 1.27.4). Runtime needs no Go.
- The official Codex CLI installed separately (tested with `codex-cli 0.172.0`).
- An eligible ChatGPT plan for the primary mode; `--mode openai-api` is
  separate billing and never selected automatically.

## Build from source

```bash
go mod verify
go vet ./...
go test ./...
go build -trimpath -o bin/cwl ./cmd/cwl        # Windows: -o bin/cwl.exe
```

`cwl` has no module dependencies, so the build needs only the standard library.

## Locate the Codex executable

`cwl` searches, in order: `CWL_CODEX`, `codex` on `PATH`, the npm global install
location, and the native binary next to an npm `.cmd` shim. Verify:

```bash
cwl doctor
```

The `codex` line must show a version and the resolved path.

## Sign in

```bash
cwl login                  # official Sign in with ChatGPT (loopback callback)
cwl login --mode openai-api   # optional, separate API billing; needs CWL_OPENAI_API_KEY
cwl account status
```

Sign-in opens the system browser for explicit consent, listen on
`http://127.0.0.1:1455/auth/callback` (or a free loopback port), verifies the
issued ID token, and refuses a grant without `chatgpt.tokens.use.direct`.

## Daily use

```bash
cwl run --cwd ./repo -- "fix the failing test"
cwl chat --cwd ./repo
cwl sessions
cwl resume <local-id>
cwl models
cwl usage
```

Exit codes: `0` completed, `1` failed or refused, `2` usage error, `130`
interrupted. Approvals are declined in non-interactive runs.

## Private state

Everything `cwl` owns lives in one directory: `CWL_HOME` if set, otherwise
`<user config dir>/cwl`.

| Path | Contents |
|---|---|
| `profiles/<id>.json` | per-account credentials, mode 0600 |
| `host.json` | stable opaque `ext_agent_host_id` |
| `state.json` | active account, selected mode, session index |
| `state.lock` | short-lived cross-process lock during state writes |

## Upgrade

Replace the binary and run `cwl doctor`. Saved profiles carry their expiry and
are refreshed in place; no migration step is needed while the profile schema is
unchanged.

## Uninstall

```bash
cwl logout --yes     # revoke the refresh token, delete this account
cwl uninstall --yes  # delete only cwl-owned state
```

`uninstall` refuses a symlinked root and touches only `profiles/`, `host.json`,
`state.json`, `state.lock` and `tmp` inside that directory. Your Codex
configuration, `~/.codex` auth and history are left untouched. Delete the
`bin/cwl` binary yourself.

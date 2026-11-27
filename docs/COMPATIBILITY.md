# Compatibility matrix

Tested environment: Windows 10.0.26100, amd64, Go 1.27.4, Codex CLI 0.172.0.
Status values: `PASS` (verified by a run I executed), `BLOCKED` (needs live
consent or an unavailable platform), `NOT SUPPORTED` (deliberately absent).

## Native app-server

| Feature | Upstream contract | Evidence | Status |
|---|---|---|---|
| Discovery of the official binary | `CWL_CODEX`, `PATH`, npm global paths, native sibling of `.cmd` shim | `cwl doctor` → `codex OK codex-cli 0.172.0 <path>` | PASS |
| `initialize` / `initialized` handshake | `clientInfo{name,title,version}`, `capabilities{experimentalApi:true}` | every fake-server test goes through `openFake`, which fails if the handshake breaks; `cwl models` against the installed CLI | PASS (protocol), BLOCKED (live) |
| Thread start | `thread/start{model,cwd,approvalPolicy,sandbox,serviceName}` → `{thread:{id}}` | `TestTurnStreamsTextAndCompletes` | PASS |
| Turn start and streaming | `turn/start`, `item/agentMessage/delta`, `item/reasoning/summaryTextDelta`, `item/commandExecution/outputDelta` | `TestTurnStreamsTextAndCompletes` | PASS |
| Terminal status | `turn/completed{status=completed|failed|interrupted,error}` | `TestFailedTurnIsNotSuccess`, `TestInterrupt` | PASS |
| Interrupt | `turn/interrupt{turnId}` | `TestInterrupt`; `TestSignalInterruptsTurnAndExits130` (real Ctrl+C, exit 130) | PASS |
| Wedged server after interrupt | bounded shutdown, second signal exits | `TestSecondSignalExitsImmediately`, `TestForceEndWhenServerIgnoresInterrupt` | PASS |
| Approval prompt cancellation | approver must unblock on cancel | `TestApprovalCtxCancelUnblocksPrompt` | PASS |
| Command approval | `item/commandExecution/requestApproval` → `{decision}` | `TestApprovalDecisionReachesServer` | PASS |
| File-change approval | `item/fileChange/requestApproval` → `{decision}` | same handler path, non-interactive decline test | PASS |
| Tool question | `item/tool/requestUserInput` → `{answers:{id:{answers:[…]}}}` | `Request` handler; non-interactive refuses | PASS |
| Unknown server request | must not be granted | reply `-32601` + visible warning (`TestUnknownServerRequestRefusedByClient`) | PASS |
| Token refresh request | `account/chatgptAuthTokens/refresh` → `{accessToken,chatgptAccountId,chatgptPlanType}` | `TestTokenRefreshRoundTrip` | PASS |
| Child death mid-turn | transport loss must not read as success | `TestChildDeathIsNotSuccess` (turn ends `failed`) | PASS |
| Malformed frame | line framing must survive | `TestMalformedFrameDoesNotKillStream`, `FuzzReadLine`, `FuzzDispatch` | PASS |
| Model list | app-server `model/list` (bundled catalog) | labelled fallback in `cwl models` | PASS |
| Rate limits | `account/rateLimits/read` | `cwl usage` prints the settings URL instead | NOT SUPPORTED (deliberate) |

## Sign in with ChatGPT

| Feature | Contract | Evidence | Status |
|---|---|---|---|
| OIDC endpoints and RS256-only issuer | discovery document | consts pinned; `TestVerifyIDToken*` | PASS |
| Dynamic registration first sign-in | `client_id=dynamic_agent_client`, `agent_name_hint=cwl`, `ext_agent_host_id` | `TestAuthorizeURLShape` | PASS |
| PKCE S256 + state + nonce | `code_challenge_method=S256` | `TestAuthorizeURLShape`, `TestLoginRejectsStateMismatch` | PASS |
| Loopback callback | `http://127.0.0.1:<port>/auth/callback`, port 1455 preferred | `TestLoginExchangeAndProfile` (real listener) | PASS |
| Scopes | `openid profile email offline_access resource.invoke chatgpt.tokens.use.direct` | asserted verbatim | PASS |
| Issued client id required | callback must return `client_id` | `TestLoginWithoutIssuedClientIDIsRejected` | PASS |
| ID-token verification | signature vs JWKS, `iss`, `aud`, `exp`, `nonce`, subject | `TestVerifyIDTokenAcceptsValidToken`, `TestVerifyIDTokenRejectsBadClaims`, `TestVerifyIDTokenRejectsForgedSignature` | PASS |
| Refresh rotation | `grant_type=refresh_token`, no scope, both tokens replaced together | `TestRefreshRotatesBothTokens` | PASS |
| Revoked grant | `invalid_grant` must be terminal and actionable | `TestRefreshReportsRevokedGrant` | PASS |
| Identity swap on refresh | refused | `TestRefreshRefusesIdentitySwap` | PASS |
| Revocation on logout | `token_type_hint=refresh_token` | `cwl logout --yes` path | PASS (wiring), BLOCKED (live) |
| **Live plan inference** | account must grant plan scope | not run: needs explicit operator consent | **BLOCKED** |

## CLI surface

| Command | Behaviour | Exit codes | Status |
|---|---|---|---|
| `cwl help` / `cwl version` | usage / version | 0 | PASS |
| no args / unknown command | usage on stderr | 2 | PASS |
| `cwl doctor [--live]` | offline checks; `--live` prints a consent note and sends nothing | 0 OK/WARN, 1 FAIL | PASS |
| `cwl logout [--yes]` | revoke + clear | 0, 1, 2 | PASS (offline) |
| `cwl account status|list|switch` | redacted account view | 0, 1 | PASS |
| `cwl models` | `/v1/models`, else labelled bundled catalog | 0, 1 | PASS (offline path) |
| `cwl run -- PROMPT` | one turn, approvals fail closed | 0 completed, 1 failed, 130 interrupted | PASS (fake server), BLOCKED (live) |
| `cwl chat` | REPL, `/exit`, `/help` | 0, 1, 130 | PASS (wiring), BLOCKED (live) |
| `cwl sessions` | local thread index | 0 | PASS |
| `cwl resume <id>` | refuses account/provider crossing | 0, 1 | PASS |
| `cwl usage` | prints the ChatGPT usage URL; no side effect | 0 | PASS |
| `cwl usage --open` | prints the URL, then asks the OS to open it; a refused launch is an error | 0, 1 (launch failed) | PASS |
| `cwl usage <extra>` | rejected as a syntax error | 1 | PASS |
| `cwl uninstall [--yes]` | removes only cwl-owned state | 0, 1 | PASS |

## Platforms

| Platform | Build | Tests | Status |
|---|---|---|---|
| Windows amd64 (this host) | `go build -trimpath ./cmd/cwl` | `go test ./...` | PASS |
| Linux amd64 | `GOOS=linux GOARCH=amd64 go build` | not run | BLOCKED (no runner here) |
| macOS arm64 | `GOOS=darwin GOARCH=arm64 go build` | not run | BLOCKED (no runner here) |
| `go test -race` | requires cgo | `go test -race -count=1 ./...` → all 8 packages `ok` (mingw-w64 gcc 16.2.0 under `D:\tools`) | PASS |
| SIGTERM | POSIX only | `supportsSigterm=false` on Windows; `TestSigtermInterruptsTurn` skips | NOT SUPPORTED (Windows) |

## Deliberate non-goals

Electron/Chromium UI, a loopback Responses proxy, browser automation, cookie or
token extraction, quota evasion, silent provider/account fallback, a second
agent engine, global Codex config writes, MCP re-implementation, and the
official tunnel are all absent by design.

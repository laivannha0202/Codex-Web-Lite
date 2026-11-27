# Security and threat model

`cwl` is a local client for the official Codex `app-server`. It never becomes a
transport of its own, never scrapes a browser, and never guesses an endpoint.

## Known limits

- Windows has no deliverable SIGTERM. `signalTerm` falls back to
  `CTRL_BREAK`; `supportsSigterm=false` and the SIGTERM test skips. Console
  control events require an attached console, so a run detached from one can
  only be killed (no graceful interrupt).
- `-race` needs a C toolchain (cgo). One is installed here, so the mutex fixes in
  `internal/rpc`, `internal/codex`, `internal/session` and `internal/config` are
  race-verified on this host; a host without a compiler cannot run that gate.
- File secrecy on Windows is enforced by a protected DACL (owner, SYSTEM,
  BUILTIN\Administrators), not by `0600`, which is POSIX-only. A process running
  as the same user is still able to read the profile directory: Windows has no
  per-application isolation, and `cwl` does not claim otherwise.

## Assets

| Asset | Where it lives | Control |
|---|---|---|
| ChatGPT-plan access token | process env of the child only (`ACCESS_TOKEN`), never argv | `codex.Env` scrubs the parent env and injects exactly one credential; `codex.Args` never contains a token (asserted) |
| Refresh token | `$CWL_HOME/profiles/<id>.json` (0600) | atomic replace, per-profile files, removed by `uninstall` |
| ID token | same profile file | only stored after RS256 signature, `iss`, `aud`, `exp`, `nonce` and subject checks |
| Host identity (`ext_agent_host_id`) | `$CWL_HOME/host.json` | random v4 UUID once per install; an opaque handle, no account data |
| Session index | `$CWL_HOME/state.json` | account and provider binding recorded per thread so `resume` cannot cross them |

## Credential and terminal hygiene

| Risk | Control | Evidence |
|---|---|---|
| Path traversal through a profile id | `ValidProfileID` charset whitelist (≤64 chars, no separators/dots, no leading `-`/`_`); `ProfilePath` returns "" otherwise | `TestValidProfileIDRejectsTraversal`, `TestProfilePathRejectsInvalidID` |
| Symlink or hard link planted at a credential/state path | `checkStateFile` rejects symlinks, non-regular files and `nlink>1` on load and save; the link count comes from `Stat_t.Nlink` (POSIX) or `GetFileInformationByHandle` (Windows) | `TestLoadProfileRefusesSymlink`, `TestSaveProfileRefusesDirectory` |
| Credential root readable by another principal | `Resolve` writes a protected DACL (owner, SYSTEM, Administrators) and `CheckPrivateDir` then verifies owner, DACL and inherited ACEs for the root and `profiles` | `TestResolveRestrictsRoot`, `internal/config/acl_windows.go` |
| Authorization URL carrying `id_token_hint` exposed through another process's argv | on Windows the URL is opened with in-process `ShellExecuteW`, so no child process list contains it; other platforms pass an argument, which only the same user can read | `internal/cli/shellopen_windows.go`, `TestReauthorizeDoesNotPrintTokenURL` |
| A wedged consumer holding the protocol reader (one turn freezing the others) | critical pushes are bounded in events and bytes; a wait past `PushTimeout` fails that turn explicitly | `TestStalledConsumerFailsExplicitly`, `TestOptionalEventsShedUnderBackpressure` |
| A forced end that leaves native work running | `ForceEnd` poisons the connection and kills the process *tree* (Windows Job object, POSIX process group); later `StartTurn` returns `ErrPoisoned` | `TestForceEndPoisonsConnection`, `TestConcurrentCloseIsSafe` |
| A foreign turn's approval reaching the operator | ownership is exact; unowned or stale prompts answer `{"decision":"cancel"}` / `-32000` without prompting | `TestStaleApprovalIsRefused` |
| A per-call response hook binding another call's result | hooks are per call (`WithResponseHook`), executed on the reader inside that request's own pending entry | `TestResponseHookIsScopedToItsRequest` |
| A retransmitted request re-executed with a contradictory answer | the memo replays the byte-identical reply; executing ids are never evicted | `TestDuplicateServerRequestAnsweredOnce`, `TestReplayWindowKeepsActiveIDs` |
| `id_token_hint` URL printed on reauth (it is a credential) | not printed when a profile with an ID token exists; otherwise `security.RedactURL` | `TestRedactURLDropsSecrets` |
| Server text driving the terminal (`CSI`/`OSC`, bare CR) | `security.Sanitize` on every streamed delta and server message; newline and tab survive | `TestSanitizeStripsTerminalEscapes`, `TestSanitizeKeepsUnicode` |
| Identity swap during refresh | `RefreshTokens` refuses a changed `previousAccountId` and a post-refresh account change | `TestRefreshRefusesIdentitySwap` |

## Trust boundaries

1. **Operator → `cwl`.** argv and environment are the only inputs. `--cwd` is
   canonicalised and must exist and be a directory.
2. **`cwl` → Codex child.** stdio JSON-RPC only, one process per session. The
   child owns tools, sandbox, approvals and context; `cwl` only relays them.
3. **`cwl` → OpenAI.** Two endpoints only: the OIDC token/revoke endpoints and
   `GET /v1/models` with the account token. Inference traffic flows from the
   child to `https://api.openai.com/v1`.
4. **Server → `cwl`.** Every frame is untrusted input: line-framed, size-capped
   at 32 MiB, malformed frames are reported and skipped, unknown requests are
   refused with `-32601` and surfaced as a warning.

## Deliberate refusals

- No browser automation, no cookie or localStorage extraction, no private
  endpoints, no device impersonation.
- No silent fallback between ChatGPT-plan and API-key billing; the mode is
  explicit, and API-key mode needs `CWL_OPENAI_API_KEY` set on purpose.
- Non-interactive runs never approve anything. A required approval is shown and
  declined; `requestUserInput` fails with an explicit error.
- No global Codex config is written; per-process provider overrides use `-c`.
- `uninstall` refuses to touch a symlinked root and removes only known paths.
- Secrets never reach stdout/stderr: `security.Redact` covers bearer tokens,
  JWTs, `sk-…`, `oaiapp_…`, token form fields and `code=` values;
  `security.RedactURL` drops callback query strings.
- No command opens an external application as a side effect: the browser is
  reached only by `cwl login` (official OAuth consent) and `cwl usage --open`.
  `openInBrowser` is injected and tests replace it, so `go test` cannot launch a
  real browser (`TestUsagePointsAtChatGPTSettings` asserts nothing opens).

## Verification

- `TestRedact*` — credential patterns are removed, harmless text is preserved.
- `TestAccountStatusNeverPrintsTokens`, `TestDoctorReports*` — CLI and doctor
  output carry no tokens.
- `TestEnvCarriesExactlyOneCredential` — no foreign or stale credential is
  inherited, and the other mode's secret never appears.
- `TestArgsChatGPTPlan` — the token is absent from the command line.
- `TestVerifyIDToken*` — forged, expired, wrong-audience, wrong-nonce,
  wrong-issuer and `alg=none` tokens are all rejected.
- `TestRefreshRefusesIdentitySwap` — a refresh cannot adopt another account.
- `TestApprovalDecisionReachesServer`, `TestRunApprovalsFailClosedWhenNonInteractive`.
- `FuzzReadLine`, `FuzzDispatch` — arbitrary bytes never panic the reader loop.

## Residual risks

- Local `0600` protection relies on filesystem ACLs; on Windows only the
  per-user profile directory isolates accounts. Any process running as the same
  user can read the profiles directory.
- The child process receives a live access token in its environment; anything
  able to inspect that process can read it.
- Plan usage is metered on the operator's account. `cwl` cannot bound what a
  native turn costs, and `cwl doctor --live` deliberately sends nothing.
- URL opening uses the system browser; the callback listener binds loopback
  only, but port 1455 may be occupied by another local process (the flow then
  falls back to an ephemeral port).

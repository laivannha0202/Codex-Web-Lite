# Phase 2 audit — streaming, lifecycle, concurrency, isolation

Scope: the Go source at baseline `f9fb45a`. Every finding below was reproduced
from the code or a failing test before it was fixed, and each has a regression
test. Run `go test -count=1 ./...` to execute them.

Severity: **S1** silent data loss or a hang, **S2** wrong state or leaked
resource, **S3** hygiene.

## Streaming correctness

| # | Defect | Sev | Evidence | Fix |
|---|---|---|---|---|
| 1 | The RPC reader ran handler code inline, so a server request waiting on an approval prompt stalled every later frame; deltas behind it were never decoded and the turn appeared to hang | S1 | `TestReaderKeepsRunningWhileHandlerBlocks` | `internal/rpc`: bounded worker pool `defaultRequestWorkers=4` over `requests chan Message`; the reader only enqueues |
| 2 | Queue saturation while blocked had no answer path — the server waited forever | S1 | `TestSaturatedRequestWorkersRefused` | overflow replies `-32001` (`ErrOverloaded`); every request gets exactly one answer |
| 3 | A delta written before the `turn/start` response was dropped as "unknown turn", truncating the first tokens of a turn | S1 | `TestDeltaBeforeStartResponseIsBound` | pending turn (`arg`) binds notifications that arrive before its id; the id is also bound on the reader via `SetResponseHook`, so later frames route exactly |
| 4 | A turn's consumer channel was closed by producers, so a late delta panicked on send | S1 | `TestTerminalEventExactlyOnce` | one goroutine (`forward`) owns and closes `Events`; producers never close |
| 5 | A slow consumer silently lost assistant text and command output | S1 | `TestSlowConsumerKeepsEveryCriticalEvent` (4000/500 bytes must all arrive) | critical events use `push` (blocking, bounded queue); only optional progress events may be shed, and each drop is reported once as `EventWarning` |
| 6 | Server text could carry ANSI/OSC escapes into the operator's terminal | S2 | `TestSanitizeStripsTerminalEscapes` | `security.Sanitize` strips CSI, OSC, C0 and bare CR; newline/tab survive |
| 7 | A second terminal event or a delta after completion could overwrite the outcome | S2 | `TestTerminalEventExactlyOnce` | terminal event delivered once (`finishMu` + `finish`); post-terminal deltas cannot reach the stream |

## Turn and session isolation

| # | Defect | Sev | Evidence | Fix |
|---|---|---|---|---|
| 8 | A foreign thread's, or an unknown turn's, delta could land in the active transcript | S1 | `TestStaleNotificationsAreDropped`, `TestStaleTurnAfterStartIsDropped` | routing by exact thread+turn; unknown ids refused once the start response is bound; finished turns are deleted so late events are stale |
| 9 | A second `StartTurn` overwrote the active turn, orphaning its stream | S2 | `TestConcurrentStartTurnRefused` | `ErrTurnActive` |
| 10 | `Close` was not re-entrant: concurrent callers raced process teardown | S2 | `TestConcurrentCloseIsSafe` | `closeOnce`; every live turn ends as `interrupted` |

## Cancellation and process lifecycle

| # | Defect | Sev | Evidence | Fix |
|---|---|---|---|---|
| 11 | `Ctrl+C` during a turn did nothing visible; the process kept streaming | S1 | `TestSignalInterruptsTurnAndExits130` (real binary, real console event) | `signal.Notify` in `cmd/cwl`; `watchInterrupt` sends `turn/interrupt`, waits for the authoritative status, then `ForceEnd`; exit 130 |
| 12 | A wedged server made shutdown unbounded | S1 | `TestSecondSignalExitsImmediately` | `interruptWait=10s` ceiling then `ForceEnd`; a second signal exits 130 immediately |
| 13 | An approval prompt blocked forever after cancellation | S1 | `TestApprovalCtxCancelUnblocksPrompt` (session), `TestSigtermInterruptsTurn` | approvers take `ctx`; the request worker cancels it on client close; approvers answer `"cancel"` |
| 14 | Cancelling a `Call` left its entry in the pending table (unbounded growth) | S2 | `TestPendingLimitBoundsMemory`, `TestLateDuplicateResponseIgnored` | delete on cancel; `pendingCall.settle` makes resolution single-winner so a response racing a cancel is either delivered or dropped, never both; `maxPend=256` |
| 15 | A child process outlived `Client.Close` | S2 | `TestConcurrentCloseIsSafe` | `proc.Stop` is idempotent, kills on context cancellation, and the exit check uses `errors.As(...*exec.ExitError).Success()` |
| 16 | Windows had no targeted interrupt: `os.Process.Signal(os.Interrupt)` returns "not supported" | S2 | `cancel_test.go` | child started with `CREATE_NEW_PROCESS_GROUP`; `GenerateConsoleCtrlEvent(CTRL_BREAK)` targets it (`internal/cli/ctrl_windows.go`); POSIX uses `Kill(-pid, SIGINT)` |

## Protocol concurrency

| # | Defect | Sev | Evidence | Fix |
|---|---|---|---|---|
| 17 | A duplicated inbound request id was executed twice | S2 | `TestDuplicateServerRequestAnsweredOnce` | `seen` set (1024, FIFO evict); duplicate answered `-32600` |
| 18 | A panicking handler left the server without an answer, hanging the turn | S1 | `TestHandlerPanicStillAnswers` | `recover()` → `-32603`; `sync.Once` reply guard |
| 19 | Concurrent writes could interleave two frames on one pipe | S1 | covered by every session test | `writeMux` serialises writes and applies a 2-minute deadline when the sink supports one |
| 20 | `StderrTail` raced with the copier goroutine | S2 | `go test -race` would report it; currently BLOCKED (no gcc) | mutex around the tail buffer |

## Auth, config and CLI correctness

| # | Defect | Sev | Evidence | Fix |
|---|---|---|---|---|
| 21 | A stored or typed profile id could escape the private directory (`../x`) | S1 | `TestValidProfileIDRejectsTraversal`, `TestProfilePathRejectsInvalidID` | `ValidProfileID` charset whitelist, ≤64 chars, no leading `-`/`_` |
| 22 | A symlink or hard link at a credential path redirected reads/writes | S1 | `TestLoadProfileRefusesSymlink`, `TestSaveProfileRefusesDirectory` | `checkStateFile`: reject symlink, non-regular, `nlink>1` (POSIX) |
| 23 | Refresh could swap identity or account | S1 | `TestRefreshRefusesIdentitySwap`, `TestRefreshRotatesBothTokens` | `RefreshTokens` refuses a changed `previousAccountId` and a post-refresh account change |
| 24 | Reauth printed an `authorize` URL carrying `id_token_hint`, i.e. a credential | S2 | `TestRedactURLDropsSecrets` | URL is not printed when a profile with an ID token exists (`hideURL`); otherwise `security.RedactURL` |
| 25 | Unknown `mode` in `state.json` fell through to a provider | S2 | `TestUnknownProviderModeFailsClosed` | `default:` → `unknown provider mode %q`, fail closed |
| 26 | API-key mode demanded a ChatGPT profile, so `cwl models` failed without one | S2 | `TestAPIKeyModeNeedsNoChatGPTProfile` | commands `resolve(false)`; `providerConfig` is the only place that says what a mode needs |
| 27 | `cwl models` dereferenced a nil profile | S1 | same test | nil guard; label is `OpenAI API key` |
| 28 | `resume` could attach a plan-owned thread with no signed-in account | S2 | `TestResumeRefusesForeignAccount`, `TestResumeRefusesProviderCrossing` | refuse when `ProfileID != ""` and no profile is active |
| 29 | `updateSession` could rewrite another session's row | S2 | `TestSessionUpdateIsScopedToLocalID` | exact local id match; returns `error` |
| 30 | A repaint could overwrite the prompt with stale input | S3 | `TestTermPreservesLineAcrossCallers` | `term` owns one reader goroutine feeding a queue; a read line is carried to the next caller |

## Remaining limitations (not fixed, documented)

- **`go test -race` is BLOCKED on this host**: `CGO_ENABLED=1` has no `gcc`.
  The race-sensitive fixes above (#10, #15, #20) are reasoned, not
  race-verified.
- **Windows has no deliverable SIGTERM.** `signalTerm` falls back to
  `CTRL_BREAK`; `supportsSigterm=false` and the SIGTERM test skips. Console
  control events need a console, so a service-hosted run cannot be interrupted
  this way.
- **A pre-response delta from a foreign turn is indistinguishable** from the
  real one: both arrive after `turn/start` is written and before its response,
  and the stream carries no other discriminator. It is bound by id and becomes
  stale for every later frame (test 3 vs test 8). Ceiling: only a server that
  echoes a request id on deltas would remove this ambiguity.
- Live sign-in and live inference are untested: they need operator consent and
  consume plan allowance.

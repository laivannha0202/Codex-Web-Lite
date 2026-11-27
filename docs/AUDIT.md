# Audit — streaming, lifecycle, concurrency, isolation

Phase 2 scope: the Go source at baseline `f9fb45a`. Phase 3 scope: baseline
`1b9ded3`, re-auditing what the Phase 2 fixes themselves introduced (a global
response hook, a replay map that evicted live ids, an unbounded critical push, an
adopted unknown turn id, a forced end that left native work running, no Windows
hard-link check, a credential URL in another process's argv). Every finding below
was reproduced from the code or a failing test before it was fixed, and each has
a regression test. Run `go test -count=1 ./...` to execute them.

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

## Phase 3 audit (2026-11-27, baseline `1b9ded3`)

Severity as above. Columns: defect, severity, evidence, fix.

### Streaming backpressure (B)

| # | Defect | Sev | Evidence | Fix |
|---|---|---|---|---|
| 31 | A critical event (`push`) blocked without a ceiling while holding the protocol reader: one wedged terminal froze **every** turn, not just its own | S1 | `TestStalledConsumerFailsExplicitly` | queue bounded in events *and* bytes (`turnQueueEvents=256`, `turnQueueBytes=1 MiB`); a wait past `PushTimeout` ends the turn as `failed` with an explicit reason, never a silent drop and never an unbounded block |
| 32 | The drop notice for shed optional events was queued behind the very backlog it described, so a stopped-then-resuming consumer learned nothing | S1 | `TestOptionalEventsShedUnderBackpressure` | the notice travels *with* the terminal chunk and is delivered before it; a turn that lost its consumer keeps notice + status available for `FinalGrace` (30 s) instead of losing the outcome |
| 33 | Pre-response staging was unbounded: a server could hold arbitrary memory before answering `turn/start` | S2 | `TestPreResponseBurstIsStagedInOrder` | 8 turns × 2 MiB, 8 MiB total, 60 s TTL, 64 evicted keys; overflow fails the turn with a reason and replays nothing out of order |

### Turn ownership (C)

| # | Defect | Sev | Evidence | Fix |
|---|---|---|---|---|
| 34 | The first unknown turn id seen after `turn/start` was adopted as this turn's identity, so a foreign turn's deltas and `turn/completed` became this turn's transcript and status | S1 | `TestForeignCompletionBeforeStartIsNotAdopted` | events with an id but no confirmed ownership are staged under `${thread}\x00${turn}`; only the `turn/start` response binds the id, and only that key is replayed |
| 35 | An approval or question for a turn this client does not own reached the operator | S1 | `TestStaleApprovalIsRefused` | `approvalTurn` resolves ownership exactly; unowned or stale prompts are answered `{"decision":"cancel"}` / `-32000` without prompting |
| 36 | `Turn.ID` was written by the reader and read by the CLI without a lock | S2 | `-race` (`go test -race ./...` now passes) | `idMu sync.RWMutex` around every access |

### Process lifecycle (D)

| # | Defect | Sev | Evidence | Fix |
|---|---|---|---|---|
| 37 | `ForceEnd` marked the turn `interrupted` while the native child kept working: a fabricated completion | S1 | `TestForceEndPoisonsConnection` | the connection is poisoned, every turn ends, and the process *tree* is killed (Windows Job object with `KILL_ON_JOB_CLOSE`, POSIX `Kill(-pgid)`); later `StartTurn` returns `ErrPoisoned` |
| 38 | `Process.Stop` could wait forever, and only the direct child was signalled, so grandchildren survived | S1 | `TestConcurrentCloseIsSafe`, `TestForceEndPoisonsConnection` | bounded phases (stdin close → grace → tree kill → grace/2 → explicit error); `Kill` is idempotent and tolerates `os.ErrProcessDone` |

### RPC replay and concurrency (E)

| # | Defect | Sev | Evidence | Fix |
|---|---|---|---|---|
| 39 | A **global** response hook let one call's result be bound as another call's identity | S1 | `TestResponseHookIsScopedToItsRequest` | the hook is per call (`WithResponseHook` in `CallOpt`) and runs on the reader inside that request's `pendingCall` |
| 40 | The `seen` replay map was cleared when full, so a *live* request id could be re-executed or re-answered contradictorily | S1 | `TestReplayWindowKeepsActiveIDs` | `answeredEntry{seq, frame, at, inUse}`; executing ids are never evicted, and a retransmission gets the **byte-identical** reply (`TestDuplicateServerRequestAnsweredOnce`, `TestStringAndIntIDShareIdentity`) |
| 41 | A response for an unknown or cancelled request was re-dispatched as a request, which the server saw as a duplicate id | S1 | `TestResponseToCancelledCallIsAnswered` | answered explicitly `-32600 "response to unknown or cancelled request"` |
| 42 | A short write was reported as success; later frames queued behind a dead pipe | S1 | `TestShortWriteRetiresConnection` | `io.ErrShortWrite` on a short write, `writeMux.broken` + `shutdown`, so later calls fail fast |
| 43 | A handler that blocked the reader was invisible: frames behind it were dropped with no signal | S1 | `TestStalledNotifyRetiresConnection` | watchdog on `frameStart`/`inFrame` past `ReadTimeout` (30 s) retires the connection with `ErrReaderStalled`; `SetReadTimeout` for tests |
| 44 | Every frame spawned a goroutine to call `Notify`, reordering handler work | S3 | `-race`, `TestSlowConsumerKeepsEveryCriticalEvent` | `Notify` runs directly on the reader; a handler must not block, and the watchdog enforces it |

### Windows security (F)

| # | Defect | Sev | Evidence | Fix |
|---|---|---|---|---|
| 45 | The credential root inherited read access from its parent (`AppData\Roaming`) and only *reported* that, leaving state readable by another principal | S1 | `TestResolveRestrictsRoot`, `internal/config/acl_windows.go` | `secureDir` writes an owner+SYSTEM+Administrators protected DACL (`D:P(...)`) at resolve time, then `CheckPrivateDir` verifies owner, DACL and inherited ACEs on both root and profiles |
| 46 | A hard link at a credential path was undetectable on Windows: `os.FileInfo` cannot answer it | S1 | `checkStateFile` via `GetFileInformationByHandle` (`NumberOfLinks`) | open handle and reject `n>1`; POSIX uses `Stat_t.Nlink` |
| 47 | A reauthorization URL carrying `id_token_hint` (a credential) went through `rundll32` argv, readable by any process of the same user | S2 | `TestReauthorizeDoesNotPrintTokenURL` + `internal/cli/shellopen_windows.go` | in-process `ShellExecuteW`, so no child argv carries the URL |

### Verification (G)

`-race` is no longer blocked: a mingw-w64 toolchain is installed, and
`go test -race ./...` passes all eight packages. The race-sensitive fixes above
(#36, #37, #44) are race-verified, and the one test-side race
(`TestSecondSignalExitsImmediately` reading a child-filled `bytes.Buffer`) was
fixed with a locked buffer.

## Remaining limitations (not fixed, documented)

- **`-race` needs cgo, i.e. a C compiler on the host.** It is present here
  (`D:\tools\mingw`); a host without one cannot run the race build, and
  that is an environment gate, not a code path. CI is still BLOCKED by the
  GitHub account billing lock (`docs/PROGRESS.md`).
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

## Phase 3.1 audit (2026-11-27, baseline `bf67420`)

Scope: unwanted OS side effects. The defect was reported, not hypothesised: the
system browser opened `https://chatgpt.com/settings/usage` during test runs.

| # | Defect | Sev | Evidence | Fix |
|---|---|---|---|---|
| 48 | `cmdUsage` called `openBrowser` unconditionally, so a plain `cwl usage` — and every `go test` run of the CLI — launched the real system browser | S2 (unwanted OS side effect, untestable) | `TestUsagePointsAtChatGPTSettings` invoked the command; the browser opened | `usage` prints `planUsageURL` and returns; the launch is opt-in |
| 49 | The browser launch was a package function, so no test could prove a command had no side effect | S2 | the same test could only assert on stdout | `var openInBrowser = openBrowser` (`internal/cli/term.go`); `newFakeEnv` replaces it with a recorder, so every CLI test is side-effect free |
| 50 | No `--open` and no argument rejection: `cwl usage extra` was silently ignored | S3 | `TestUsageRejectsUnexpectedArguments` | `flagBool(args, "open")`; any leftover argument is an error |
| 51 | A failed launch was a stderr note with exit 0 | S3 | `TestUsageOpenReportsLauncherFailure` | an explicitly requested launch that fails returns `usage: …` and exit 1 |
| 52 | `TestDoctorReportsCodexAndState` accepted exit 0 *or* 1 and never asserted the `FAIL` line, so it could not catch doctor reporting `codex FAIL` while exiting 0 | S2 (falsified exit-code contract) | the test passed on both codes | pinned to exit 1 plus a `FAIL` line; `docs/PROGRESS.md` row that recorded `codex FAIL` with exit 0 was corrected |

Interactive OAuth login is unchanged and still opens the browser through the
same injected operation: only `login` and `usage --open` reach it. Startup,
`doctor`, `run`, `chat`, `resume`, `models`, `account`, `sessions`, `logout`,
`uninstall` and token refresh never do.

# Run lifecycle: afm run composition, modes and exit codes

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline.

## Scope
- How `afm run` (`afm:cmd/afm/run.go`) validates its command line before anything is created, composes the
  engine run with transports, holds after the result per mode (`dashboard`/`core`), stops a pass by the drain
  result (`afm:cmd/afm/run_stop.go`), and maps outcomes to exit codes (`afm:cmd/afm/exit.go`).
- Part of the run-lifecycle family: engine ownership — [run-lifecycle](../run-lifecycle/spec.md); resume and
  offline control — [run-lifecycle-resume](../run-lifecycle-resume/spec.md).
- Out of scope: HTTP routes and readiness endpoint ([http-api](../http-api/spec.md)), MCP
  ([mcp-serve](../mcp-serve/spec.md)), Docker re-exec ([execution-environment-docker](../execution-environment-docker/spec.md)),
  `repeat` and flow format ([flow-config](../flow-config/spec.md)).

## Terms
- **Hold** — keeping the HTTP server up after `Wait` returned so clients can read the final state.
- **Silent exit** — `ExitError{Silent: true}`: the process exits with the code without a usage dump.
- **Stop** — what ends a pass after `engine.Open`: `Shutdown` while the server is up, server shutdown, `Close`.
- **Drain period** — how long one `Shutdown` attempt of a stop may wait: 5 min while no stop was requested,
  30 s once SIGINT came (before the stop or during it).

## Requirements

### RUN-R40 Refusals happen before anything is created
`afm run` rejects, before any `.afm/runs`, worktree, container, run or agent exists: contradictory pipeline
flags, an invalid `AFM_EXIT_ON_FAIL` value (without echoing the value), an unknown `--mode`, `--mode core`
without a positive port, invalid MCP flags, and a refused `--task` (empty, over 1 MiB, URL with credentials,
unreadable file). Invalid `--worktree` names are rejected before worktree resolution.

Evidence: `afm:cmd/afm/run_mode_test.go` `TestRunMain_RefusedModeCreatesNothing`;
`afm:cmd/afm/run_exit_on_fail_test.go` `TestExitOnFailInvalidEnvPreflight`; `afm:cmd/afm/run_task_test.go`
`TestRunTask_RefusalsCreateNothing`; `afm:cmd/afm/run_mcp_test.go` `TestRunMCPRefusedFlagsCreateNothing`;
`afm:cmd/afm/run.go` `newRunCmdWith`; `afm:docs/core-mode.md`.

#### RUN-S40 Core without API
- GIVEN `server.port: 0` in config
- WHEN `afm run --mode core flow.yaml` runs
- THEN it exits non-zero with `--mode core needs the HTTP API`, no `.afm/runs` exists and no stage ran.

### RUN-R41 Launch modes are explicit
`--mode` accepts `dashboard` (default, also for empty) and `core`; core serves the HTTP API without the Web UI.
afm derives the engine policies `HumanControl` and `AssistantAvailable` from a positive API port, never from the
mode; the mode is reported to clients as is.

Evidence: `afm:cmd/afm/run_mode_test.go` `TestParseLaunchMode`, `TestLaunchModeValidate`;
`afm:cmd/afm/run_core_lifetime_test.go` `TestDockerReExec_CarriesModeAndPort`; `afm:cmd/afm/run_mode.go`;
`afm:cmd/afm/run.go` `executeFlow`.

### RUN-R42 Composition order around the engine
For each pass `executeFlow` opens the workspace, calls `engine.Open`, starts the HTTP server, calls `Start`,
waits with a non-cancelling ctx, holds, then stops the pass (RUN-R47): `Shutdown` while the server is up, server
shutdown, and `Close` last. Every way out after a successful `Open` takes that one stop, so a `Start` failure, an
error result or a refused server still drains and closes what was opened; an `Open` failure has nothing to close.
Interrupt via the signal ctx passed to `Start` cancels the run; `Wait` still reports the interrupted result.

Evidence: `afm:cmd/afm/run_core_lifetime_test.go` `TestCoreChild_InterruptDrainsActiveAssistantTurn`;
`afm:cmd/afm/run_stop_test.go` `TestStopRun_DrainedRunStopsTheServerThenClosesTheRun`;
`afm:cmd/afm/run.go` `executeFlow`; `afm:cmd/afm/run_stop.go` `stopRun`; `afm:AGENTS.md` "Composition and shared
policies".

### RUN-R43 Hold after the result depends on the mode
After a non-failed result: core prints `api: holding the final state until interrupted` and holds until SIGINT,
then exits 0; dashboard holds at least 5 s and while UI clients stay connected, at most 2 min; between `repeat`
cycles both hold the short inter-cycle grace and reuse the port. A failure under exit-on-fail, an error result
or a budget-held run without API does not hold.

Evidence: `afm:cmd/afm/run_core_lifetime_test.go` `TestExecuteFlow_CoreHoldsUntilContextCancel`,
`TestCoreChild_InterruptInFinalHoldExitsZero`, `TestCoreChild_RepeatTwoCyclesThenFinalHold`,
`TestExecuteFlow_CoreExitOnFailDoesNotHold`, `TestCoreChild_ExitOnFailExitsOneWithoutHold`;
`afm:cmd/afm/run_dashboard_drain_test.go` `TestWaitForDashboardDrain_NoClients_ReturnsAfterMinGrace`,
`TestWaitForDashboardDrain_StopsAtMaxGraceIfClientNeverDisconnects`;
`afm:cmd/afm/run_exit_on_fail_test.go` `TestExitOnFailDashboardDrain`; `afm:cmd/afm/run.go` `holdAfterResult`.

#### RUN-S41 Interrupt during the final core hold
- GIVEN a core run that reached its result and is holding
- WHEN SIGINT arrives
- THEN the process drains and exits 0.

### RUN-R44 Exit codes
`afm run` exits 0 on a completed run; 1 (silent, one stderr line naming stage, reason and run dir, joined
persistence errors on extra lines) when a committed stage failure stopped the run — a committed failure wins
over a concurrent SIGINT; 130 with `interrupted — run afm run again to resume` on SIGINT cancellation outside the
final hold; 75 when a run without API is held by a budget (lists held scopes and how to continue); 1 (silent) when
the stop did not drain the run (RUN-R47) and the run had no code of its own — a code the run set stays; 1 with
usage for other errors. Under Docker the container's exit code is propagated.

Evidence: `afm:cmd/afm/run_exit_on_fail_test.go` `TestExitOnFailExitError`, `TestExitOnFailSignal`,
`TestExitOnFailJoinedError`, `TestExitOnFailSingleLineReason`; `afm:cmd/afm/exit_test.go`
`TestRunExitError_InterruptIsNotAUsageError`, `TestRunMain_ExitErrorSilentSuppressesPrinting`;
`afm:cmd/afm/run_core_lifetime_test.go` `TestCoreChild_InterruptBetweenCyclesExits130`;
`afm:cmd/afm/budget_integration_test.go` `TestBudgetIntegration_HeldRunWithoutAPIExits75`;
`afm:cmd/afm/run_stop_test.go` `TestWithStopError_KeepsTheRunsExitCode`;
`afm:cmd/afm/exit.go` `runExitError`; `afm:cmd/afm/main.go` `runMain`; `afm:cmd/afm/run.go` `budgetHeldExit`.

#### RUN-S42 Exit on fail
- GIVEN `AFM_EXIT_ON_FAIL=1` and a script stage that exits 7
- WHEN `afm run --port=0` runs
- THEN the exit code is 1, stderr has exactly one `afm: stage` line with `exit status 7` and the run dir, no
  usage, and the journal records `flow_started`, `flow_failed` and the stage `failed`.

### RUN-R45 Exit-on-fail resolution and engine behaviour
`--exit-on-fail` overrides `AFM_EXIT_ON_FAIL` (`1/true/yes/on`, `0/false/no/off`, empty = off). With it the first
stage committed as `failed` cancels the run and waits for agents; `retrying`, `hook_failed` and a CAS-miss do not
stop it; a resumed run with an already failed stage and `auto_recover: false` stops before starting agents.

Evidence: `afm:cmd/afm/run_exit_on_fail_test.go` `TestExitOnFailResolver`, `TestExitOnFailDefault`,
`TestExitOnFailNonTerminalBoundaries`, `TestExitOnFailRepeat`; `engine:internal/orchestrator/exit_on_fail_test.go`
`TestExitOnFailCommittedTransition`, `TestExitOnFailRetry`, `TestExitOnFailStartupBeforeAgentStarts`,
`TestExitOnFailStartupAutoRecover`; `engine:internal/orchestrator/exit_on_fail_internal_test.go`
`TestExitOnFailCASMissIsNotAFailure`; `afm:docs/stage-lifecycle.md` "Exit on stage failure".

### RUN-R46 New run versus resume from the CLI
`afm run` resumes by default. `--task`, `--worktree-clear` and `--worktree-clear-force` force a new run; a task is
saved as `task.md` (0600) in the run directory and reused on resume and in every repeat cycle.

Evidence: `afm:cmd/afm/run_task_test.go` `TestRunTask_ReachesAgentAndRunDir`, `TestRunTask_ResumeKeepsTask`,
`TestRunTask_RepeatCarriesTask`; `afm:cmd/afm/run.go` (`forceNewRun`); `afm:docs/core-mode.md` "Initial task".

### RUN-R47 A pass stops by the drain result, with one retry
The stop calls `Shutdown` with the drain period that applies when it starts; a SIGINT, given before the stop or
during it, ends that attempt at once, so the engine interrupts an active Assistant turn. Without SIGINT the first
attempt lets the Assistant work through its accepted queue for up to 5 min. A period, not one call, bounds an
attempt: while the engine reports work still running before the period ends (it gives an interrupted Assistant turn
only a few seconds per call), afm calls `Shutdown` again, so the first attempt's last call may outlast its period
by those seconds. On `nil` afm stops the server, waiting for its requests, then calls `Close`. On `ErrNotDrained`
it keeps the server up and gives exactly one retry with the period that applies then, chosen from one look at
SIGINT — 30 s once SIGINT came — after printing `afm: shutdown: <pending> still running; waiting up to <period>
more`; a SIGINT during a 5-min retry ends it at once. A drain counts only if its answer came before the retry
ended, and then ends the stop as `nil` does. The retry's end is final: work still running then has not finished,
even if the `Shutdown` call still waiting then reports a drain later. In that case, or on another `Shutdown` error,
afm closes the server without waiting, dropping every connection — WebSockets and requests still being read
included — waits for that call, prints `afm: shutdown: <pending> did not finish; stopping without a drain`, where
`<pending>` is the work the engine reported last (in an answer within the retry or in the answer of the call that
waited at its end), and calls `Close` (its error is printed as `afm: close: …`). The drain and `Close` errors reach
the caller (`errors.Is` with `engine.ErrNotDrained`): the cycle that stopped so is the last one, no `keep_runs`
cleanup follows it, and its own outcome sets the exit code — 130 for SIGINT between cycles — or 1 when it has none
(RUN-R44). A repeated flow starts its next cycle only after the previous cycle's server stopped, on the same port.

Evidence: `afm:cmd/afm/run_stop_test.go` `TestStopRun_DrainedRunStopsTheServerThenClosesTheRun`,
`TestStopRun_UndrainedRunIsRetriedOnceThenStoppedWithoutADrain`, `TestStopRun_RetryThatDrainsEndsTheStopNormally`,
`TestStopRun_PeriodOutlastsTheEnginesBoundedWait`, `TestStopRun_RetryEndsOnTimeWhileAShutdownCallStillWaits`,
`TestStopRun_ForcedStopNamesTheWorkTheEngineReportedLast`,
`TestDrainUntil_DrainAnsweredAfterTheRetryEndedDoesNotCount`,
`TestDrainUntil_DrainAnsweredPastTheDeadlineBeforeTheContextNoticedDoesNotCount`,
`TestStopRun_CtrlCCutsTheLongAttemptAndTheRetryWaitsTheShortPeriod`,
`TestStopRun_CtrlCDuringTheLongRetryStopsWithoutWaiting`, `TestStopRun_OtherShutdownErrorIsNotRetried`,
`TestStopRun_ForcedStopDropsEveryConnectionBeforeTheRunCloses`,
`TestRetryPeriod_CtrlCDuringTheChoiceNeverLeavesALongRetryItCannotEnd`, `TestWithStopError_KeepsTheRunsExitCode`,
`TestRepeatLoop_StopThatDidNotDrainStartsNoNextCycle`, `TestRepeatLoop_StopThatDidNotDrainKeepsEveryRun`,
`TestCoreChild_StopBetweenCyclesWaitsForTheAssistantTurnWithTheAPIUp`,
`TestCoreChild_InterruptedStopRetriesWithTheAPIUpUntilTheTurnEnds`,
`TestCoreChild_StuckWorkerIsStoppedAfterOneRetryWithExitCodeOne`,
`TestCoreChild_InterruptBetweenCyclesWithAStuckWorkerExits130`; `afm:pkg/server/close_test.go`
`TestCloseDropsARequestStillBeingRead`, `TestCloseEndsAWebSocketWhoseWriteIsBlocked`;
`afm:cmd/afm/run_stop.go` `stopRun`, `drainRun`, `drainUntil`, `drainWithin`;
`afm:cmd/afm/run_repeat.go` `cycleLoop.run`; `afm:docs/stage-lifecycle.md` "Stopping afm run".

#### RUN-S43 A stop nobody requested waits for the Assistant turn
- GIVEN a core run with `repeat` whose Assistant turn runs when the inter-cycle hold ends
- WHEN the first cycle stops
- THEN `/api/runtime` keeps serving the first run (not ready) and the turn is not interrupted; once the turn ends,
  the server stops and the next cycle serves its run on the same port; nothing is reported.

#### RUN-S44 A retry after SIGINT keeps the API up for its whole period
- GIVEN a core run in its final hold whose Assistant turn survives SIGINT
- WHEN SIGINT arrives and the turn ends during the retry, later than the engine waits for it in one `Shutdown` call
- THEN afm prints `afm: shutdown: assistant still running; waiting up to 30s more` once, `/api/runtime` answers
  6 s into the retry, and the process exits 0 with the port and the run's lock released.

#### RUN-S45 Work that outlives the retry
- GIVEN a core run in its final hold whose Assistant turn survives SIGINT and outlives the retry
- WHEN SIGINT arrives and the turn ends after the retry, while the engine still waits for it in a `Shutdown` call
- THEN afm announces exactly one retry, `/api/runtime` no longer answers once the retry is over, afm prints
  `afm: shutdown: assistant did not finish; stopping without a drain`, exits 1 and releases the port.

#### RUN-S46 SIGINT between cycles with work that outlives the retry
- GIVEN a core run with `repeat` in its inter-cycle hold whose Assistant turn survives SIGINT and outlives the retry
- WHEN SIGINT arrives
- THEN afm prints `afm: shutdown: assistant did not finish; stopping without a drain` and
  ``afm: interrupted — run `afm run` again to resume``, starts no next cycle, exits 130 and releases the port.

## Errors and rejections
| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| RUN-E40 | `--mode` not dashboard/core | `--mode "x": want dashboard or core`, nothing created | `TestRunMain_RefusedModeCreatesNothing` |
| RUN-E41 | core with port ≤ 0 | `--mode core needs the HTTP API…` | same |
| RUN-E42 | invalid `AFM_EXIT_ON_FAIL` | error naming the variable, value not echoed | `TestExitOnFailInvalidEnvPreflight` |
| RUN-E43 | `--listen-any-port` with `--port` | error before run | `afm:cmd/afm/run.go` (untested) |
| RUN-E44 | stage failure under exit-on-fail | exit 1, silent | `TestExitOnFailExitError` |
| RUN-E45 | budget hold, no API | exit 75 | `TestBudgetIntegration_HeldRunWithoutAPIExits75` |
| RUN-E46 | run not drained when the one retry ends | connections dropped at once, WebSockets included, the work the engine reported last named, no next cycle and no `keep_runs` cleanup, exit 1 unless the cycle set a code (130 for SIGINT between cycles) | `TestCoreChild_StuckWorkerIsStoppedAfterOneRetryWithExitCodeOne`, `TestCoreChild_InterruptBetweenCyclesWithAStuckWorkerExits130` |

## Coverage gaps and discrepancies
- **RUN-G40** (doc-only): only SIGINT is a clean stop; SIGTERM does not drain (`afm:docs/core-mode.md`). Code
  registers only `os.Interrupt` (`signal.NotifyContext`), no test asserts SIGTERM behaviour.
- **RUN-G41** (resolved by RUN-R47): the composition order (Shutdown before server shutdown, Close last) was
  code-only; `TestStopRun_*` now pins the order of the stop, and the core child tests observe the server during
  the drain.
- **RUN-G42** (untested): `--listen-any-port` combined with `--port` refusal.

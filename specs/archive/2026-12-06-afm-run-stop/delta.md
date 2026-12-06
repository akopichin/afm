# afm run stops a pass by the drain result, with one retry

## ADDED

### Requirement: run-lifecycle-cli/RUN-R47 — A pass stops by the drain result, with one retry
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

#### Scenario: RUN-S43 — A stop nobody requested waits for the Assistant turn
- GIVEN a core run with `repeat` whose Assistant turn runs when the inter-cycle hold ends
- WHEN the first cycle stops
- THEN `/api/runtime` keeps serving the first run (not ready) and the turn is not interrupted; once the turn ends,
  the server stops and the next cycle serves its run on the same port; nothing is reported.

#### Scenario: RUN-S44 — A retry after SIGINT keeps the API up for its whole period
- GIVEN a core run in its final hold whose Assistant turn survives SIGINT
- WHEN SIGINT arrives and the turn ends during the retry, later than the engine waits for it in one `Shutdown` call
- THEN afm prints `afm: shutdown: assistant still running; waiting up to 30s more` once, `/api/runtime` answers
  6 s into the retry, and the process exits 0 with the port and the run's lock released.

#### Scenario: RUN-S45 — Work that outlives the retry
- GIVEN a core run in its final hold whose Assistant turn survives SIGINT and outlives the retry
- WHEN SIGINT arrives and the turn ends after the retry, while the engine still waits for it in a `Shutdown` call
- THEN afm announces exactly one retry, `/api/runtime` no longer answers once the retry is over, afm prints
  `afm: shutdown: assistant did not finish; stopping without a drain`, exits 1 and releases the port.

#### Scenario: RUN-S46 — SIGINT between cycles with work that outlives the retry
- GIVEN a core run with `repeat` in its inter-cycle hold whose Assistant turn survives SIGINT and outlives the retry
- WHEN SIGINT arrives
- THEN afm prints `afm: shutdown: assistant did not finish; stopping without a drain` and
  ``afm: interrupted — run `afm run` again to resume``, starts no next cycle, exits 130 and releases the port.

### Errors: run-lifecycle-cli

| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| RUN-E46 | run not drained when the one retry ends | connections dropped at once, WebSockets included, the work the engine reported last named, no next cycle and no `keep_runs` cleanup, exit 1 unless the cycle set a code (130 for SIGINT between cycles) | `TestCoreChild_StuckWorkerIsStoppedAfterOneRetryWithExitCodeOne`, `TestCoreChild_InterruptBetweenCyclesWithAStuckWorkerExits130` |

### Terms: run-lifecycle-cli

- **Stop** — what ends a pass after `engine.Open`: `Shutdown` while the server is up, server shutdown, `Close`.
- **Drain period** — how long one `Shutdown` attempt of a stop may wait: 5 min while no stop was requested,
  30 s once SIGINT came (before the stop or during it).

## MODIFIED

### Requirement: run-lifecycle-cli/RUN-R42 — Composition order around the engine
For each pass `executeFlow` opens the workspace, calls `engine.Open`, starts the HTTP server, calls `Start`,
waits with a non-cancelling ctx, holds, then stops the pass (RUN-R47): `Shutdown` while the server is up, server
shutdown, and `Close` last. Every way out after a successful `Open` takes that one stop, so a `Start` failure, an
error result or a refused server still drains and closes what was opened; an `Open` failure has nothing to close.
Interrupt via the signal ctx passed to `Start` cancels the run; `Wait` still reports the interrupted result.

Evidence: `afm:cmd/afm/run_core_lifetime_test.go` `TestCoreChild_InterruptDrainsActiveAssistantTurn`;
`afm:cmd/afm/run_stop_test.go` `TestStopRun_DrainedRunStopsTheServerThenClosesTheRun`;
`afm:cmd/afm/run.go` `executeFlow`; `afm:cmd/afm/run_stop.go` `stopRun`; `afm:AGENTS.md` "Composition and shared
policies".

### Requirement: run-lifecycle-cli/RUN-R44 — Exit codes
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

### Gaps: run-lifecycle-cli

- **RUN-G41** (resolved by RUN-R47): the composition order (Shutdown before server shutdown, Close last) was
  code-only; `TestStopRun_*` now pins the order of the stop, and the core child tests observe the server during
  the drain.

### Scope: run-lifecycle-cli

- How `afm run` (`afm:cmd/afm/run.go`) validates its command line before anything is created, composes the
  engine run with transports, holds after the result per mode (`dashboard`/`core`), stops a pass by the drain
  result (`afm:cmd/afm/run_stop.go`), and maps outcomes to exit codes (`afm:cmd/afm/exit.go`).

## REMOVED

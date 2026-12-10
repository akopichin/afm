# Run lifecycle: how afm run stops

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline; updated for afm engine `v1.3.0`.

## Scope
- What ends an `afm run` pass (`afm:cmd/afm/run_stop.go`): the stop signal that starts at the beginning of the command,
  the drain with one retry, the bounded server stop, and who closes the workspace.
- Split from [run-lifecycle-cli](../run-lifecycle-cli/spec.md), which keeps validation, composition, holds and exit
  codes; it shares the `RUN` prefix and uses `RUN-R47`, `RUN-R50`–`RUN-R59` here.
- Out of scope: engine `Shutdown`/`Close` semantics ([run-lifecycle](../run-lifecycle/spec.md)), HTTP routes
  ([http-api](../http-api/spec.md)), the host that stops a run ([mcp-serve-host](../mcp-serve-host/spec.md)).

## Terms
- **Stop request** — SIGINT or SIGTERM received by `afm run`; both mean the same clean stop.
- **Drain period** — how long one `Shutdown` attempt may wait: 5 min (`DrainPeriod`) while no stop request came,
  30 s (`RequestedDrainPeriod`) for the retry once one came. A request during an attempt ends it at once.
- **Server stop period** — 15 s (`ServerStopPeriod`) that the server waits for its requests after a drain.
- **Interrupted bound** — `runstop.Interrupted`, 110 s: the workflow's wait for its agents (`engine.AgentDrainTimeout`,
  10 s) and a hook flush (10 s), the retry (30 s) with the engine's emergency wait (`engine.EmergencyDrainTimeout`,
  5 s) its last call may add, the server stop (15 s), the engine's own `Close` drain (`engine.CloseDrainTimeout`,
  30 s) and its hook flush (10 s); the longest a stop of an interrupted run takes.

## Requirements

### RUN-R47 A pass stops by the drain result, with one retry
The stop calls `Shutdown` with the drain period that applies when it starts; a stop request (SIGINT or SIGTERM,
RUN-R50), given before the stop or during it, ends that attempt at once, so the engine interrupts an active
Assistant turn: that first attempt waits only the few seconds the engine itself gives the turn, not 30 s. Without a
stop request the first
attempt lets the Assistant work through its accepted queue for up to 5 min. A period, not one call, bounds an
attempt: while the engine reports work still running before the period ends (it gives an interrupted Assistant turn
only a few seconds per call), afm calls `Shutdown` again, so the first attempt's last call may outlast its period
by those seconds. On `nil` afm stops the server, waiting for its requests for at most 15 s (`ServerStopPeriod`), and
drops the connections still open after that, printing `afm: server shutdown: requests still open after 15s, their
connections dropped: …`; the error reaches the caller, so the exit code is not 0, and `Close` runs anyway. On
`ErrNotDrained` it keeps the server up and gives exactly one retry with the period that applies then, chosen from
one look at the stop request — 30 s once it came — after printing `afm: shutdown: <pending> still running; waiting up to <period>
more`; a stop request during a 5-min retry ends it at once. A drain counts only if its answer came before the retry
ended, and then ends the stop as `nil` does. The retry's end is final: work still running then has not finished,
even if the `Shutdown` call still waiting then reports a drain later. In that case, or on another `Shutdown` error,
afm closes the server without waiting, dropping every connection — WebSockets and requests still being read
included — waits for that call, prints `afm: shutdown: <pending> did not finish; stopping without a drain`, where
`<pending>` is the work the engine reported last (in an answer within the retry or in the answer of the call that
waited at its end), and calls `Close` (its error is printed as `afm: close: …`). The drain and `Close` errors reach
the caller (`errors.Is` with `engine.ErrNotDrained`): the cycle that stopped so is the last one, no `keep_runs`
cleanup follows it, and its own outcome sets the exit code — 130 after a stop request between cycles — or 1 when it has none
(RUN-R44); a server stop error alone also forbids exit 0. A repeated flow starts its next cycle only after the previous cycle's server stopped, on the same port.

Evidence: `afm:cmd/afm/run_stop_test.go` `TestStopRun_DrainedRunStopsTheServerThenClosesTheRun`,
`TestStopRun_UndrainedRunIsRetriedOnceThenStoppedWithoutADrain`, `TestStopRun_RetryThatDrainsEndsTheStopNormally`,
`TestStopRun_PeriodOutlastsTheEnginesBoundedWait`, `TestStopRun_RetryEndsOnTimeWhileAShutdownCallStillWaits`,
`TestStopRun_ForcedStopNamesTheWorkTheEngineReportedLast`,
`TestDrainUntil_DrainAnsweredAfterTheRetryEndedDoesNotCount`,
`TestDrainUntil_DrainAnsweredPastTheDeadlineBeforeTheContextNoticedDoesNotCount`,
`TestStopRun_CtrlCCutsTheLongAttemptAndTheRetryWaitsTheShortPeriod`,
`TestStopRun_CtrlCDuringTheLongRetryStopsWithoutWaiting`, `TestStopRun_OtherShutdownErrorIsNotRetried`,
`TestStopRun_ForcedStopDropsEveryConnectionBeforeTheRunCloses`,
`TestStopRun_StalledClientCannotHoldTheServerStopAfterADrain`,
`TestRetryPeriod_CtrlCDuringTheChoiceNeverLeavesALongRetryItCannotEnd`, `TestWithStopError_KeepsTheRunsExitCode`,
`TestRepeatLoop_StopThatDidNotDrainStartsNoNextCycle`, `TestRepeatLoop_StopThatDidNotDrainKeepsEveryRun`,
`TestCoreChild_StopBetweenCyclesWaitsForTheAssistantTurnWithTheAPIUp`,
`TestCoreChild_InterruptedStopRetriesWithTheAPIUpUntilTheTurnEnds`,
`TestCoreChild_StuckWorkerIsStoppedAfterOneRetryWithExitCodeOne`,
`TestCoreChild_InterruptBetweenCyclesWithAStuckWorkerExits130`; `afm:pkg/server/close_test.go`
`TestCloseDropsARequestStillBeingRead`, `TestCloseEndsAWebSocketWhoseWriteIsBlocked`;
`afm:cmd/afm/run_stop.go` `stopRun`, `stopServer`, `drainRun`, `drainUntil`, `drainWithin`;
`afm:internal/runstop/runstop.go` `DrainPeriod`, `RequestedDrainPeriod`, `ServerStopPeriod`;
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

### RUN-R50 The stop request is caught from the start of the command
`afm run` installs the SIGINT/SIGTERM context first in `RunE`; task loading (including the wait for stdin with
`--task @-`), pipeline preparation and worktree creation all run under it and one context serves every repeat
cycle. A request that ends such a step makes the command exit 130 with `afm: interrupted before the run started`;
a request that arrived during a step without a context is checked before the run and before the Docker re-exec.
No run, container or registry record is left, deferred cleanups run, and `git worktree add` and the package fetch
end with the context. Before the Docker re-exec the handler is released so that the Docker re-exec forwards signals
to the container. SIGTERM (`docker stop`, `kill`, a supervisor) therefore drains the run like Ctrl+C and exits 130
(0 in the final core hold).

Evidence: `afm:cmd/afm/run_signal_test.go` `TestCoreChild_SIGTERMStopsTheRunLikeCtrlC`,
`TestRunChild_StopDuringTaskFetchCleansUp`, `TestRunChild_StopDuringWorktreeCreationEndsGit`,
`TestRunChild_StopDuringPipelinePreparationEndsTheFetch`, `TestRun_StopRequestedDuringPreparationStartsNothing`;
`afm:cmd/afm/run_task_test.go` `TestLoadTask_StopRequestEndsTheWaitForStdin`;
`afm:cmd/afm/run.go` `signal.NotifyContext`; `afm:cmd/afm/exit.go` `preparationError`.

#### RUN-S47 SIGTERM during the run
- GIVEN a core run with a running stage agent
- WHEN the process receives SIGTERM
- THEN it drains like Ctrl+C: the agent ends, the port is free and the process exits 130.

#### RUN-S48 A request during task loading
- GIVEN `afm run --task <URL>` whose server does not answer
- WHEN SIGINT arrives
- THEN the command exits 130 well before the fetch timeout, creates no run and leaves no registry record.

### RUN-R51 One owner closes the workspace
`executeFlow` closes `Config.Workspace` with one `defer` registered before the stop, so it runs after the run's
`Close` on every path (`engine.Open` failure included); the HTTP server's `Shutdown` and `Close` never close it.

Evidence: `afm:cmd/afm/run_workspace_owner_test.go` `TestExecuteFlow_ClosesTheWorkspaceOnceAfterTheRunClosed`;
`afm:pkg/server/close_test.go` `TestServerStopLeavesTheWorkspaceToItsOwner`; `afm:pkg/server/AGENTS.md`.

## Errors and rejections
| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| RUN-E46 | run not drained when the one retry ends | connections dropped at once, WebSockets included, the work the engine reported last named, no next cycle and no `keep_runs` cleanup, exit 1 unless the cycle set a code (130 after a stop request between cycles) | `TestCoreChild_StuckWorkerIsStoppedAfterOneRetryWithExitCodeOne`, `TestCoreChild_InterruptBetweenCyclesWithAStuckWorkerExits130` |
| RUN-E47 | server requests still open after the server stop period | `afm: server shutdown: requests still open after 15s, their connections dropped: …`, exit code not 0, `Close` still runs | `TestStopRun_StalledClientCannotHoldTheServerStopAfterADrain` |
| RUN-E50 | stop request before the run started | `afm: interrupted before the run started`, exit 130, nothing created | `TestRun_StopRequestedDuringPreparationStartsNothing` |

## Coverage gaps and discrepancies
- **RUN-G40** (resolved): SIGTERM now is a clean stop like SIGINT (RUN-R50); `afm:docs/core-mode.md` states it.
- **RUN-G41** (resolved by RUN-R47): the composition order (Shutdown before server shutdown, Close last) is pinned by
  `TestStopRun_*`, and the core child tests observe the server during the drain.
- **RUN-G43** (resolved): `runstop.Interrupted` is built from the engine's exported stop periods, so an engine
  upgrade moves it; `TestInterrupted_IsTheSumOfTheStopPhasesTheEngineAndAfmGive` pins it for the docs.
- **RUN-G44** (untested): a signal between releasing the handler and the start of `docker run` still kills the host
  process without deferred cleanups (the task snapshot and pipeline run file may remain).
- **RUN-G45** (untested): `--task @file` pointing at a FIFO blocks without reacting to a stop request.

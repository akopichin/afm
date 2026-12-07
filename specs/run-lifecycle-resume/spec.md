# Run lifecycle: run directories, resume and offline control

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline.

## Scope
- Which run directory an `Open` resumes or creates, run ids, and the read-only `SavedRun` preview.
- Run-level restart semantics (what a resumed process keeps), the writer lock seen by CLI commands, and the
  offline operations `ApproveOffline`, `RetryOffline`, `ReviseOffline` with their `*InRun` variants, the CLI
  `afm approve`/`retry`/`revise` with `--run-id`, and `BudgetViewsOffline`.
- Part of the run-lifecycle family: engine ownership — [run-lifecycle](../run-lifecycle/spec.md); CLI —
  [run-lifecycle-cli](../run-lifecycle-cli/spec.md). Per-status resume rules belong to
  [stage-lifecycle](../stage-lifecycle/spec.md); journal locking/replay to [event-journal](../event-journal/spec.md).

## Terms
- **Run name** — `--worktree` name when given, else the flow name; prefix of run directory names.
- **Owes work** — a finished-looking run that still owes budget-held work or an after-hook
  (`orchestrator.RunOwesWork`).
- **SavedRun** — read-only view (journal state + frozen stage registry) of the run a start would resume.
- **Run ID** — the name of one run directory inside `.afm/runs`: `<run name>-YYYYMMDD-HHMMSS[-hex]`; the time is
  when the run started.
- **Run name** — the part of a run ID before its start time. `afm run` names a run after its `--worktree` name,
  otherwise after the flow.
- **Series** — the runs of one run name. A run whose ID has no name (`-20260101-100000`) is a series of its own.

## Requirements

### RUN-R20 Run resolution and ids
Unless `ForceNew` is set, `Open` resumes the latest directory under `RunsDir` whose name is
`<runName>-<YYYYMMDD-HHMMSS>[-<hex>]` (a sibling name such as `<runName>-2-…` never matches) when it has a stage
not `done` or owes work, and prints `afm: resuming run <id>`. Otherwise it creates
`<runName>-<timestamp>-<4 hex>`; two runs in the same second get distinct ids. Run directories are absolute.

Evidence: `engine:internal/engine/open_test.go` `TestResolveRun_WorktreeNameIsolatesRuns`,
`TestResolveRun_ForceNewSkipsResume`; `engine:internal/engine/runid_test.go` `TestNewRunID_UniqueWithinSameSecond`;
`engine:internal/state/findrun_test.go` `TestFindLatestRunDir_AnchorsPrefix_RejectsNumericSuffixSibling`;
`engine:internal/engine/budget_public_restart_integration_test.go` `TestBudgetPublic_FinishedRunIsNotResumed`,
`TestBudgetPublic_OwedAfterHookKeepsTheRun`; `engine:internal/engine/open.go` `resolveRun`, `newRunID`;
`afm:docs/internals/event-log.md`.

#### RUN-S20 Finished run is not resumed
- GIVEN the latest run of the flow finished with all stages `done` and owes nothing
- WHEN `Open` runs again
- THEN a new run directory is created; the old one is untouched.

#### RUN-S21 ForceNew
- GIVEN a resumable run awaiting approval
- WHEN `Open` runs with `ForceNew`
- THEN a new directory is created and the old journal is byte-identical.

### RUN-R21 An unreadable journal is never silently replaced
If the latest run's journal contains a record this build cannot read (`ErrUnsupportedRecord`), `Open` and the
Docker preview (`SavedRunFor`) fail with that error; no new run directory is created and the journal is left
unchanged. Any other open failure of the latest run (including `ErrRunLocked`) prints a warning and starts a new
run.

Evidence: `engine:internal/engine/budget_public_restart_integration_test.go`
`TestBudgetPublic_UnsupportedJournalIsNotReplacedByANewRun`; `engine:internal/engine/open.go` `resolveRun`.

### RUN-R22 SavedRun preview matches Open
`SavedRunFor` returns nil for a clear mode (`--worktree-clear[-force]`) and for no/unfinished-free runs; it reads
the run `Open` would resume without the writer lock, from the journal and the frozen stage registry, so host
and container derive identical Docker preparation.

Evidence: `engine:internal/engine/budget_public_restart_integration_test.go`
`TestBudgetPublic_DockerPreviewKeepsARunThatOwesWork`; `engine:internal/engine/docker_projection_test.go`
`TestDockerProjection_SavedTaskSameOnHostAndInContainer`, `TestResumeTaskCommands`;
`engine:internal/engine/docker_projection.go` `SavedRunFor`, `loadSavedRun`.

### RUN-R23 A resumed run keeps its own graph
A resumed run restores its frozen stage registry and folds in stages added during earlier processes from the
journal; an edited `flow.yaml` does not replace the resumed graph, and `flow.yaml` is never rewritten. Only
declared budgets are re-read from the current flow. `Result.Resumed` and the lifecycle event
(`flow_resumed` vs `flow_started`/`flow_repeated`) report a resume.

Evidence: `engine:internal/engine/restart_integration_test.go` `TestRestart_DynamicStageSurvivesResume`;
`engine:internal/engine/budget_public_restart_integration_test.go` `TestBudgetPublic_FirstDeclaredLimitAddedOnRestart`;
`engine:internal/engine/open.go` `Open` (`settleSkillRun`, `graph.Materialize`, `withDeclaredBudgets`).

### RUN-R24 Run-level restart semantics
A restart preserves `awaiting_approval` until approved, then resumes. Failed stages are reset to `pending`
before anything else when `auto_recover` is on (default), honouring `depends_on`; with `auto_recover: false` a
failed stage waits for Retry. Interrupted active stages are restarted (details in stage-lifecycle).

Evidence: `engine:internal/engine/restart_integration_test.go` `TestRestart_AwaitingApprovalWaitsThenResumes`,
`TestRestart_FailedStageWaitsForRetry`; `engine:internal/orchestrator/recovery_auto_test.go`
`TestAutoRecover_ResumesFailedStageWithoutManualRetry`, `TestAutoRecover_Disabled_LeavesFailedStageUntouched`,
`TestAutoRecover_RespectsDependsOnOrder`; `afm:docs/stage-lifecycle.md` "Resume on restart".

#### RUN-S22 Restart with a failed stage, auto_recover off
- GIVEN a stopped run with a `failed` stage and `auto_recover: false`
- WHEN the run is reopened and started
- THEN the stage stays `failed` until a Retry, then completes.

### RUN-R25 Offline control goes through the journal only
`ApproveOffline` (`awaiting_approval → ready`, event `cli_approve`), `RetryOffline` (`failed → pending`,
`cli_retry`) and `ReviseOffline` (versions the plan, saves feedback, `awaiting_approval → revising`,
`cli_revise`, reason = feedback) open the run the stage picks (RUN-R28), and their `*InRun` variants the run a
run ID names (RUN-R29), with the writer lock and apply one CAS transition. They never start an orchestrator or
agent. A wrong status returns `*StatusError` (with an actionable explanation for `awaiting_assistants`) and
changes nothing. Both ways of addressing give the same transitions and errors.

Evidence: `engine:internal/engine/offline_test.go` `TestOfflineTransitions`, `TestOfflineWrongStatus`,
`TestOfflineUnknownStage`; `afm:cmd/afm/offline_control_test.go` `TestOfflineApprove`, `TestOfflineRetry`,
`TestOfflineRevise`, `TestOfflineRevise_SecondRoundIncrementsVersions`, `TestOfflineRevise_MissingPlanStillRecordsFeedback`,
`TestOfflineAwaitingAssistantsExplanation`; `afm:cmd/afm/offline_run_id_test.go`
`TestOfflineInRun_ChangesOnlyTheNamedOlderRun`; `engine:internal/engine/offline.go`.

### RUN-R26 An active run rejects offline mutation
While another process holds the run, every offline mutation returns `ErrRunActive` (which also matches
`state.ErrRunLocked`) before writing anything: journal bytes and `feedback.md` are untouched. This holds for a run
named by `--run-id` too, and for a run this build cannot read, by the stage and by `--run-id`: a newer afm may hold
it. The afm CLI shows `run is active`.

Evidence: `engine:internal/engine/offline_test.go` `TestOfflineRejectsActiveRun`;
`engine:engine/offline_test.go` `TestOfflineInRun_ActiveRun`, `TestOffline_ActiveRunWithAnUnreadableJournal`;
`afm:cmd/afm/offline_run_id_test.go` `TestOffline_RunHeldByAnotherProcess`;
`afm:cmd/afm/offline_control_test.go` `TestOfflineActiveRunIsRejectedWithoutTouchingJournal`;
`afm:cmd/afm/errrunlocked_test.go` `TestApproveErrRunLockedMessage`, `TestRetryErrRunLockedMessage`,
`TestReviseErrRunLockedMessage`; `engine:internal/engine/errors.go` `ErrRunActive`.

#### RUN-S23 Approve while run is live
- GIVEN a run whose Store is open in another process
- WHEN `afm approve <stage>` runs
- THEN it fails with a message containing `run is active` and the journal is unchanged.

#### RUN-S24 A named run or an unreadable run held by another process
- GIVEN a run whose lock another process holds, its journal readable or with a record of an unknown schema
- WHEN `afm approve`, `retry` or `revise` names it with `--run-id`, or, for the unreadable run, gives the stage alone
- THEN it fails with ``run is active — <command> via the dashboard, or stop `afm run` first`` and no file of the run
  changes.

### RUN-R27 Offline budget views equal live views
`BudgetViewsOffline(runDir)` folds the budget journal and `usage.jsonl` read-only and yields the same views as the
live `Budgets().List`.

Evidence: `engine:internal/engine/budgets_test.go` `TestBudgets_LiveViewsEqualOfflineViews`;
`engine:internal/engine/budgets.go` `BudgetViewsOffline`.

### RUN-R28 The stage alone picks a run only when one series holds it
An offline command given only the stage changes a run only when the runs that hold the stage are of one series,
and then the run of that series that holds the stage and started last, by the time in its run ID. A run holds the
stage when its history, read with the run's stage registry as the Store reads it, gives the stage a state or lists
it in the stage order. Every series that holds the stage offers its newest run that holds it, together with the runs
of the series that hold it and started in the same second; older runs of the series do not matter, whatever their
start times. Unless exactly one run is offered, the command writes nothing in any run and returns
`*RunLookupError`, whose `Reason` matches with `errors.Is`: `ErrNoRunForStage` (text
`no active run found for stage "<id>"`), `ErrAmbiguousRun` (several series hold the stage, or the newest two runs
of the one series that holds it started in the same second; `RunIDs` lists the candidates, newest first) or
`ErrRunUnreadable` (a run that may hold the stage cannot be read: a run of
another series, or a run of the series that started no earlier than its newest run that holds the stage; `RunIDs`
names it and `errors.Is` also matches the read error). It never falls back to an older run past an unreadable one.

Evidence: `engine:engine/offline_test.go` `TestOfflineByStage_SharedStageOfTwoFlowsIsAmbiguous`,
`TestOfflineByStage_ChangesTheNewestRunOfTheFlow`, `TestOfflineByStage_SameFlowInTheSameSecondIsAmbiguous`,
`TestOfflineByStage_AmbiguityNamesTheNewestRunOfEachFlow`, `TestOfflineByStage_UnreadableNewerJournalIsNotSkipped`;
`afm:cmd/afm/offline_run_id_test.go` `TestOfflineByStage_RunNamesAndStartSeconds`;
`engine:internal/state/run_for_stage.go` `FindRunForStage`.

#### RUN-S25 Shared stage ID of two flows
- GIVEN a stopped run `zeta-20260101-…` and a newer stopped run `alpha-20260102-…` that both hold `impl`
- WHEN `afm approve impl`, `afm retry impl` or `afm revise impl` runs, the feedback given by `--feedback` or stdin
- THEN it exits 1 without stdout and without the usage text, its error names the reason and one command per run,
  newest first, `afm <command> <flags given> --run-id=<run ID> impl`; every file of both runs keeps its bytes; the
  printed command for `zeta`, run by a shell, changes `zeta` alone.

#### RUN-S26 Unknown journal schema in the newer run
- GIVEN an older run of a flow that holds the stage and a newer run of the flow whose journal holds a record of an
  unknown schema version
- WHEN a command gives the stage alone
- THEN it exits 1, names the unreadable run and its read error, says afm does not fall back to another run and
  shows `afm <command> <flags given> --run-id=<run-id> <stage>`; no file of either run changes. Named by
  `--run-id`, the older run changes alone; naming the newer run fails and writes nothing into it, the lock included.

#### RUN-S29 Run names and start seconds
- GIVEN runs that hold the stage: of one flow under two `--worktree` names (`wt-a-20260101-…`, `wt-b-20260102-…`);
  or of one run name, two runs started in one second and a newer run; or of one run name, an older run and the
  newest two started in one second
- WHEN `afm approve` gives the stage alone
- THEN for the two run names it prints a command for each run; for the older runs of one second it changes the
  newest run; for the newest two of one second it prints a command for each of the two; no other file changes.

### RUN-R29 The CLI names the run with `--run-id`
`afm approve`, `afm retry` and `afm revise` take an optional `--run-id`. When it is given, even empty, the command
calls the `*InRun` variant and changes the run it names or none: it never moves on to another run. A run ID that is
not one directory name inside `.afm/runs`, a directory without a run, and a run this build cannot read fail before
any write, the lock file included. A readable run that does not hold the stage fails with
`run <dir> does not contain stage "<id>"` and keeps its journal and stage files: the check runs under the run's
lock, so it may leave the lock file `.lock` behind. Without
the flag the syntax, `--feedback` and the feedback on stdin work as before, and so does the output of a command
that picks a run. When the stage alone gives `ErrAmbiguousRun` or `ErrRunUnreadable`, the CLI prints the reason
and the command to repeat with `--run-id`: one per candidate for `ErrAmbiguousRun`, one with a `<run-id>`
placeholder and the runs directory for `ErrRunUnreadable`. A printed command repeats the flags given as
`--name=value`, quoted for a POSIX shell, and names the afm root with `--dir` when `--dir` or `AFM_DIR` gave it, so
it reaches the same run without `AFM_DIR`; when `revise` read the feedback from stdin, a last line says to pass it
on stdin again. These two errors exit 1 without the usage text; the other offline errors keep their text.

Evidence: `afm:cmd/afm/offline.go` `offlineCLIError`, `commandForRun`; `afm:cmd/afm/offline_run_id_test.go`
`TestOfflineByStage_SharedStageOfTwoFlowsPrintsACommandPerRun`, `TestOfflineByStage_RepeatNamesTheRootGivenByAFMDir`,
`TestOfflineInRun_ChangesOnlyTheNamedOlderRun`, `TestOffline_UnknownSchemaInTheNewerRun`,
`TestOfflineInRun_EmptyRunIDDoesNotFallBackToTheStage`, `TestOfflineInRun_RunWithoutTheStageKeepsItsJournalAndStageFiles`;
`engine:engine/offline_test.go` `TestOfflineInRun_ChangesOnlyTheNamedRun`, `TestOfflineInRun_RefusesWhatIsNotOneRunDirectory`,
`TestOfflineInRun_NamedRunWithoutTheStage`.

#### RUN-S27 The older run of one flow, named
- GIVEN two stopped runs of one flow that both hold the stage, started on different days
- WHEN `afm approve`, `retry` or `revise` (feedback by `--feedback` or stdin) names the older run with `--run-id`
- THEN only the older run gets the transition and the feedback, every file of the newer run keeps its bytes, and
  stdout is the same as without the flag.

#### RUN-S28 An empty `--run-id`
- GIVEN one stopped run that holds the stage
- WHEN a command is given `--run-id=`
- THEN it fails with `invalid run ID ""` and the run keeps its bytes: an empty run ID is not the stage alone.

#### RUN-S30 The afm root given by `AFM_DIR`
- GIVEN `AFM_DIR` names an afm root whose runs `zeta-20260101-…` and `alpha-20260102-…` both hold the stage, and the
  current directory holds runs with the same IDs
- WHEN a command gives the stage alone, and the printed command for `zeta` then runs without `AFM_DIR`
- THEN the printed commands carry `--dir=<AFM_DIR>`, and the repeat changes `zeta` of that root alone; the runs of
  the current directory keep their bytes.

#### RUN-S31 A named run without the stage
- GIVEN a run that holds the stage and a newer run of another flow that holds only another stage
- WHEN a command names the newer run with `--run-id`
- THEN it fails with `does not contain stage "impl"`; the named run keeps its journal and stage files and gains at
  most `.lock`, and the run that holds the stage keeps its bytes.

## Errors and rejections
| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| RUN-E20 | Latest journal has unknown kind/schema | `Open`/`SavedRunFor` fail `ErrUnsupportedRecord`, no new run | `TestBudgetPublic_UnsupportedJournalIsNotReplacedByANewRun` |
| RUN-E21 | Offline op on a live run | `ErrRunActive` (`errors.Is` `state.ErrRunLocked`) | `TestOfflineRejectsActiveRun` |
| RUN-E22 | Offline op, wrong stage status | `*StatusError`, nothing written | `TestOfflineWrongStatus` |
| RUN-E23 | Stage in no run | `ErrNoRunForStage`, error `no active run found for stage` | `TestOfflineUnknownStage` |
| RUN-E24 | Latest run with corrupt journal | offline lookup fails with `ErrRunUnreadable` (`errors.Is` also `ErrCorruptLog`), not an older run | `engine:internal/state/state_loadrunstate_test.go` `TestFindLatestRunForStage_CorruptLatestRunSurfaced`; `engine:engine/offline_test.go` `TestOfflineByStage_UnreadableRunOfAnotherFlowStops` |
| RUN-E25 | Stage in runs of several series, or the newest two runs of one series that hold it started in the same second | `ErrAmbiguousRun`, nothing written; the CLI prints a `--run-id` command per candidate and exits 1 | `TestOfflineByStage_SharedStageOfTwoFlowsIsAmbiguous`, `TestOfflineByStage_SharedStageOfTwoFlowsPrintsACommandPerRun`, `TestOfflineByStage_RunNamesAndStartSeconds` |
| RUN-E26 | `--run-id` is not one readable run of `.afm/runs` holding the stage | error, no other run is tried. Not a run directory, or a journal this build cannot read: nothing written, the lock file included. A readable run without the stage: its journal and stage files unchanged, `.lock` may be created | `TestOfflineInRun_RefusesWhatIsNotOneRunDirectory`, `TestOfflineInRun_NamedRunWithoutTheStage`, `TestOfflineInRun_EmptyRunIDDoesNotFallBackToTheStage`, `TestOffline_UnknownSchemaInTheNewerRun`, `TestOfflineInRun_RunWithoutTheStageKeepsItsJournalAndStageFiles` |

## Coverage gaps and discrepancies
- **RUN-G20** (untested): when the latest run is locked by a live process, `resolveRun` warns and creates a new
  run directory (`engine:internal/engine/open.go` `resolveRun` default branch); no test covers it.
- **RUN-G21** (resolved by RUN-R28): offline lookup `FindLatestRunForStage` scanned all run directories of all
  flows, newest by lexicographic name, and picked the first containing the stage id — not scoped to a flow name.
  Now the stage alone picks a run only within one series, and `--run-id` names any run (RUN-R29).
- **RUN-G22** (code≠doc): `afm:docs/internals/event-log.md` says the CLI fails with "run is locked"; the
  message is `run is active: run directory is locked by another afm process`.

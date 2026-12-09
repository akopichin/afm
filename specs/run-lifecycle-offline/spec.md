# Run lifecycle: offline approve, retry and revise

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline; updated for afm engine `v1.3.0`.

## Scope
- The offline operations `ApproveOffline`, `RetryOffline`, `ReviseOffline` with their `*InRun` variants, run lookup by
  the stage alone and the CLI `afm approve`/`retry`/`revise` with `--run-id`.
- Split from [run-lifecycle-resume](../run-lifecycle-resume/spec.md); IDs keep their numbers. Choosing the run by the
  stage alone (RUN-R28) is in [run-lifecycle-offline-lookup](../run-lifecycle-offline-lookup/spec.md).

## Terms
- **Run ID**, **Run name**, **Series**: as in [run-lifecycle-resume](../run-lifecycle-resume/spec.md).

## Requirements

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
it. The error is a `*RunActiveError` that names the run (`RunID`). The afm CLI shows `run <id> is active`, and,
without `--run-id`, the command that changes a stopped run instead, with a quoted `'<run-id>'` placeholder.

Evidence: `engine:internal/engine/offline_test.go` `TestOfflineRejectsActiveRun`;
`engine:engine/offline_test.go` `TestOfflineInRun_ActiveRun`, `TestOffline_ActiveRunWithAnUnreadableJournal`;
`afm:cmd/afm/offline_run_id_test.go` `TestOffline_RunHeldByAnotherProcess`;
`afm:cmd/afm/offline_control_test.go` `TestOfflineActiveRunIsRejectedWithoutTouchingJournal` (the run is named, with the repeat command);
`afm:cmd/afm/errrunlocked_test.go` `TestApproveErrRunLockedMessage`, `TestRetryErrRunLockedMessage`,
`TestReviseErrRunLockedMessage`; `engine:internal/engine/errors.go` `ErrRunActive`.

#### RUN-S23 Approve while run is live
- GIVEN a run whose Store is open in another process
- WHEN `afm approve <stage>` runs
- THEN it fails with a message containing `run <id> is active`, naming the run, and the journal is unchanged.

#### RUN-S24 A named run or an unreadable run held by another process
- GIVEN a run whose lock another process holds, its journal readable or with a record of an unknown schema
- WHEN `afm approve`, `retry` or `revise` names it with `--run-id`, or, for the unreadable run, gives the stage alone
- THEN it fails with ``run <id> is active — <command> via the dashboard, or stop `afm run` first``, naming the held
  run, and no file of the run changes. By the stage alone, without `--run-id`, the message adds the command that
  changes a stopped run instead.

### RUN-R29 The CLI names the run with `--run-id`
`afm approve`, `afm retry` and `afm revise` take an optional `--run-id`. When it is given, even empty, the command
calls the `*InRun` variant and changes the run it names or none: it never moves on to another run. A run ID that is
not one directory name inside `.afm/runs`, a directory without a run, and a run this build cannot read fail before
any write, the lock file included. A readable run that does not hold the stage fails with
`run <dir> does not contain stage "<id>"` and keeps its journal and stage files: the check runs under the run's
lock, so it may leave the lock file `.lock` behind. Without
the flag the syntax, `--feedback` and the feedback on stdin work as before, and so does the output of a command
that picks a run. When the stage alone gives `ErrAmbiguousRun` or `ErrRunUnreadable`, the CLI prints the reason
and the command to repeat with `--run-id`: one per candidate for `ErrAmbiguousRun`, one with a quoted `'<run-id>'`
placeholder and the runs directory for `ErrRunUnreadable`. A printed command repeats the flags given as
`--name=value`, quoted for a POSIX shell, and names the afm root with `--dir` when `--dir` or `AFM_DIR` gave it, so
it reaches the same run without `AFM_DIR`; when `revise` read the feedback from stdin, a last line says to pass it
on stdin again. These two errors exit 1 without the usage text. Every other refusal (`ErrRunActive`, `*StatusError`,
`ErrNoRunForStage`, an invalid `--run-id`) is also printed to stderr as its reason alone, exit 1, without the usage
text (`offlineCLIError`); `run <id> is active` names the held run and, without `--run-id`, prints the command to
repeat, built as the other printed commands are, and the runs directory. Put the run ID between the quotes of the
placeholder: an ID with a space stays one argument (`TestOffline_ActiveHintTakesRunIDWithSpace`).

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
| RUN-E21 | Offline op on a live run | `ErrRunActive` (`errors.Is` `state.ErrRunLocked`) | `TestOfflineRejectsActiveRun` |
| RUN-E22 | Offline op, wrong stage status | `*StatusError`, nothing written | `TestOfflineWrongStatus` |
| RUN-E23 | Stage in no run | `ErrNoRunForStage`, error `no active run found for stage` | `TestOfflineUnknownStage` |
| RUN-E26 | `--run-id` is not one readable run of `.afm/runs` holding the stage | error, no other run is tried. Not a run directory, or a journal this build cannot read: nothing written, the lock file included. A readable run without the stage: its journal and stage files unchanged, `.lock` may be created | `TestOfflineInRun_RefusesWhatIsNotOneRunDirectory`, `TestOfflineInRun_NamedRunWithoutTheStage`, `TestOfflineInRun_EmptyRunIDDoesNotFallBackToTheStage`, `TestOffline_UnknownSchemaInTheNewerRun`, `TestOfflineInRun_RunWithoutTheStageKeepsItsJournalAndStageFiles` |

## Coverage gaps and discrepancies
- **RUN-G21** (resolved by RUN-R28): offline lookup `FindLatestRunForStage` scanned all run directories of all
  flows, newest by lexicographic name, and picked the first containing the stage id — not scoped to a flow name.
  Now the stage alone picks a run only within one series, and `--run-id` names any run (RUN-R29).

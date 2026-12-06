# Offline commands name their run: `--run-id` in afm approve, retry and revise

## ADDED

### Requirement: run-lifecycle-resume/RUN-R28 — The stage alone picks a run only when one series holds it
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

#### Scenario: RUN-S25 — Shared stage ID of two flows
- GIVEN a stopped run `zeta-20260101-…` and a newer stopped run `alpha-20260102-…` that both hold `impl`
- WHEN `afm approve impl`, `afm retry impl` or `afm revise impl` runs, the feedback given by `--feedback` or stdin
- THEN it exits 1 without stdout and without the usage text, its error names the reason and one command per run,
  newest first, `afm <command> <flags given> --run-id=<run ID> impl`; every file of both runs keeps its bytes; the
  printed command for `zeta`, run by a shell, changes `zeta` alone.

#### Scenario: RUN-S26 — Unknown journal schema in the newer run
- GIVEN an older run of a flow that holds the stage and a newer run of the flow whose journal holds a record of an
  unknown schema version
- WHEN a command gives the stage alone
- THEN it exits 1, names the unreadable run and its read error, says afm does not fall back to another run and
  shows `afm <command> <flags given> --run-id=<run-id> <stage>`; no file of either run changes. Named by
  `--run-id`, the older run changes alone; naming the newer run fails and writes nothing into it, the lock included.

#### Scenario: RUN-S29 — Run names and start seconds
- GIVEN runs that hold the stage: of one flow under two `--worktree` names (`wt-a-20260101-…`, `wt-b-20260102-…`);
  or of one run name, two runs started in one second and a newer run; or of one run name, an older run and the
  newest two started in one second
- WHEN `afm approve` gives the stage alone
- THEN for the two run names it prints a command for each run; for the older runs of one second it changes the
  newest run; for the newest two of one second it prints a command for each of the two; no other file changes.

### Requirement: run-lifecycle-resume/RUN-R29 — The CLI names the run with `--run-id`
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

#### Scenario: RUN-S27 — The older run of one flow, named
- GIVEN two stopped runs of one flow that both hold the stage, started on different days
- WHEN `afm approve`, `retry` or `revise` (feedback by `--feedback` or stdin) names the older run with `--run-id`
- THEN only the older run gets the transition and the feedback, every file of the newer run keeps its bytes, and
  stdout is the same as without the flag.

#### Scenario: RUN-S28 — An empty `--run-id`
- GIVEN one stopped run that holds the stage
- WHEN a command is given `--run-id=`
- THEN it fails with `invalid run ID ""` and the run keeps its bytes: an empty run ID is not the stage alone.

#### Scenario: RUN-S30 — The afm root given by `AFM_DIR`
- GIVEN `AFM_DIR` names an afm root whose runs `zeta-20260101-…` and `alpha-20260102-…` both hold the stage, and the
  current directory holds runs with the same IDs
- WHEN a command gives the stage alone, and the printed command for `zeta` then runs without `AFM_DIR`
- THEN the printed commands carry `--dir=<AFM_DIR>`, and the repeat changes `zeta` of that root alone; the runs of
  the current directory keep their bytes.

#### Scenario: RUN-S31 — A named run without the stage
- GIVEN a run that holds the stage and a newer run of another flow that holds only another stage
- WHEN a command names the newer run with `--run-id`
- THEN it fails with `does not contain stage "impl"`; the named run keeps its journal and stage files and gains at
  most `.lock`, and the run that holds the stage keeps its bytes.

#### Scenario: RUN-S24 — A named run or an unreadable run held by another process (under RUN-R26)
- GIVEN a run whose lock another process holds, its journal readable or with a record of an unknown schema
- WHEN `afm approve`, `retry` or `revise` names it with `--run-id`, or, for the unreadable run, gives the stage alone
- THEN it fails with ``run is active — <command> via the dashboard, or stop `afm run` first`` and no file of the run
  changes.

### Errors: run-lifecycle-resume

| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| RUN-E25 | Stage in runs of several series, or the newest two runs of one series that hold it started in the same second | `ErrAmbiguousRun`, nothing written; the CLI prints a `--run-id` command per candidate and exits 1 | `TestOfflineByStage_SharedStageOfTwoFlowsIsAmbiguous`, `TestOfflineByStage_SharedStageOfTwoFlowsPrintsACommandPerRun`, `TestOfflineByStage_RunNamesAndStartSeconds` |
| RUN-E26 | `--run-id` is not one readable run of `.afm/runs` holding the stage | error, no other run is tried. Not a run directory, or a journal this build cannot read: nothing written, the lock file included. A readable run without the stage: its journal and stage files unchanged, `.lock` may be created | `TestOfflineInRun_RefusesWhatIsNotOneRunDirectory`, `TestOfflineInRun_NamedRunWithoutTheStage`, `TestOfflineInRun_EmptyRunIDDoesNotFallBackToTheStage`, `TestOffline_UnknownSchemaInTheNewerRun`, `TestOfflineInRun_RunWithoutTheStageKeepsItsJournalAndStageFiles` |

### Terms: run-lifecycle-resume

- **Run ID** — the name of one run directory inside `.afm/runs`: `<run name>-YYYYMMDD-HHMMSS[-hex]`; the time is
  when the run started.
- **Run name** — `--worktree` name when given, else the flow name; prefix of run directory names.
- **Series** — the runs of one run name. A run whose ID has no name (`-20260101-100000`) is a series of its own.

## MODIFIED

### Requirement: run-lifecycle-resume/RUN-R25 — Offline control goes through the journal only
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

### Requirement: run-lifecycle-resume/RUN-R26 — An active run rejects offline mutation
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

### Errors: run-lifecycle-resume

| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| RUN-E23 | Stage in no run | `ErrNoRunForStage`, error `no active run found for stage` | `TestOfflineUnknownStage` |
| RUN-E24 | Latest run with corrupt journal | offline lookup fails with `ErrRunUnreadable` (`errors.Is` also `ErrCorruptLog`), not an older run | `engine:internal/state/state_loadrunstate_test.go` `TestFindLatestRunForStage_CorruptLatestRunSurfaced`; `engine:engine/offline_test.go` `TestOfflineByStage_UnreadableRunOfAnotherFlowStops` |

### Gaps: run-lifecycle-resume

- **RUN-G21** (resolved by RUN-R28): offline lookup `FindLatestRunForStage` scanned all run directories of all
  flows, newest by lexicographic name, and picked the first containing the stage id — not scoped to a flow name.
  Now the stage alone picks a run only within one series, and `--run-id` names any run (RUN-R29).

### Scope: run-lifecycle-resume

- Run-level restart semantics (what a resumed process keeps), the writer lock seen by CLI commands, and the
  offline operations `ApproveOffline`, `RetryOffline`, `ReviseOffline` with their `*InRun` variants, the CLI
  `afm approve`/`retry`/`revise` with `--run-id`, and `BudgetViewsOffline`.

## REMOVED

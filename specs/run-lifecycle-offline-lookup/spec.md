# Run lifecycle: offline run lookup by stage

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline.

## Scope
- Which run an offline `approve`/`retry`/`revise` given only a stage ID changes (`FindRunForStage`), with its refusals.
- Split from [run-lifecycle-offline](../run-lifecycle-offline/spec.md); IDs keep their numbers.

## Terms
- **Run ID**, **Run name**, **Series**: as in [run-lifecycle-resume](../run-lifecycle-resume/spec.md).

## Requirements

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
  shows `afm <command> <flags given> --run-id='<run-id>' <stage>`; no file of either run changes. Named by
  `--run-id`, the older run changes alone; naming the newer run fails and writes nothing into it, the lock included.

#### RUN-S29 Run names and start seconds
- GIVEN runs that hold the stage: of one flow under two `--worktree` names (`wt-a-20260101-…`, `wt-b-20260102-…`);
  or of one run name, two runs started in one second and a newer run; or of one run name, an older run and the
  newest two started in one second
- WHEN `afm approve` gives the stage alone
- THEN for the two run names it prints a command for each run; for the older runs of one second it changes the
  newest run; for the newest two of one second it prints a command for each of the two; no other file changes.

## Errors and rejections
| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| RUN-E25 | Stage in runs of several series, or the newest two runs of one series that hold it started in the same second | `ErrAmbiguousRun`, nothing written; the CLI prints a `--run-id` command per candidate and exits 1 | `TestOfflineByStage_SharedStageOfTwoFlowsIsAmbiguous`, `TestOfflineByStage_SharedStageOfTwoFlowsPrintsACommandPerRun`, `TestOfflineByStage_RunNamesAndStartSeconds` |

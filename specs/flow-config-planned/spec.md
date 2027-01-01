# Planned stages: flow fields, libraries, limit and validation

> Status: approved behaviour added after the baseline of `../README.md`.

## Scope
- The flow fields of planned stages (`templates`, `templates_from`, `stages_from`, `max_stages`), the stage plan file checked by `afm validate`, the limit `max_parallel_total`, and how the status shows an insertion point (afm: `contracts/flow`, afm: `pkg/stagepack`, afm: `cmd/afm/validate.go`, afm: `cmd/afm/run_limits.go`, afm: `internal/stagestatus`).
- Out of scope: what the engine does at an insertion point (`engine:specs/stage-insertion/spec.md`), the stage-pack expansion itself, the rest of `flow.yaml` ([../flow-config/spec.md](../flow-config/spec.md)).

## Terms
- **Template** — a stage without `id`, `depends_on`, `inputs`, `plan`, `eager_planning`, `stages_from` and `max_stages`, chosen by name from a plan file. **Insertion point** — a stage with `stages_from: <stage id>/<file>`; it has no agent. **Library** — a `templates_from` entry.

## Requirements

### FLOW-R60 Templates and insertion points are checked before a run
A template is validated like a stage, and its pack, when it has one, is expanded like that of a stage. An insertion point sets only `id`, `name`, `depends_on`, `stages_from` and `max_stages`; the stage it names must be in its `depends_on`, and no `inputs` may name it. Templates in a flow without a point are a warning, and so is a point in a flow without templates. `max_stages` defaults to 20. A flow without these fields is read as before.

Evidence: afm: `contracts/flow/templates_test.go` `TestParseTemplatesAndInsertionPoint`, `TestValidateLinksOfInsertionPoints`, `TestValidateTemplateLikeStage`, `TestParseFile_WarnsOnTemplatesWithoutInsertionPoint`; afm: `contracts/flow/budget_json_test.go` `TestBudgetAbsentJSONIsByteIdentical`; afm: `cmd/afm/validate_templates_test.go` `TestValidateFlowFile_InsertionPointWithoutTemplatesWarns`

#### FLOW-S60.1 Everything a template needs is prepared up front
- GIVEN a command, a recipe, a verify command, a skill and a hook that only a template names
- WHEN the run is prepared (Docker, secrets, hooks, skills)
- THEN each is there before the first stage starts, as if a stage had named it
- Evidence: afm: `contracts/flow/templates_test.go` `TestDefinitions`; afm: `cmd/afm/validate_templates_test.go` `TestValidateFlowFile_TemplatesMatchEngineOpen`

### FLOW-R61 A library gives a template per stage pack
A `templates_from` entry takes the packs in the direct subfolders of a local folder or of a Git `path` at one resolved `ref`; the folder name is the template name, `pick` limits the names, and an unknown name lists those present. One name from two places, a pack with a required parameter taken without `pick`, and a `with` on a library are refused before the run, naming the way out. The library is expanded before the flow is parsed: contracts and the engine see plain `templates`. A continued run keeps its templates as saved.

Evidence: afm: `pkg/stagepack/library_test.go` `TestALibraryGivesATemplatePerPack`, `TestPickTakesOnlyTheNamedPacks`, `TestLibraryMistakesNameTheWayOut`, `TestAGitLibraryTakesAllItsPacksFromOneCommit`, `TestContinueKeepsTheLibraryTemplates`

### FLOW-R62 `max_parallel_total` has four levels
`executor.max_parallel_total` < `AFM_MAX_PARALLEL_TOTAL` < the flow's `max_parallel_total` < `--max-parallel-total`; a flag or a flow value of 0 lifts the levels below it, and 0 with no value is no limit. `AFM_MAX_PARALLEL` and `max_parallel` follow the same order, but only a 0 of `AFM_MAX_PARALLEL` lifts the limit of the configuration: a 0 of the flow's `max_parallel` or of `--max-parallel` keeps the value of the level below. A value of the environment that is not a whole number of 0 or more stops the run before it starts, without echoing the value. Docker passes both variables.

Evidence: afm: `cmd/afm/run_limits_test.go` `TestRunLimits_EveryLevel`, `TestRunLimits_WrongValueIsRefused`; afm: `contracts/flow/templates_test.go` `TestFlow_TotalLimit`

### FLOW-R63 `afm validate --stage-plan` checks a plan without a run
The file is checked against the flow by the function the engine uses at the author (`flow.CheckStagePlan`), for the point whose `stages_from` is the end of the file's path (`stages_from: pick/out/many.json` matches `run/pick/out/many.json`; the longest match wins), else the one with the lowest `max_stages`. Every mistake is listed at once; a flow without a point is refused. The file is read to 256 KiB at most. The flag excludes `--show-resolved`.

Evidence: afm: `cmd/afm/validate_templates_test.go` `TestValidateStagePlan_NamesEveryMistake`, `TestValidateStagePlan_LimitOfTheInsertionPoint`, `TestValidateStagePlan_NestedPathsOfInsertionPoints`, `TestReadStagePlan_StopsAtTheLimit`; afm: `contracts/flow/stage_plan_test.go` `TestCheckStagePlan_Errors`

### FLOW-R64 A point that works normally is not shown
`stagestatus.HidesPoint` hides a point in `pending`, `ready`, `running` and `done`, and shows it in any other status with the reason it failed. The API marks it with `stages_from`, and `hidden` while it is hidden, instead of dropping it; the list, "X of Y done", participants, budgets, `afm report`, `afm check` and MCP leave a hidden point out. An added stage stands in the place of its point.

Evidence: afm: `internal/stagestatus/insertion_point_test.go` `TestProjectHidesAPointUnlessItStands`; afm: `pkg/server/insertion_point_test.go` `TestStatusHidesAnInsertionPointUnlessItStands`, `TestStatusSaysWhyAnInsertionPointFailed`, `TestBuildStageViewsPutsAddedStagesAtTheirPoint`, `TestBudgetListLeavesOutAHiddenInsertionPoint`

#### FLOW-S64.1 The dashboard before and after the plan
- GIVEN a flow with a point between `plan` and `publish`
- WHEN the point has not run, and again after it added `a` and `b`
- THEN the list is `plan`, `publish`, then `plan`, `a`, `b`, `publish`, without a page reload
- Evidence: afm: `pkg/web/dashboard/src/app/App.insertion-point.test.tsx` ("shows only the ordinary stages before the insertion and the added ones at their place after it")

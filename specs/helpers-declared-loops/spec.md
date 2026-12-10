# Stage helpers: declared helper loops

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline.

## Scope
- Declared helper loops (`assistants[].loop` in the flow → the engine's declared loops).
- Split from [helpers-on-message](../helpers-on-message/spec.md); part of the `HLP` family, IDs keep their numbers (`R29`).
- Out of scope: generic loops → [agent-mesh-loops](../agent-mesh-loops/spec.md).

## Terms
- **Request**, **Idle**: as in [helpers-on-message](../helpers-on-message/spec.md).

## Requirements

### HLP-R29 Declared helper loops
AFM passes no `Spec.AssistantLoops`: with it nil `Open` derives the loops from `assistants[].loop {every, prompt}` of
`Spec.Flow` and rejects an unreadable interval (`stage "<id>": assistant "<profile>": loop.every: …`, never the prompt),
duplicates, a missing or non-`on_message` declared helper, a non-agent stage, intervals < 1s and empty/oversized prompts;
`afm run` stops on that before the run directory exists. The helper and its
loop are created in one commit at attach (never in planning or with collaboration off); the 16-active-loop limit is
checked in that commit and rejects the whole attach (declared-helper warning path). Ticks use fixed slots from creation
(first one interval later), never overlap, skip busy/paused slots and downtime without catch-up; the prompt is redacted
before persistence. Committed loops keep their parameters on resume; a new root generation gets a new helper and loop;
the loop ends with stage completion, helper cancel/supersession, or a full/closed thread.

Evidence: `engine:internal/orchestrator/assistants_declared_loop_test.go` `TestValidateAssistantLoops`,
`TestDeclaredLoop_AtomicReplayStopAndNewGeneration`, `TestDeclaredLoop_LimitAtomicallyRejectsHelper`,
`TestDeclaredLoop_DisabledAndPlanningDoNotAttach`; `engine:internal/orchestrator/agentcomm_loop_scheduler_test.go`
`TestLoopScheduler_NoOverlapOfAnUnfinishedTick`, `TestLoopScheduler_RestartSkipsDowntimeAndWaitsForTheNextFutureSlot`;
`afm:cmd/afm/run_declared_loops_test.go` `TestExecuteFlow_UnreadableLoopIntervalStopsBeforeTheRunStarts`;
`afm:cmd/afm/validate_test.go` `TestValidateFlowFile_StageAssistantLoopWithoutTriggerNamesTheFix`.

#### HLP-S49 Loop limit rejects the helper
- GIVEN 16 active loops
- WHEN a stage with a looped on_message helper starts execution
- THEN neither the helper nor its loop is created and the stage runs without it.

## Coverage gaps and discrepancies
- **HLP-G10** (resolved): engine `docs/assistant-loops.md` no longer says AFM's parser rejects `assistants[].loop`;
  AFM parses it (`afm:contracts/flow/assistants.go`) and the engine derives the loops from the flow.

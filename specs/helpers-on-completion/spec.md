# Stage helpers: on_completion helpers

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline.

## Scope
- `trigger: on_completion` helpers: start only after the stage result, and what happens when the stage fails.
- Split from [helpers-lifecycle](../helpers-lifecycle/spec.md); part of the `HLP` family, IDs keep their numbers (`R06–R07`).

## Terms
- **Task / helper**, **Turn**, **pass**: as in [helpers-lifecycle](../helpers-lifecycle/spec.md).

## Requirements

### HLP-R06 on_completion: start only after the stage result
A stage's top-level `on_completion` helper starts only while its stage, in the current root generation, is
`awaiting_assistants` or `done` (or paused from `awaiting_assistants`); the check is repeated in the start commit and
after the command slot is granted. Output, messages, Continue, restart and loop ticks never start it early. Its pass is
issued by the live completion, a Continue, a restart, or an Attach to a stage that already has its result. It runs
exactly one pass and then ends `completed` (or `failed`). A delegated child with this trigger is not gated.

Evidence: `engine:internal/orchestrator/watch_tasks_test.go` `TestCompletionHelper_DoesNotRunBeforeParentResult`,
`TestCompletionHelper_IssuedOncePerPass`, `TestCompletionHelper_PauseDuringThePassDoesNotRunItAgain`,
`TestCompletionHelper_AttachedAfterTheStageResultRunsOnce`, `TestCompletionHelper_ReviseBeforeStartCommitRejectsTheStart`,
`TestCompletionHelper_DelegatedChildIsNotGated`;
`engine:internal/orchestrator/agentcomm_wait_completion_test.go` `TestWaitCompletion_HelperStartsOnlyAfterVerificationPasses`;
code `completionHelperGated`, `issueCompletionPasses`.

#### HLP-S04 Required on_completion gates the stage once
- GIVEN a required on_completion helper and a stage whose agent finished and verify passed
- WHEN the stage enters `awaiting_assistants`
- THEN the helper runs one pass; on `pass` the stage becomes `done`, otherwise it stays `awaiting_assistants`.

### HLP-R07 on_completion and stage failure
When the stage fails, each not-yet-started pass of the current generation is cancelled with reason
`parent stage failed before completion: <stage>, seq=<n>` (no verdict, no waiver needed), on every path: the failure
transition, restart, scheduling, each return to `queued`. A stage Retry restores exactly those passes to `watching` in a
new task generation; a user-cancelled pass or a started-and-failed helper is not restored.

Evidence: `engine:internal/orchestrator/completion_pass_failure_test.go`
`TestCompletionHelper_ParentFailureCancelsThePendingPass`, `TestCompletionHelper_ParentFailureCancelsAQueuedPass`,
`TestCompletionHelper_ParentFailureRetryRestoresThePass`, `TestCompletionHelper_ParentFailureRetryRestoresNothingElse`; code `cancelCompletionPassOfFailedStage`, `restoreCompletionPassesAfterRetry`.

#### HLP-S08 Failure cancels, Retry restores
- GIVEN an on_completion helper in `watching` and its stage running
- WHEN the stage fails, then is retried
- THEN the task is `cancelled` with the `parent stage failed before completion:` reason, then `watching` again with a
  bumped task generation, and it starts when the new attempt has its result.

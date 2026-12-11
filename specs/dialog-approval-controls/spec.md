# Dialog and approval: notes, buttons and pre-notes

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline.

## Scope
- Agent note in the feed, stage buttons, pre-note for a pending stage and plan/question line comments.
- Split from [dialog-approval](../dialog-approval/spec.md); part of the `DLG` family, IDs keep their numbers (`R08–R11`).
- Out of scope: approval snapshots and Revise ([dialog-approval](../dialog-approval/spec.md)), questions ([dialog-approval-questions](../dialog-approval-questions/spec.md)).

## Terms
- **Pre-note**, **revision**, **waiting**: as in [dialog-approval](../dialog-approval/spec.md).

## Requirements

### DLG-R08 Agent note in the feed
An applied Revise publishes one `agent_note` payload `{id: <revise seq>, text: <snippet>}` live and appends the
same payload to `notices.jsonl`; a not-applied Revise publishes nothing and the caller keeps its text.

Evidence: afm:pkg/server/agent_note_feed_test.go `TestHandleRevise_EmitsAgentNoteOnApplied`,
`TestHandleRevise_NoOpDoesNotEmitAgentNote`, `TestHandleRevise_ScriptStageRejected`;
engine:internal/engine/stage_control.go `StageControl.Revise`

### DLG-R09 Stage buttons
`Button` takes a declared button name for a non-script stage in `awaiting_approval` or `running`; the prompt is
resolved from the flow by the engine and delivered through Revise. A Revise that does not apply is a conflict.

Evidence: engine:internal/orchestrator/button_test.go `TestButton_DeliversPromptViaRevise`,
`TestButton_UnknownNameIsNoOp`; engine:integration/afm/command_contract_test.go `TestCommandContract_Button`;
engine:internal/engine/stage_control.go `StageControl.Button`

### DLG-R10 Pre-note for a pending stage
`SetPreNote` stores a note atomically in `<stage>/prenote.md` for a `pending` non-script stage; empty text removes
it. It is added to the stage's first fresh prompt only (feedback paths do not repeat it). If the stage started
during the write, the command returns a conflict.

Evidence: engine:internal/engine/commands_integration_test.go `TestCommands_PreNoteLifecycle`,
`TestCommands_PreNoteRacingStageStartConflicts`; engine:internal/orchestrator/integration_prenote_test.go
`TestIntegration_PreNoteReachesFreshPrompt`; engine:internal/state/state.go `SavePreNote`

### DLG-R11 Plan and question line comments are text
The dashboard composes line comments on a plan into Revise feedback and on a question into a free-text answer
(`from_options=false`); the engine sees only that text and never treats it as approval or option choice.

Evidence: afm:docs/dashboard.md; engine:docs/dialog.md; engine:internal/engine/dialog_integration_test.go
`TestCommands_LegacyRestrictedQuestionAcceptsFeedback`

## Errors and rejections
| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| DLG-E08 | Revise/Button: wrong status, script stage, empty text, unknown button | `KindInvalid` | engine:internal/engine/commands_integration_test.go `TestCommands_RejectedInTheWrongStatus` |
| DLG-E09 | Revise/Button not applied (lost race) | `KindConflict` "stage no longer accepts …" | engine:integration/afm/command_contract_test.go `TestCommandContract_Revise` |
| DLG-E10 | Pre-note on non-pending or script stage / stage started during save | `KindInvalid` / `KindConflict` | `TestCommands_PreNoteLifecycle`, `TestCommands_PreNoteRacingStageStartConflicts` |

## Coverage gaps and discrepancies
- **DLG-G02** (code≠doc): engine `Revise` also accepts `awaiting_assistants`, but `Button` does not
  (`buttonAllowed`); dashboard docs list only Restart with note for that status. Intentional per code, undocumented for buttons.
- **DLG-G03** (doc-only): DLG-R11 is a frontend contract; the engine has no notion of line comments.

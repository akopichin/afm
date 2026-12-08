# MCP: attention status, waits and subscriptions

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline; updated for afm engine `v1.3.0`.

## Scope
- `afm_run_status`, `afm_run_wait` and resource subscriptions of the `/mcp` endpoint (`afm:pkg/mcpserver`).
- Split from [mcp-serve](../mcp-serve/spec.md); part of the `MCP` family, IDs keep their numbers.

## Terms
- **attention model**: the list of pending actions (question, approval, failure, budget hold, paused stage) that the
  cursor digests.

## Requirements

### MCP-R08 Status exposes the attention model with a stable cursor
`afm_run_status` lists one pending action per open question/approval/failure/budget hold with allowed actions
(none when read-only; no approve without a consistent snapshot) and a cursor that changes only with the model.
A budget hold gives one `budget_hold` action on the scope that caused it (`Hold.Scope` empty or equal to `Scope`);
scopes held through it (stages under a run limit, `parent_limit_reached`) get none, and its `allowed_actions` come
from the view: `budget_resume` only when that scope itself is held, `budget_adjust` when its limit can change. A stage
paused by a budget hold gives a `paused` action with the hold's reason, its `scope`, and no `continue`; a manual pause
keeps `paused_from` and `continue`. The open question of a stage paused in `awaiting_user_input` stays a `question`
action with `reply`. While the run drains and the engine no longer accepts commands, `afm_run_status`, the status
resource and `afm_run_wait` answer `mcp_closed` (kind `closed`) instead of a status without holds; a parked wait is not
woken by it and no `resources/updated` is sent.

Evidence: `afm:pkg/mcpserver/status_test.go` `TestStatusQuestionsInTwoStagesGiveTwoActions`, `TestStatusReadOnlyOffersNoActions`,
`TestStatusApprovalCarriesSnapshotRevision`, `TestStatusApprovalUnavailableOffersNoApprove`, `TestStatusCursorChangesOnlyWithModel`;
`afm:pkg/mcpserver/attention_test.go` `TestStatusBudgetHoldIsOneActionOnTheScopeThatCausedIt`,
`TestStatusBudgetHoldOffersOnlyTheActionsOfTheView`, `TestStatusBudgetHeldStageIsNotOfferedContinue`,
`TestStatusQuestionOfAPausedStageStaysAnswerable`, `TestStatusReportsTheClosingRunInsteadOfDroppingAttention`,
`TestWaitDoesNotWakeWithAttentionGoneWhenTheRunCloses`

### MCP-R09 `afm_run_wait` parks until the model changes, bounded
A stale cursor returns at once; a foreign/malformed cursor returns `reset: true`. Otherwise it wakes on bus impulses
(bursts coalesced), dropped events, a file-poll tick or plan revision change, or times out (default 30 s, max 60 s)
with a fresh status. At most 8 waits park (`wait_capacity`); cancelling a wait ends only the wait; `Close` ends all.

Evidence: `afm:pkg/mcpserver/wait_test.go` `TestWaitImmediateOnStaleCursor`, `TestWaitResetOnForeignOrBrokenCursor`,
`TestWaitCoalescesBurstIntoOneWake`, `TestWaitWakesOnDroppedEventsWithoutDelay`, `TestWaitWakesOnTickForFileChanges`,
`TestWaitTimeoutIsCapped`, `TestWaitCapacityLimit`, `TestWaitCancelEndsOnlyTheWait`, `TestWaitEndsOnClose`

#### MCP-S03 question arrives while waiting
- GIVEN a client parked in `afm_run_wait` with the current cursor
- WHEN a stage writes a question file
- THEN the wait returns `changed: true` with the new pending action

### MCP-R10 Subscriptions are best-effort hints
Only `status` and `cost` resources are subscribable; updates are coalesced and may be skipped. The notifier starts on
the first subscription or wait. Unknown resources are refused. Closing with open subscriptions does not hang.

Evidence: `afm:pkg/mcpserver/subscribe_test.go` `TestSubscribeStatusSendsCoalescedUpdate`, `TestSubscribeChangeRightAfterAckIsNotified`,
`TestSubscribeCostResourceUpdates`, `TestSubscribeRejectsUnknownResource`, `TestSubscribeWithoutSubscribersStartsNoNotifier`,
`TestCloseWithOpenSubscriptionDoesNotHang`

## Errors and rejections
| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| MCP-E29 | status or wait while the run drains | `mcp_closed` (kind `closed`), no wake, empty cursor in a control result | `TestStatusReportsTheClosingRunInsteadOfDroppingAttention`, `TestWaitDoesNotWakeWithAttentionGoneWhenTheRunCloses` |

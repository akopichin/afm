# Host `afm serve`: launch, child processes and admission

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline.

## Scope
- `afm_run_start` of the host `afm serve` (`afm:pkg/serve/launch.go`): receipts, detached children, admission.
- Split from [mcp-serve-host](../mcp-serve-host/spec.md); part of the `MCP` family, IDs keep their numbers.

## Terms
- **receipt**: durable per-`request_id` launch record in `~/.afm/serve`.

## Requirements

### MCP-R25 Launch is idempotent per `request_id` and never blindly restarted
`afm_run_start` creates a receipt (tmp+fsync+link) before work; the same `request_id` with the same params returns the same
launch (answered from the receipt even if inputs changed), different params → `request_conflict`; a failed start spends the id.
Unknown fate becomes `uncertain`, then `lost` (not if a pid was found); the host never restarts a child.

Evidence: `afm:pkg/serve/receipts_test.go` `TestCreateReceiptIsIdempotent`, `TestCreateReceiptConflictOnDifferentParams`,
`TestCreateReceiptSurvivesCrashBeforeLink`, `TestConcurrentCreateYieldsOneWinner`; `afm:pkg/serve/launch_test.go`
`TestStartIsIdempotentPerRequestID`, `TestReplayIsAnsweredFromTheReceiptAfterItsInputsChanged`, `TestRecoverUnknownLaunchIsLostNotRestarted`,
`TestSpawnFailureIsRecorded`; `afm:pkg/serve/binding_test.go` `TestUncertainExpiryKeepsAProcessFoundMeanwhile`

#### MCP-S21 duplicate request
- GIVEN a launch accepted for `request_id: r1`
- WHEN `afm_run_start` is called again with `r1` and identical params
- THEN the same `launch_id` is returned and no second child starts

### MCP-R26 Child processes are detached and receive no secrets in argv
The child `afm run` starts without the request context (cancelling the MCP call does not kill it), in its own session, stdin
`/dev/null`, log 0600, filtered env; the task goes as `--task @file`, removed when ready/ended. The child outlives the launcher.
Child MCP groups are limited to what the host allows; an empty host set means read-only children.

Evidence: `afm:pkg/serve/launch_test.go` `TestStartSpawnsADetachedChildWithTypedArgv`, `TestStartedChildSurvivesTheLauncher`,
`TestStartLimitsGroupsToWhatTheHostAllows`, `TestHostWithoutChildGroupsStartsReadOnlyRuns`, `TestRecoverRemovesPromptsWithoutAReceipt`;
`afm:pkg/serve/gateway_test.go` `TestCancelledStartRequestDoesNotKillTheChild`

### MCP-R27 Admission by checkout identity and limits
A launch conflicts with a live run of the same resolved checkout and effective run name (worktree, else flow name), using
the identity stored in the first receipt. `max_running` (default 4) and `max_starting` (default 2) are enforced
(`limit_running`/`limit_starting`). A launch not ready within `ReadyTimeout` is `failed` and frees its starting slot, but keeps
its running slot and identity until its process exit is proven; an orphaned Docker container holds its slot.

Evidence: `afm:pkg/serve/launch_test.go` `TestAdmissionComparesCheckoutAndRunName`, `TestAdmissionLimits`, `TestUnreadyEndpointFailsAtTheReadyDeadline`;
`afm:pkg/serve/admission_test.go` `TestAdmissionKeepsTheIdentityAcceptedAtLaunch`, `TestAdmissionTellsCheckoutsApart`,
`TestTimedOutLaunchHoldsItsRunningSlotUntilItsProcessExits`, `TestDockerOrphanHoldsItsSlotUntilTheContainerIsGone`

## Errors and rejections
| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| MCP-E21 | same `request_id`, other params | `request_conflict` | `TestCreateReceiptConflictOnDifferentParams` |
| MCP-E22 | same checkout + run name live | `conflict` | `TestAdmissionComparesCheckoutAndRunName` |
| MCP-E23 | over limits | `limit_running` / `limit_starting` | `TestAdmissionLimits` |

# Host `afm serve`: cancel, release and run outcomes

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline; updated for afm engine `v1.3.0`.

## Scope
- Signals the host sends to managed runs, the grace before a kill, orphaned Docker runs, and the outcomes the host
  keeps after a managed process exits (`afm:pkg/serve/control.go`, `afm:pkg/serve/receipts.go`).
- Split from [mcp-serve-host](../mcp-serve-host/spec.md); part of the `MCP` family, IDs keep their numbers. The stop
  itself is [run-lifecycle-stop](../run-lifecycle-stop/spec.md).

## Terms
- **managed / attached**: as in [mcp-serve-host](../mcp-serve-host/spec.md).
- **`active_orphaned`**: the host-side afm process is gone, the Docker container still answers.

## Requirements

### MCP-R24 Signals only to managed runs after identity re-check
Cancel (active workflow) and release (finished, held) apply only to managed runs; attached gets `not_managed` and is never
signalled. Before signalling the host re-checks the start marker (pidfd on Linux) and a fresh `/api/runtime`; a mismatch or
advanced run is `run_changed` with no signal. A native run that ignores SIGINT is killed only after the run's own bound for stopping
(`runstop.Interrupted`, 95 s; the sweep and the wait use the controller's clock), never in the middle of its clean stop
(hooks, drain, server stop); a Docker run gets SIGINT only (`stop_pending`, also after that bound). A Docker run whose
host-side afm is gone while its container still answers (`active_orphaned`) is not signalled at all: cancel and release
answer `orphaned_container` (kind `conflict`) telling the owner to stop the container by hand, `cancel_requested` is not
written, the listing offers neither action and the retention sweep skips it. Wrong preconditions signal nothing.

Evidence: `afm:pkg/serve/control_test.go` `TestCancelInterruptsAnActiveRun`, `TestReleaseInterruptsAFinishedHeldRun`, `TestPreconditions`,
`TestStartMarkerMismatchSendsNoSignal`, `TestEndpointOfAnotherInstanceSendsNoSignal`, `TestRunThatAdvancedSinceTheStatusIsNotSignalled`,
`TestAttachedRunsAreNeverSignalled`, `TestNativeRunThatIgnoresInterruptIsKilledAfterTheGrace`, `TestDockerRunIsNeverKilled`,
`TestKillIsRecheckedAgainstTheMarker`, `TestInterruptedRunIsGivenItsOwnStopTime`, `TestOrphanedContainerIsNotStopped`;
`afm:pkg/serve/gateway_test.go` `TestOrphanedContainerOffersNoStop`; `afm:pkg/serve/gateway_test.go` `TestAttachedRunCannotBeCancelled`

### MCP-R34 Run outcomes and cancellation requests survive managed process exit

`afm_runs_list` can return an optional `outcome`. A verified live endpoint can report `finished`, `failed` or `interrupted`. When the host observes that a managed process has exited, it records the outcome in the receipt for the observed run ID. A terminal journal status takes precedence. A journal still at `running` gives `process_exited`. Startup failure can give `launch_failed`, and a lost launch or indeterminate exit can give `unknown`. A receipt from an older host can omit the outcome. A later repeat cycle only receives a saved outcome that matches its run ID.

For a launch whose process exited, `run_status` in `afm_runs_list` comes from that saved outcome, not from a journal reread: `finished`/`failed`/`interrupted` give the same status, `process_exited` gives `running`, `launch_failed` and `unknown` give none. The journal is read only when no outcome is saved for that run ID, so a run directory continued by a later process does not change the row.

For a managed cancel, the host persists the target run ID before signalling. The matching row exposes `cancel_requested: true`, including while a Docker stop is pending. A release or an external interrupt alone does not set this flag. Consumers can read the list after a forwarded wait returns `run_unavailable`.

Evidence: `afm:pkg/serve/receipts_test.go` `TestReceiptOutcomeIsBoundToTheObservedRun`, `afm:pkg/serve/gateway_test.go` `TestRunsListTakesTheEndedStatusFromTheReceipt` and `afm:cmd/afm/serve_integration_test.go` `TestServe` (“cancel, release and report after exit”, “process killed before workflow completion”).

## Errors and rejections
| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| MCP-E24 | cancel/release attached run | `not_managed` | `TestAttachedRunCannotBeCancelled` |
| MCP-E25 | cancel finished / release running | `PreconditionError`, no signal | `TestPreconditions` |
| MCP-E30 | cancel/release of an `active_orphaned` Docker run | `orphaned_container` (kind `conflict`), no signal, no `cancel_requested` | `TestOrphanedContainerIsNotStopped` |

## Coverage gaps and discrepancies
- **MCP-G20** (untested): live Docker cancellation remains a coverage gap. Native macOS cancel, release and forced process exit are covered by `TestServe`. The Docker grace-period behavior is covered by `TestDockerRunIsNeverKilled`.
- **MCP-G07** (untested): `engineCloseDrain` inside `runstop.Interrupted` mirrors an unexported engine constant
  ([run-lifecycle-stop](../run-lifecycle-stop/spec.md) RUN-G43); the 95 s grace needs a manual check on an engine upgrade.

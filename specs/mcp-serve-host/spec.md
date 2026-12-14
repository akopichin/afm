# Host `afm serve`: discovery, launch, attach and forwarding

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline.

## Scope
- The host `afm serve` (`afm:pkg/serve`, `afm:cmd/afm/serve.go`, `docs/serve.md`): single instance, ownership,
  liveness, launch, attach, forwarding gateway, `serve.yaml`; cancel/release, stop grace and run outcomes are in
  [mcp-serve-host-control](../mcp-serve-host-control/spec.md); launch, child processes and admission in
  [mcp-serve-host-launch](../mcp-serve-host-launch/spec.md).
- Out of scope: the run registry record and `--task` written/consumed by `afm run`
  (`../mcp-serve-run/spec.md`); the per-run `/mcp` service and stdio bridge
  (`../mcp-serve/spec.md`); HTTP modes (`../http-api/spec.md`). Part of the `MCP` family;
  IDs continue the shared numbering.

## Terms
- **managed**: launched by this host (has a receipt). **attached**: explicit `afm_run_attach`, or a manual run
  (registry record without `launch_id`) whose endpoint confirmed its `instance_id`. **discovered**: unverified.
- **identity**: `instance_id` + process start marker + fresh `/api/runtime` answer.
- **receipt**: durable per-`request_id` launch record in `~/.afm/serve`.

## Requirements

### MCP-R21 One host per user; its endpoint is published
A second `afm serve` exits 1 naming the first host's pid and endpoint. Default port 8100; `--port 0` picks a free port
written to `~/.afm/serve/host.json`. `--mcp-allow` accepts `reply,stages,approve,budget,runs` or `read`; default is all
(CLI decision). Invalid flags or config fail at startup.

Evidence: `afm:pkg/serve/app_test.go` `TestOpenRefusesASecondHostAndNamesTheFirst`, `TestEndpointIsPublishedInHostJSON`;
`afm:cmd/afm/serve_test.go` `TestServeRefusesASecondHost`, `TestServeRejectsBadFlagsAndConfig`; `afm:pkg/serve/gateway_test.go` `TestParseHostGroups`

### MCP-R22 Host owns only its state and never stops runs on its own exit
The host writes only under `~/.afm/serve`; it never deletes projects or run directories. SIGINT/SIGTERM of the host leave
every run running; a restarted host adopts them. The only foreign deletion is a registry record with proven exit, re-read
before removal; each observation is saved before the record is removed, at startup and in every listing or lookup by
`run_id` (`Discovery.Reap`). A call its client gave up on (context ended) removes nothing: a probe that failed only
because of it could otherwise take a running Docker container's record for an exited one. Startup also removes the
`<name>.tmp-*` leftovers of an interrupted rewrite in every state directory (root, `launches/`, `logs/`, `tasks/`),
matched by file name only. Old launches are forgotten by MCP-R37.

Evidence: `afm:pkg/serve/app_test.go` `TestShutdownLeavesRunsRunningAndARestartAdoptsThem`, `TestOpenRemovesRecordsOfExitedProcessesOnly`;
`afm:pkg/serve/discovery_test.go` `TestReapRemovesOnlyProvenExit`, `TestReapKeepsARecordThatChangedMeanwhile`;
`afm:pkg/serve/binding_test.go` `TestStartupReapSavesTheExitedRecordsRunsFirst`, `TestStartupReapKeepsARecordItCouldNotSave`;
`afm:pkg/serve/inventory_test.go` `TestGivenUpCallKeepsTheRecordOfARunningContainer`; `afm:pkg/serve/receipts_test.go` `afm:pkg/serve/state_test.go` `TestAcquireRemovesTempLeftoversInEveryStateDirectory`, `TestAcquireSweepsOnlyItsOwnDirectoryWhoseNameLooksLikeAPattern`;
`afm:cmd/afm/serve_integration_test.go` `TestServe` ("host shutdown leaves the run", "host SIGKILL and restart reconnects")

#### MCP-S20 host restart
- GIVEN a managed core run started by the host
- WHEN the host receives SIGTERM and a new `afm serve` starts
- THEN the run kept running and is listed again as managed

### MCP-R23 Runs are classified by verified identity
`afm_runs_list` reports ownership, liveness (`active`, `active_orphaned`, `unreachable`, `stale`, `exited`,
`identity_mismatch`), launch state and actions. A record is accepted only when `/api/runtime` returns the same
`instance_id` and `run_id`; a forged or reused-port record is `identity_mismatch` and never controlled. A verified
manual run is `attached` from the listing alone. After the listing removes the record of an exited process, a
managed launch shows only its `launch.state` (`exited`), an attached run `unreachable`, and a run known only from the
listing disappears.

Evidence: `afm:pkg/serve/discovery_test.go` `TestClassify`, `TestClassifyReprobesBeforeCallingARunStale`, `TestScanClassifiesEveryRecord`;
`afm:pkg/serve/inventory_test.go` `TestInventoryOwnership`, `TestVerifiedManualRunIsAttached`; `afm:pkg/serve/gateway_test.go`
`TestRunsListShowsOwnershipLivenessAndActions`; `TestServe` ("lists a verified manual run as attached")

### MCP-R28 Attach and history survive process exit
`afm_run_attach` takes a loopback API URL, verifies identity and stores the binding in `attached.json` under one lock.
Repeat history lives in receipts and `attached.json` (bounded); every observation is merged before display; stale
observations never move the current run back. `afm_run_report` reads managed/attached runs from files after exit;
a merely discovered run needs attach first.

Evidence: `afm:pkg/serve/inventory_test.go` `TestAttach`, `TestAttachRefusals`, `TestAttachedFollowsTheRepeatedRun`,
`TestFindResolvesEarlierCyclesFromTheReceiptAfterExit`, `TestResolveActiveDiscoveredNeedsAttach`; `afm:pkg/serve/binding_test.go`
`TestMergeRunBinding`, `TestRegisteredAttachmentKeepsItsRunsAfterExit`, `TestADelayedReattachCannotMoveTheRunBack`;
`afm:pkg/serve/state_test.go` `TestUpdateAttachedKeepsEveryConcurrentUpdate`; `afm:pkg/serve/gateway_test.go` `TestReportReadsAFinishedRunFromItsFiles`

### MCP-R29 Gateway forwards the single-run catalog by `run_id`
Host tools are the run catalog plus a required `run_id`, offered by host groups and checked per call. Forwarding works for
managed and attached runs only. A session is accepted after `afm_run_status` in the same session confirms `run_id` and
`instance_id`; a stale id gets `run_changed`, never the next run's data. After a broken transport, control is not retried
(`outcome_unknown`); read-only is retried once. Waits per run are bounded.

Evidence: `afm:pkg/serve/gateway_test.go` `TestGatewayOffersToolsByGroup`, `TestForwardedToolsRequireRunID`,
`TestForwardingRefusesRunsTheHostDoesNotOwn`, `TestStaleRunIDGetsRunChangedNotTheNextRunsData`, `TestSessionIsRefusedForAnotherInstanceOfTheSameRun`,
`TestControlIsAppliedOnceWhenTheConnectionBreaks`, `TestReadOnlyCallIsRetriedOnceAfterABrokenConnection`, `TestGroupIsCheckedOnEveryCall`,
`TestWaitsPerRunAreBounded`; `TestServe` ("run_changed after a repeat cycle")

#### MCP-S22 broken connection during control
- GIVEN a forwarded `afm_stage_decide` whose transport breaks mid-call
- WHEN the gateway handles the failure
- THEN it returns `outcome_unknown` and does not resend the call

### MCP-R30 Subscriptions are relayed per host session
One upstream subscription per resource; a disconnecting host client releases its subscriptions; a lost run session notifies
subscribers once; reconnect replays subscriptions of the same run id only; `Close` cancels forwarded calls and run sessions
before host sessions, so a parked wait does not block shutdown.

Evidence: `afm:pkg/serve/gateway_test.go` `TestSubscriptionsAreRelayedOncePerResource`, `TestDisconnectedHostClientReleasesItsSubscriptions`,
`TestLostSessionNotifiesSubscribersOnce`, `TestGatewayCloseDoesNotWaitForParkedForwardedWaits`; `afm:pkg/serve/subscriptions_test.go`
`TestRepeatDoesNotCarryOldRunSubscriptions`, `TestReconnectReplaysSubscriptionsOfTheSameRun`, `TestLastUnsubscribeCannotUndoANewerSubscribe`

### MCP-R31 Loopback URLs only; transport errors never leak the URL
All run URLs pass `ParseLoopbackURL` (http, loopback, no userinfo); redirects are not followed; transport failures surface as
`*RemoteError` with fixed text.

Evidence: `afm:pkg/serve/endpoint_test.go` `TestParseLoopbackURL`, `TestParseLoopbackURLErrorsNeverEchoCredentials`,
`TestProbeRuntimeNeverFollowsRedirects`, `TestProbeRuntimeRefusesNonLoopback`; `afm:pkg/serve/remote_errors_test.go` `TestProbeRuntimeHidesTransportErrors`,
`TestAttachHidesTransportErrors`; `afm:pkg/serve/gateway_test.go` `TestAttachRefusalDoesNotEchoCredentials`

### MCP-R32 `serve.yaml` allowlists what can start
Only listed projects (absolute existing dirs) and pipelines can be started; ids are lowercase/digits/dashes; a missing file is an
empty config (list/attach still work). `retention.release_after` is off by default and releases only after continuous observation.

Evidence: `afm:pkg/serve/config_test.go` `TestParseConfigFull`, `TestParseConfigDefaults`, `TestParseConfigRejects`, `TestLoadConfigMissingFileIsEmpty`;
`afm:pkg/serve/control_test.go` `TestSweepIsOffByDefault`, `TestSweepReleasesAfterContinuousObservation`

### MCP-R35 A lookup by `run_id` picks the live process and probes only that run's processes
`Resolve` (forwarded tools, resource reads, subscriptions, cancel, release) classifies only the records that name the
`run_id` — by the record (`RunID`/`PreviousRunIDs`) or by the saved binding of their receipt/attachment — so a hung
process of another run adds nothing to the call; an attachment without a registry record is still probed. When a dead
record and a live process name the same `run_id` (a continued run directory), the live owned process wins;
`run_unavailable` is answered only when no live candidate exists. `afm_runs_list` probes all runs, side by side through
`inParallel` (at most 8 at once, rows in the original order), so within each phase (records, then run statuses) a hung run costs one
check of one record per queue of 8; one probe request takes up to 3 s, and a check of a record with an expired lease, no answer and an unknown process state repeats it after a 1 s pause (up to 7 s); an exited record is classified once more before it is reaped. No bound is promised for the whole call. `afm_run_report`
probes only the processes of the requested `run_id` (`runQuery.Report`): an attachment without a registry record only when
its saved runs name it, and a `run_id` that cannot be a run directory name is answered `no such run` before any probe.

Evidence: `afm:pkg/serve/inventory_test.go` `TestResolvePrefersTheLiveProcessOfARun`,
`TestResolveProbesOnlyTheProcessesOfTheRun`, `TestListProbesSideBySideWithinABound`, `TestReportFindProbesOnlyTheProcessesOfTheRun`;
`afm:pkg/serve/gateway_test.go` `TestRunsListAsksTheRunsSideBySide`, `TestReportRefusesARunIDThatNamesNoRunBeforeAnyProbe`; `TestTheNextAnswerRepairsARunFiledAsEarlier`;
`afm:pkg/serve/inventory.go` `Resolve`

### MCP-R36 A hung connection delays only its own run
Connecting to a run takes a lock per session key, not one for the host, and a waiter gives up with its call's
context: a run whose MCP `initialize` hangs delays only calls to itself, which fail with `connect to the run: …`.

Evidence: `afm:pkg/serve/gateway_test.go` `TestHungConnectHoldsUpOnlyItsOwnRun`; `afm:pkg/serve/forward.go`

## Errors and rejections
| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| MCP-E20 | second host | exit 1 naming pid and endpoint | `TestServeRefusesASecondHost` |
| MCP-E26 | forwarded call with stale `run_id` | `run_changed` | `TestStaleRunIDGetsRunChangedNotTheNextRunsData` |

## Coverage gaps and discrepancies
- **MCP-G21** (doc-only): "budgets cannot be set at start" is stated in `docs/serve.md`; no test asserts the absence.

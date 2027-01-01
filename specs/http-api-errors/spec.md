# HTTP API: error bodies, query cursors and route availability

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline; updated for afm engine `v1.3.0`.

## Scope
- The one JSON shape of an error answer on stage, flow, graph, assistants and mesh routes and how a failure is
  classified into it; numeric query cursors; which collaboration routes exist when the switch is off; routes that
  were removed.
- Split from [http-api](../http-api/spec.md); part of the `API` family, IDs continue the shared numbering.
- Out of scope: guard refusals ([http-api-guards](../http-api-guards/spec.md)), file reads
  ([http-api-files](../http-api-files/spec.md)).

## Terms
- **error body**: `{"error": <code>, "message": <text>}` with `Content-Type: application/json`; `message` is omitted
  when empty.

## Requirements

### API-R28 Every refusal is one JSON error body, classified in one place
`writeError` renders a failure in this order: an `*engine.Error` by its `Kind` (invalid 400, not_found 404, conflict
409, closed 503, internal 500) with its own code, or its kind as the code; an admission rejection with the statuses
the agent API shares; anything else as 500 `{"error":"internal","message":"internal error — see the afm log for
details"}` whose text goes only to the log, with the run's secrets redacted by `Config.RedactSecrets`, which `server.New`
requires (it panics without; no fallback guesses the secrets from afm's environment). afm keeps no table of engine sentinels and compares
no error with one: the engine's flow and graph groups type their refusals themselves (flow paused, run finalizing, no
review pause, notes limits, stale content…) with the codes afm gave them before, and the text of the refusal as the
message. The classifier is shared with MCP (`ClassifyEngineError`). The handlers' own refusals use codes
`invalid_stage_id`, `invalid_request_body`, `not_supported` (retry-hook/skip-hook without the hook adapter),
`unsupported_media_type` and `body_too_large`. `run_finalizing` is 503 on flow, graph and assistants routes alike;
`note_too_long` is 400.

Evidence: `afm:pkg/server/error_dialects_test.go` `TestErrors_AFinalizingRunIsUnavailableOnEveryRoute`,
`TestErrors_EveryStageRouteRefusalIsJSON`, `TestErrors_AnUnexpectedFailureKeepsItsTextOutOfTheResponse`;
`afm:pkg/server/engine_parity_test.go` `TestEngineParity_FlowAndGraphRefusals`; `afm:pkg/server/errors.go`
`writeError`, `ClassifyEngineError`

#### API-S19 unexpected failure
- GIVEN a stage command whose engine call fails with a plain `error` containing a path
- WHEN the client sends the command
- THEN the answer is 500 with code `internal` and the generic message, the text appears only in the afm log

#### API-S22 a server without a redactor does not start
- GIVEN a `server.Config` with `RedactSecrets` nil
- WHEN `server.New` is called
- THEN it panics, naming `Config.RedactSecrets` as required

### API-R29 A numeric query cursor is validated
An absent or empty `cursor` / `after_seq` is 0. A value that is not a number answers 400 `invalid_cursor`
(discussion messages, assistant events) or `invalid_after_seq` (side-agent state and stream). A discussion cursor at
or above 2^63 is an empty last page, not a panic.

Evidence: `afm:pkg/server/cursor_query_test.go` `TestCursorQueries_RefuseAValueThatIsNotANumber`,
`TestCursorQueries_TreatAnAbsentCursorAsTheStart`; `afm:cmd/afm/run_collaboration_cursor_test.go`
`TestDiscussionMessages_CursorPastTheEndIsAnEmptyLastPage`

### API-R30 Helper controls work with collaboration off
`cmd/afm` wires the task tree and helper commands unconditionally (`wireCollaboration`): `GET /api/stages/{id}/assistants`
and `/api/assistants/{id}/{pause,continue,cancel,waive,events,activity,raw}` answer when the Collaboration switch is
off (the engine counts required tasks regardless); attaching reaches the engine and answers 404
`feature_disabled`. Profiles and discussion routes stay 404 and `capabilities.collaboration` stays false.

Evidence: `afm:cmd/afm/run_collaboration_wiring_test.go` `TestWireCollaboration_KeepsExistingHelpersReachableWhenSwitchedOff`;
`afm:cmd/afm/run_collaboration.go` `wireCollaboration`

### API-R31 Review-pause notes are decided by the engine
Flow notes add/update/delete do not pre-check the review state: the engine answers 409 `flow_not_paused` when no
review pause is active, and accepts the call otherwise, even while the lock-free state read lags.

Evidence: `afm:pkg/server/flow_handlers_test.go` `TestFlowNotes_TheEngineDecidesWhetherTheReviewIsPaused`;
`afm:pkg/server/engine_parity_test.go` `TestEngineParity_FlowAndGraphRefusals`

### API-R32 Proposal and draft-confirm routes do not exist
`GET /api/stages/{id}/proposals`, `POST /api/proposals/{id}/accept|dismiss` and `POST /api/side-agent/drafts/confirm`
were removed (no client used them); they answer 404, `server.Config` has no `ProposalActions` and
`AssistantActions` has no `PolicyRevision`. Agent proposals are still recorded by the run but cannot be accepted
over HTTP.

Evidence: `afm:pkg/server/server.go` (no such routes); `afm:cmd/afm/run_collaboration_wiring_test.go`
`TestWireCollaboration_KeepsExistingHelpersReachableWhenSwitchedOff` (no `/proposals` call is wired)

### API-R34 A budget hold is a conflict, an unknown stage is not found
A manual `POST /api/stages/{id}/continue` of a stage a budget holds, and a `POST /api/run/graph/commit` refused by a
budget hold, answer 409 `budget_held`; the message names the held scope and the reason
(`budget hold on <scope>: <reason>`). The stage stays paused, no stage is added. MCP `afm_stage_continue` answers the
same code (kind `conflict`). `GET` and `POST /api/stages/{id}/discussion` and `GET /api/stages/{id}/assistants` of a
stage the run does not have answer 404 `not_found` with the stage in the message; the discussion of a known stage
without posts is an empty page. afm reads the discussion through `engine.Run.StageDiscussion` and does not check
whether a stage exists itself.

Evidence: `afm:cmd/afm/budget_integration_test.go` `TestBudgetIntegration_ContinueOfAHeldStageIsAConflict`,
`TestBudgetIntegration_AddedStageUnderARunHoldIsAConflict`; `afm:cmd/afm/mcp_integration_test.go`
`TestMCPIntegrationContinueOfAHeldStageIsBudgetHeld`; `afm:cmd/afm/core_mode_integration_test.go`
`TestCoreMode_UnknownStageDiscussionAndHelpersAreNotFound`; `afm:cmd/afm/run_collaboration.go` `collaborationDiscussion`

#### API-S20 manual continue of a held stage
- GIVEN a core-mode run whose stage `build` its budget of 100 tokens holds after 115 tokens
- WHEN the client sends `POST /api/stages/build/continue`
- THEN the answer is 409 `budget_held` naming `stage:build` and `limit_reached`, and `build` stays `paused`

#### API-S21 discussion of an unknown stage
- GIVEN a running core-mode run without a stage `ghost`
- WHEN the client reads or posts to `/api/stages/ghost/discussion` or reads `/api/stages/ghost/assistants`
- THEN each answer is 404 `not_found` naming `"ghost"`

### API-R35 Reset of a usage limit
`POST /api/usage-limit/reset` with `{"provider"}` continues everything that waits for the usage limit of that
provider and answers 200 `{"woken": n}`; the provider is the one the quota of a stage or helper names. A body
without a provider answers 400; nothing waiting answers 409. The dashboard and the Telegram bot offer it for a stage
in `awaiting_quota` and one paused with a quota `pause_reason`, not for one a person paused.

Evidence: `afm:pkg/server/limit_reset_test.go` `TestLimitReset`; `afm:telegram-bot/limit_reset_test.go`
`TestLimitResetButton`; engine:internal/orchestrator/limit_reset_test.go

## Errors and rejections
| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| API-E21 | unexpected (untyped) failure | 500 `internal`, text in the log only | `TestErrors_AnUnexpectedFailureKeepsItsTextOutOfTheResponse` |
| API-E28 | `server.New` with a nil `RedactSecrets` | panic: `Config.RedactSecrets is required` | `TestNew_WithoutRedactSecretsPanicsWithAClearMessage` |
| API-E22 | non-numeric cursor | 400 `invalid_cursor` / `invalid_after_seq` | `TestCursorQueries_RefuseAValueThatIsNotANumber` |
| API-E23 | run finalizing on a flow, graph or assistants route | 503 `run_finalizing` | `TestErrors_AFinalizingRunIsUnavailableOnEveryRoute` |
| API-E26 | continue or graph commit under a budget hold | 409 `budget_held` | `TestBudgetIntegration_ContinueOfAHeldStageIsAConflict` |
| API-E27 | discussion or helper tree of an unknown stage | 404 `not_found` | `TestCoreMode_UnknownStageDiscussionAndHelpersAreNotFound` |

## Coverage gaps and discrepancies
- **API-G09** (code≠doc): GET routes of run files and `/dialog` with a wrong id still answer `text/plain` through
  `http.Error`/`http.NotFound`; budgets keep their own error body (`request_too_large`).
- **API-G10** (resolved): the graph commit refused by a budget hold answers 409 `budget_held` (API-R34),
  `TestBudgetIntegration_AddedStageUnderARunHoldIsAConflict`.
- **API-G11** (untested): `writeSideAgentErrCode`, `writeFilesError` and `writeBudgetError` are separate JSON writers.

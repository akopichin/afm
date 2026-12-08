# HTTP API: guards, Origin rule and request limits

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline; updated for afm engine `v1.3.0`.

## Scope
- What the API refuses before a handler runs: loopback Host (`LocalGuard`), foreign Origin on mutations and on the
  `/ws` upgrade, request body limits, WebSocket frame limits, bearer tokens.
- Split from [http-api](../http-api/spec.md); part of the `API` family, IDs continue the shared numbering.
- Out of scope: error bodies ([http-api-errors](../http-api-errors/spec.md)), the live stream itself
  ([http-api-live](../http-api-live/spec.md)).

## Terms
- **browserGuard**: the middleware around the whole API mux (`afm:pkg/server/local_guard.go`).
- **same origin**: `Origin` scheme http/https and host equal to the request `Host`, case-insensitive.

## Requirements

### API-R09 Guarded routes admit only local requests
`/mcp` and `/api/stages/{id}/approval` go through `LocalGuard`: methods GET/POST/DELETE only, loopback `Host`
(`127.0.0.1`, `localhost`, `[::1]`), absent or same-origin `Origin`, body ≤ 1 MiB. The bind address is not trusted.
Owner-wait routes require the owner bearer token and agent-mesh routes the agent bearer; these refusals are
identical in core and dashboard.

Evidence: `afm:pkg/server/local_guard_test.go` `TestLocalGuardMatrix`, `TestLocalGuardIgnoresBindAddress`,
`TestLocalGuardLimitsBody`; `afm:pkg/server/approval_test.go` `TestApprovalGuardedByLocalHost`;
`afm:cmd/afm/core_mode_integration_test.go` `TestCoreMode_TransportRefusals`; `afm:pkg/server/local_guard.go`
`LocalGuard`, `originAllowed`

#### API-S08 foreign Origin on a mesh mutation
- GIVEN a core run
- WHEN `POST /api/mesh/board` carries `Origin: http://evil.example`
- THEN the answer is 403 `forbidden_origin`

### API-R25 Every mutation and the WebSocket upgrade check Origin
`browserGuard` wraps the whole mux: a request with a method other than GET/HEAD/OPTIONS, or a WebSocket upgrade,
whose `Origin` is present and is not the same origin as `Host` is refused with 403 `forbidden_origin` before any
handler (stage, flow, graph, mesh, assistants, budgets and the rest). A request without `Origin` passes (agents, the
SDK sets its own), and the loopback Host is not required outside `LocalGuard`. `null`, `file://` and other schemes
are refused. GET with a foreign Origin is answered (CORS keeps the page from reading it). The Origin rule runs
before owner/agent authentication; a route's own authentication is still the first check for a request without a
foreign Origin. The upgrader's `CheckOrigin` returns true because `browserGuard` already decided.

Evidence: `afm:pkg/server/api_guard_test.go` `TestAPIGuard_RefusesForeignOriginOnStageAndFlowMutations`,
`TestAPIGuard_AdmitsRequestsWithoutOriginOrFromTheSameOrigin`, `TestAPIGuard_RefusesForeignOriginOnTheWebSocket`;
`afm:pkg/server/owner_waits_test.go` `TestOwnerWaits_AuthenticationComesBeforeBodyChecks`;
`afm:pkg/server/budgets_test.go` `TestBudgets_PostRejectsForeignOrigin`; `afm:pkg/server/local_guard.go`
`browserGuard`

#### API-S18 foreign page posts to a stage route
- GIVEN a dashboard run and a page on another origin
- WHEN the page sends a simple `POST /api/stages/{id}/revise` or opens `/ws`
- THEN the answer is 403 `forbidden_origin` and nothing changes; the same request without `Origin` is served

### API-R26 Request bodies are capped at 1 MiB, attachments at 10 MiB
`browserGuard` answers 413 `body_too_large` before the handler for a declared `Content-Length` over 1 MiB and caps
a body without one with `MaxBytesReader`. Attachment upload (`POST /api/stages/{id}/attachments`) is exempt and keeps
`engine.MaxAttachmentBytes` (10 MiB). Smaller handler limits (budgets 16 KiB with `request_too_large`, side-agent,
MCP) stay; above 1 MiB they answer `body_too_large`.

Evidence: `afm:pkg/server/api_guard_test.go` `TestAPIGuard_CapsRequestBodies`,
`TestAPIGuard_AttachmentUploadKeepsItsLargerLimit`; `afm:pkg/server/budgets_test.go`
`TestBudgets_UpdateRejectsOversizedBody`; `afm:pkg/server/server.go` `isAttachmentUpload`

### API-R27 The WebSocket reader is bounded and a writer exit ends the connection
The server reads client frames of at most 4 KiB (`maxClientFrameBytes`; the dashboard sends only control frames);
a larger frame closes the connection (close code 1009). Any exit of the writer — write error, full queue, closed
channel, `Shutdown` — closes the connection at once, so `ConnectedClients()` drops without waiting for the 60 s pong.

Evidence: `afm:pkg/server/api_guard_test.go` `TestWebSocket_DropsAClientThatSendsAnOversizedFrame`,
`TestWebSocket_WriterExitEndsTheConnection`; `afm:pkg/server/websocket.go` `readPump`

## Errors and rejections
| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| API-E04 | non-loopback Host on guarded route | 403 `forbidden_host` | `TestLocalGuardMatrix` |
| API-E05 | foreign Origin on a mutation, `/ws` upgrade or guarded route | 403 `forbidden_origin` | `TestLocalGuardMatrix`, `TestCoreMode_TransportRefusals`, `TestAPIGuard_RefusesForeignOriginOnStageAndFlowMutations` |
| API-E06 | body > 1 MiB (attachments 10 MiB) / bad method on a guarded route | 413 `body_too_large` / 405 `method_not_allowed` | `TestLocalGuardLimitsBody`, `TestAPIGuard_CapsRequestBodies` |
| API-E07 | missing/wrong bearer on owner/agent routes | 401 (`WWW-Authenticate: Bearer` for owner) | `TestCoreMode_TransportRefusals` |

## Coverage gaps and discrepancies
- **API-G02** (resolved): the `/ws` upgrade and stage/flow routes had no Origin check; `browserGuard` now applies the
  rule to every mutation and the upgrade (API-R25).

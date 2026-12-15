# Core mode: HTTP API without the dashboard

`afm run --mode core` runs the same engine as the default mode and serves the
same HTTP API, but mounts no Web UI. Use it when another program (for example
the [Go SDK](sdk.md)) drives the run and nobody needs the dashboard.

```bash
afm run --mode core --port 9876 path/to/flow.yaml
```

`--mode` accepts `dashboard` (the default) and `core`. Any other value is
refused before the run starts.

## Port is required

Core exists to expose the API, so it needs a positive port from `--port` or
`server.port`. `--port=0` or `server.port: 0` with `--mode core` fails at startup
with an error and creates no run. If the port is already taken, the process also
exits with an error instead of running without an API.

## What differs from the dashboard

- `GET /` and the other UI paths return `404`; every `/api/*` route and `/ws`
  work as in the dashboard.
- The console prints `api: http://localhost:<port>` instead of the dashboard
  block, and afm never opens a browser tab (`server.open_browser` is ignored).
- Stages that need a human still wait for one: answer questions and approve
  plans through the [API](dashboard.md) (or the SDK) instead of the page.

## Runtime and readiness

`GET /api/runtime` tells a client which mode it is talking to and whether the run
can accept work:

```json
{"protocol_version": 1, "mode": "core", "run_id": "my-flow-20261107-100000-ab12", "ready": true}
```

`ready` turns `true` once the workflow of this process has started (for a resumed
run, once its new start is saved) and stays `true` until shutdown begins, so a
resumed run never shows the previous process's result while `ready` is `true`. A
client should poll until `ready` is `true`; the SDK does this for you with
[`ModeCore`](sdk.md#core-mode). The dashboard mode
reports the same fields with `"mode": "dashboard"`. If the run fails after
`ready` became `true`, the process still exits, so a client must also handle the
connection dropping.

## Lifetime

- After the run reaches its result, core keeps the API up so a client can read
  the final state, and prints `api: holding the final state until interrupted`.
  It stops only on interrupt (`Ctrl+C` / `SIGINT`, or `SIGTERM`) and exits with code `0`.
- The API stays up until the run is drained. After an interrupt afm gives work
  that is still running one wait of up to 30 seconds (it does not wait first and
  then again); work that outlives it is named, the API stops without waiting,
  and the command exits with code `1`. After a drain that finished, the server
  waits up to 15 seconds for requests in flight and then drops the connections
  still open. See [Stopping afm run](stage-lifecycle.md#stopping-afm-run).
- A run held by a [budget limit](budgets.md) stays open: update the limit and
  continue through `POST /api/budgets/update` with `resume: true`.
- A failed stage does not stop the process: you can inspect it and use **Retry**
  through the API. With `--exit-on-fail` the run stops and the command exits with
  code `1`, as in the dashboard mode.
- With [`repeat`](flow-reference.md#repeat-run-successful-flows-again) the API
  stays on the same port between cycles (a short pause, then the next cycle). The
  last cycle is held until interrupt.
- **`SIGINT` and `SIGTERM` are the same clean stop.** `SIGTERM` (for example from
  `docker stop`, a process supervisor or a CI cancellation) drains the run, stops
  the server and closes the run like `Ctrl+C`, and the command exits with code
  `130` (`0` while core is holding the final state). Inside Docker, `docker stop`
  sends `SIGTERM` to afm, which drains the run. afm may need up to 110 seconds
  ([Stopping afm run](stage-lifecycle.md#stopping-afm-run)), so it starts the container
  with `--stop-timeout=120`: a plain `docker stop <container>` waits for the drain. A
  container started by an earlier afm needs `docker stop -t 120 <container>`. A
  signal that arrives while afm is still preparing the run, on the host or before
  the container has started, ends the command with `130` before any run starts.

Restarting `afm run --mode core` on the same flow resumes the run as usual; see
[Stage lifecycle](stage-lifecycle.md).

## MCP

With an API port, the [Model Context Protocol](mcp.md) is served on `/mcp` of the same
port by default, with every permission group allowed. Use `--mcp-allow read` (or a list
of groups) to narrow it and `--mcp-off` to turn it off. It works in dashboard mode too.

## Initial task

`--task` appends a task to the flow prompt that every agent of the run receives:

```bash
afm run --mode core --port 9876 --task "Fix the flaky login test" flow.yaml
afm run --task @task.md flow.yaml        # a file
cat task.md | afm run --task @- flow.yaml  # stdin
afm run --task https://example.com/task.txt flow.yaml
```

- The value is text, `@file`, `@-` or an `http(s)` URL that answers `200` with a `text/*` body.
  A URL with credentials is refused, and errors never print the query string.
- At most 1 MiB of valid UTF-8; an empty or whitespace-only task is refused. Any refusal happens
  before a run, worktree or container is created.
- Waiting for the task source ends on a stop signal (`Ctrl+C`, `SIGTERM`): the command exits
  `130` for `@-`, for `@file` (a named pipe nobody writes to included) and for a URL, and
  starts nothing.
- A task always starts a **new** run. It is saved as `task.md` (mode `0600`) in the run
  directory, so a later `afm run` that resumes this run, and every
  [repeat](flow-reference.md#repeat-run-successful-flows-again) cycle, keep it without `--task`.
- Inline text is visible in the argv of the `afm run` process itself, so use `@file` or `@-` for
  text that must stay out of the process list. It is never put in `docker run` arguments, and the SDK
  and `afm serve` pass it by stdin or a file.

## Discovery

While it runs, `afm run` with an API registers itself in `~/.afm/active-runs/` so that
[`afm serve`](serve.md) can find it, and removes the record when it exits. The record
holds no secrets. The registry directory is created with mode `0700`.

## Docker

With `docker.enabled: true` core re-executes into the container like any run, and
the port is published as `-p 127.0.0.1:<port>:<port>`. The host never opens a
tab. See [Docker](docker.md).

## Errors and limits of the HTTP API

- **Error body.** A failed stage-command, flow, graph, assistants or mesh route answers
  JSON `{"error": code, "message": text}` (`message` is omitted when there is nothing to add)
  with `Content-Type: application/json`; the
  Go SDK exposes it in `HTTPError.Body`. An engine error without its own code gets
  `invalid`, `not_found`, `conflict`, `closed` or `internal` as `error`. A handler's own
  refusals use `invalid_stage_id`, `invalid_request_body`, `not_supported`,
  `unsupported_media_type` and `body_too_large`. An unexpected error is
  `500 {"error":"internal","message":"internal error — see the afm log for details"}`;
  its text goes only to the afm log, secrets redacted. `run_finalizing` is `503` on flow,
  graph and assistants routes alike, and `note_too_long` is `400`. The status and code come
  from the engine's typed error; afm keeps no table of its own.
- **Budget hold.** A manual `POST /api/stages/{id}/continue` of a stage a budget holds, and a
  `POST /api/run/graph/commit` refused by a budget hold, answer `409 budget_held` (before:
  `500 internal`). The message names the held scope and the reason, for example
  `budget hold on stage:build: limit_reached`; release the hold through the
  [budget API](budgets.md#http-api) instead.
- **Unknown stage.** The discussion (`GET` and `POST /api/stages/{id}/discussion`) and the
  helper tree (`GET /api/stages/{id}/assistants`) of a stage the run does not have answer
  `404 not_found` with the stage in the message (before: an empty discussion page or `500`).
- **Cursors.** A non-numeric `cursor` (Discussion, assistant events) is `400 invalid_cursor`,
  a non-numeric `after_seq` (side-agent state and stream) is `400 invalid_after_seq`; an
  empty value means `0`. A cursor past the last message returns an empty page.
- **Events.** `GET /api/events` answers `500` when the journal cannot be read (it no longer
  shows an empty feed), and events with the same time keep the journal order.
- **Files of a run.** The plan, verify report, raw helper answer, published images and phase
  logs are opened without following symbolic links (also inside the run directory) and only
  when they are regular files, so a FIFO or a device is `404` without waiting. `GET
  /api/stages/{id}/plan` answers `404 plan not found` (no path in the text) and `413 plan too
  large` above 4 MiB; the feed replay reads at most the last 64 MiB of a phase log. An image
  is served at the size checked when it was opened.
- **Collaboration off.** `GET /api/stages/{id}/assistants` and the helper routes
  `/api/assistants/{id}/{pause,continue,cancel,waive,events,activity,raw}` work even when
  collaboration is off; attaching a helper answers `404 feature_disabled`. Profiles
  and Discussion still answer `404`, and `capabilities.collaboration` stays `false`. The
  graph (add-stage) routes depend only on `add_stage.enabled`, not on collaboration.
- **Removed routes.** `GET /api/stages/{id}/proposals`, `POST /api/proposals/{id}/accept|dismiss`
  and `POST /api/side-agent/drafts/confirm` no longer exist (`404`): an agent's proposal
  or draft of an action cannot be accepted or applied over HTTP.

## Security

Natively the API listens on `127.0.0.1` only. In Docker it listens on `:<port>`
inside the container, and the port is published only on the host loopback. A request that is not `GET`,
`HEAD` or `OPTIONS`, and every WebSocket upgrade on `/ws`, is refused with `403`
`{"error":"forbidden_origin"}` when it carries an `Origin` that does not match its `Host`
(`null`, `file://` and another port included); a request without `Origin` (a script, the SDK
or an agent) passes this check. A request body is limited to 1 MiB (`413` `body_too_large`;
attachment uploads keep their own 10 MiB limit), and a WebSocket frame sent by a client to 4 KiB.
Owner and agent routes require a bearer token. Remote access is not
supported; use an SSH tunnel. See [Dashboard](dashboard.md#assistant-a-free-form-chat-alongside-the-run).

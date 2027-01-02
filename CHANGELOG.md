# Changelog

All notable changes to afm are documented here; newest releases are at the top,
older ones further down. Dates follow the commits that shipped each change.

## 2027-01-02

### Fix:

- Keep an opened series of tool calls open and your place in the Feed when you return to the tab. Every agent action and script line now has an id that is the same live and in the event history, so the Feed recognizes a row instead of comparing texts: repeated identical commands are always shown, each of them once. All actions of one agent message are now in the history; before, only the first one was.
- Make the dashboard Feed catch up right after a laptop sleeps or you return to the tab. Missed events are now read as soon as the tab is visible or the network is back, and a connection that has been silent for 45 seconds (the server sends a heartbeat every 30) is replaced at once instead of after a couple of minutes. See [Feed after sleep or a hidden tab](docs/dashboard.md#feed-after-sleep-or-a-hidden-tab).
- Stop long commands from showing twice in the Feed and repeated identical commands from disappearing. The event history now gives an agent action the same text as the live event, limited by `executor.truncate_output`, and merging the history no longer reorders or drops rows.
- Make `afm run` in dashboard mode stop 5 seconds after the final result whether or not a tab is open, instead of waiting up to 2 more minutes for open tabs. The terminal line says so, and Ctrl+C stops at once. See [After the run ends](docs/dashboard.md#after-the-run-ends).
- Tell the agent when afm, not the user, answered its question. A stage that is not interactive gets its answers from afm, but the agent saw them like any other answer and could write "the user chose…" in its summary. Such an answer now carries `"auto_answered": true`, and the dialog rules explain it. Your own answers look as before. See [Non-interactive stages that ask questions](docs/interactive-stages.md#non-interactive-stages-that-ask-questions).

## 2026-12-31

### Improvement:

- Show in `afm report` how the checks of each stage ended: the outcome, how many rounds verify took, how many returned the work to the author, and the reviewer's objection when a stage was accepted without the reviewer's agreement (`review_patience`). In JSON it is `stages[].verify`. See [Verification](docs/accounting.md#verification).

### Fix:

- Fill in the flow name in `afm report`: it was empty for every run.

## 2026-12-25

### Improvement:

- Add **Limit reset, continue** for a stage that waits for a provider's usage limit or was paused because of it. Press it when you have reset the limit yourself: every stage, verify step and helper that waits for that provider goes on at once, without Pause and Continue on each one. If the provider still refuses, the wait starts again; what you paused stays paused. The button is in the stage header, the plan panel, a waiting helper and the Telegram bot; the API is `POST /api/usage-limit/reset`, the SDK method `Run.ResetLimit`. See [Usage-limit waits](docs/dashboard.md#usage-limit-waits).
- Count usage limits by credentials, not by agent type. A `docker.agents` recipe with its own `auth.from` is a separate account now, shown as `claude/secrets/balian-key` (type and the variable, or the file with its directory), so a spent Claude subscription no longer holds agents that use another key.
- Add `docker.run_args` to `config.yaml`: your own `docker run` flags for the container afm starts, such as `--memory=8g`, `--network=my-net` or `--publish=127.0.0.1:3000:3000`. Each item is `--flag` or `--flag=value`; the flags afm sets itself (`--user`, `--entrypoint` and others) are rejected, and a flow or a package cannot set any. See [Your own docker run flags](docs/docker.md#your-own-docker-run-flags).
- Tell an agent verify step where the files of the stage are. Its prompt names the absolute stage directory and says that `$AFM_STAGE_DIR` in the prompts means it, so a verify prompt can refer to files like `$AFM_STAGE_DIR/brief.md`; before, the verifier had to look for them itself. See [Verify](docs/verify.md).
- Give the path of a dependency's plan instead of its text. The prompt of a stage names each stage of `depends_on` with the absolute path of its `plan.md` and says that it is another stage's plan, to open only when the work needs it; before, the whole text was in the prompt. An autonomous dependency still gives the text of its `execution_summary.md`. An agent without tools (type `openai`) cannot open the file: use `openai-agent`, or pass the content as an artifact. See [Passing context between stages](docs/artifacts.md).
- Read a required skill of `skills_dir` by its path at once. The agent no longer tries the native skill mechanism of its CLI first, which does not know the library; when both have a skill of the same name, the library now wins. See [Agent skills](docs/flow-reference.md#agent-skills).
- Make the [Telegram bot](docs/telegram-bot.md) friendlier. It finds running dashboards by itself and pins a card with the stages of the selected run that updates in place. `/` shows a menu of commands, a reaction on your message shows its delivery, and a Telegram reply answers the question, agent or plan it replies to. Answer buttons carry the text of the option and leave the outcome after a press, agents' Markdown is formatted, and a long plan comes as a file. The bot now also reports plans waiting for approval, failed stages and the end of a run.
- Fix the Telegram bot getting stuck on a button pressed too long ago or on a user who blocked it.
- Add planned stages: one stage of a flow writes a file with the stages to add, and afm adds them to the same run. A stage with `stages_from: <stage id>/<file>` is an insertion point; the stages come from the flow's `templates` (stages without `id` and `depends_on`, or stage packs with `use`/`with`), and the plan picks a template and gives each stage an `id`, a `task`, optionally a `name` and `depends_on` among the new stages. `max_stages` limits a point (20 by default). The plan is checked when its author reports it is done, with every mistake in one correction that spends `verify.max_failures`; the point checks it again and adds the whole group in one journal record, so a restart adds it once or not at all. Stages after the point wait for the whole group and get the results of its stages. Nothing in afm or the engine names a stage, a template or a role, and a flow without Git works the same way. See [Planned stages](docs/planned-stages.md) and the examples `examples/planned-research` and `examples/planned-code`.
- Add `templates_from`: a folder of stage packs, local or from Git, becomes a library of templates named after its subfolders, with `pick` to take only some. A template saved with the run is not changed by editing the flow or a pack, and afm warns about such changes when a run continues. See [Stage packs](docs/stage-packs.md#templates-from-stage-packs).
- Add `max_parallel_total`: a limit on the stages working at once in the whole run, whatever their command. Set it in `executor.max_parallel_total`, `AFM_MAX_PARALLEL_TOTAL`, the flow or `afm run --max-parallel-total`; a stage that waits for a person, a colleague or a usage limit gives its place to the next one. `AFM_MAX_PARALLEL` now works for `max_parallel` as well, and Docker passes both. See [Configuration](docs/config-reference.md#limiting-working-stages-max_parallel_total).
- Add `afm validate --stage-plan <file>`: check a stage plan against a flow without a run. `afm validate` also checks the templates like stages and warns about a template without a description.
- Show planned stages in the dashboard, API, MCP, SDK, `afm report` and `afm check`: an insertion point is hidden while it works normally and is not counted as a stage, and a point that failed or is paused is shown as an ordinary stage. The dashboard and `/api/status` give the reason a point failed and show its stages in its place without a page reload; `afm check` shows only the status of a failed point. The dashboard, API and MCP list the stages of a flow with an insertion point in the order of the run's registry; `afm check` still sorts them by id. `afm report` and `/api/budgets` leave out a finished point.
- Use the Docker image `akopichin/afm:4` by default instead of `:3`. A preview build still uses the image of its own version.
- Update the engine for these features (see its CHANGELOG): an earlier afm cannot open a run that holds a planned group.

### Fix:

- Keep the dashboard from failing on the preview of **+ Stage** before a stage that has no dependencies.

## 2026-12-24

### Improvement:

- Prepare the 3.x maintenance line. Stable 3.x releases from the `v3.x` branch update only the `afm@3` cask (command `afm-3`) and Docker `:3`; the `afm` cask, Docker `latest` and GitHub's Latest release now belong to 4.x. See [Releases](docs/releases.md).

## 2026-12-23

### Improvement:

- Add stage packs: describe a stage once (its agent, verify steps, scripts, skills and agent recipes in a folder with `stage.yaml`) and plug it into any flow with `use:` and `with:`. Fields written next to `use` replace the pack's fields as a whole, `${pack.dir}` points at the pack's read-only snapshot, and a pack from a local folder or a Git tag is recorded in the run, so an interrupted run continues on the version it started with and afm warns about pack changes in the console and the feed. Docker runs mount the snapshots and run the host's expansion; `afm validate --show-resolved` prints the expanded flow, the flow schema knows `use` and `with`, and `afm run` and `afm validate` warn when a value there looks like an access token. See [Stage packs](docs/stage-packs.md).
- Update the Docker image to Claude Code 2.1.357 for runs with Claude Opus 5.6.

## 2026-12-22

### Improvement:

- Bring back the classic look in the `goga` theme: compact 11px monospace text, the 60px header with the small Goga wordmark and logo, and the earlier sizes and spacing across the feed, stage list, plan, files, cost and analytics panels, over all of today's dashboard features. Other themes are unchanged. See [Dashboard → Themes](docs/dashboard.md#themes).

### Fix:

- Update the engine to v1.9.0. A run stop (`Ctrl+C`, cancel) no longer fails a stage during its verification: shell and agent verify steps end as interrupted ("Verify interrupted" in the feed), the stage keeps its status and the next `afm run` verifies again. See [Stopping afm run](docs/stage-lifecycle.md#stopping-afm-run).
- Answer `409 conflict` when an `approve` of a planning-only stage loses to a concurrent revise, instead of completing a stage that went back to planning.
- Keep the run from finishing while an after-hook, a reflection or a completion check that started during a budget pause is still running.
- Refuse an offline `afm approve` or `afm retry` of a stage already at the command's target with the same short conflict message as the live command, without the usage text.

## 2026-12-21

### Fix:

- Update the engine to v1.8.0. `Ctrl+C` or a run cancel no longer marks a stage `failed` when it interrupts its agent turn or retry backoff: the stage stays `running` or `retrying` and the next `afm run` continues it. See [Stopping afm run](docs/stage-lifecycle.md#stopping-afm-run).
- Answer `409 conflict` to a stage `approve`, `retry`, `pause` or `continue` that did not apply: repeated after the stage already reached the command's target status, or lost to a concurrent change. Both used to look like success (`200` with no effect) or `400`.
- Refuse a stage transition that arrives while the run is finalizing, also without `--exit-on-fail`; such a transition could be written to the event log after the run had finished.
- Start a helper once when it is requested before the run starts, and no longer lose a helper cancel that races a requeue or start.
- Remove consumed lifecycle-hook secrets (`AFM_HOOK_SECRET_*`) from afm's own environment in Docker, so the dashboard's git and other afm child processes do not inherit them.

### Improvement:

- Update the engine to v1.8.1 and `contracts` to v0.4.5: `docker.CreateWrappersWith` finds `claude`/`codex` with the caller's lookup, and `lifecyclehooks.DispatcherConfig` takes `BaseEnv` and `LookPath`, so the engine builds hook environments and Docker wrappers from the run's environment with the contracts' code instead of its own copies. Calls without the new parameters behave as before.

## 2026-12-17

### Improvement:

- Update the engine to v1.7.0: its stage scheduler is restructured internally without any change of behaviour.

### Fix:

- Update the engine to v1.6.0. A restart no longer starts a helper twice: recovery after a restart returns to the queue only the helper turns the previous process left running, not one the new process has just started. Adding a stage (preview and commit) during shutdown is now refused with `503` instead of running against a stopping run, and shutdown waits for an add that is already in progress. The `git` call that verify's stalemate check makes now gets the same filtered environment as agents, so transport secrets and mesh tokens no longer reach it.

## 2026-12-16

### Fix:

- Update the engine to v1.5.0. Child processes of JSON queries (verify verdicts, helper questions) now get the same filtered environment as agent turns and shell verify, so transport secrets and mesh tokens no longer reach them. An offline `afm approve` or `afm retry` records only its own transition and leaves the rest to the next start, as the live command does; an offline retry starts a new helper generation only after a required helper failed.

## 2026-12-14

### Improvement:

- Make `afm serve` ask runs side by side, at most 8 at a time, in `afm_runs_list` and in the registry listing, keeping the order of the rows: a hung run now costs one check of one record per queue of 8 runs, in each phase of the call, instead of one per run. `afm_run_report` asks only the processes that can serve the requested `run_id`, and answers `no such run` without any probe for a `run_id` that cannot be a run directory name. See [Serve](docs/serve.md#how-the-host-finds-runs).
- Make `afm serve` forget finished launches: it removes the receipt and the log in `~/.afm/serve` of a launch that is `exited` or `failed`, whose process exit the host itself saw, whose process ID is known, and which ended more than 7 days ago, at startup and every 30 seconds, with or without `retention.release_after`. `lost` and `uncertain` launches, launches without a process ID and Docker runs whose container still answers are kept, and a pass removes nothing when a receipt or the run registry cannot be read. A `request_id` stays taken while its receipt exists, so it can start a new launch only after the receipt was removed, no earlier than 7 days after the launch ended (never automatically for launches that are kept). Every acceptance of a `request_id` now has its own `instance_id`. Leftover `*.tmp-*` files are now removed from every directory of `~/.afm/serve`, not only `launches/`. See [Serve](docs/serve.md#lifetime).
- Draft the flow in `afm init` in a temporary file until it validates: an invalid flow, or input that ends while you repair it, no longer touches a flow that is already in `.afm/flows/`; the draft reaches the flow path once it validates, or when you choose Exit, which saves it as it is and can replace an existing flow with an invalid draft. A failed write of a validated draft returns to the "What next?" menu; Exit makes one last attempt and ends the command with an error if it fails. See [Getting started](docs/getting-started.md#1-create-a-flow).
- Run `make lint` on the `contracts` module as well, and `make lint-ci` additionally runs `GOOS=windows go vet` for both modules, so a test that builds only on Unix is caught in CI. The tests of nine packages (`contracts/{adapters,docker,browser,agentcomm,assistants,budget,config}`, `pkg/runregistry`, `pkg/schemacheck`) now run in an isolated home, user cache (`XDG_CACHE_HOME`) and temporary directory. See [Contributing](CONTRIBUTING.md#build-and-test).
- Start Docker runs with `docker run --stop-timeout=120` (new `ReExecConfig.StopTimeout` in `contracts/docker` v0.4.4), so a plain `docker stop` waits for afm's stop of up to 110 seconds instead of killing the container after 10. A container started by an earlier afm still needs `docker stop -t 120 <container>`. See [Core mode](docs/core-mode.md#lifetime) and [Docker](docs/docker.md#mcp-in-docker).

### Fix:

- Stop `afm init` from writing `.afm/flows/.yaml` when stdin closes in the middle of the wizard: it now ends with `input ended before the wizard finished` and writes nothing, and an empty flow name is asked for again.
- Treat a stop signal (`Ctrl+C`, `SIGTERM`) that arrives before the Docker container starts as an ordinary stop of the preparation: exit code `130`, `afm: interrupted before the run started`, and the task file, the managed browser and the run registry record are removed. It used to kill afm without cleanup while it probed the browser image (up to 5 minutes) or retried `docker run`; the short credential check, skill mounts and creation of the managed browser finish first, then afm stops. A signal after the container started is still forwarded to it once. See [Docker](docs/docker.md#mcp-in-docker) and [Stopping afm run](docs/stage-lifecycle.md#stopping-afm-run).
- End the wait for `--task @file` on a stop signal, as `--task @-` already did: a named pipe nobody writes to no longer hangs the command.
- Keep MCP sessions of `afm serve` alive: the host pings the sessions of its clients and its own sessions to the runs every 5 minutes (the same interval as the stdio bridge), so a client that listens on a notification stream, and a subscription that only listens, no longer lose the session after 30 idle minutes. Stopping the host does not wait for an unanswered ping. See [Serve](docs/serve.md#mcp-keep-alive) and [MCP](docs/mcp.md#limits-of-this-stage).
- Correct the stop period in the docs: `docker stop -t 60` (Core mode) and plain `docker stop` (Serve, Docker) are shorter than the up to 110 seconds afm needs to stop.

## 2026-12-11

### Improvement:

- Export `AttributionOf` from `contracts/accounting`: the record's place in the ledger (run overhead first, then its stage, otherwise unknown). `afm report` takes it from there instead of keeping a copy of the rule; its output is unchanged. Needs contracts v0.4.3.
- Move the tests of engine behavior to afm-engine, next to the code they check: the `afm agent` commands (messages, waits, helpers, loops, board and tasks), collaboration settings and the helper and team checks before a run, the board in assistants mode, the Assistant on the agent mesh, and the HTTP contract of stage and dialog commands with the dialog answer feed. The HTTP tests run there against afm's server in a workspace with afm (build tag `afmintegration`). afm keeps the tests of its own code, and `cmd/afm` now calls the engine's `host` package directly instead of through local aliases. The `afm` binary is unchanged.

## 2026-12-10

### Improvement:

- Let the engine derive the loops that `assistants[].loop` declares from the flow, so `afm run` no longer converts and checks them itself. A loop declared wrongly still stops `afm run` before any stage starts, with the same message.
- Count the grace period of `afm serve` cancel from the engine's exported stop periods instead of a copy of one of them. It was 95 seconds and is now 110: the stop also waits up to 10 seconds for the workflow's agents and up to 5 more for an interrupted Assistant turn, which the old sum left out.
- Make `Config.RedactSecrets` of `pkg/server` required: `server.New` panics without it instead of redacting only the secrets in afm's own environment, which missed `secrets.env` values and live mesh tokens in logged errors. `afm run` has always passed the run's redactor.

- Build the analytics meta of `afm report` and of the MCP gateway's run report from the engine's offline read, the function a live run's reading is built on, instead of a copy of its rules. For a run the copy read correctly the report is unchanged. The differences follow the live reading: a run whose journal records no stage order lists its stages in the analytics catalog (the copy listed none), in the order of its flow when it is a pipeline run, since the flow is read from the snapshot its binding names; and the titles of stage helpers and run agents are masked with the environment and the secrets.env, configuration and hooks of the run's own project, including the hooks of the stored stage definitions, of a pipeline's flow and the recipes of its package and options file, and the secret references of a plain flow's hooks, which `afm run` now records in the run directory as `hook-secret-refs.json` (references only, never values; a run from before that file masks without them). The stage lists of one report come from one journal read, repeated when a running run appended in between. Needs afm-engine v1.4.1. The offline masking is best effort: a relative `file:` hook reference read from another working directory, a run without `hook-secret-refs.json` and a pipeline options file changed after the start can leave a secret in a title (`afm report` did not mask titles before). See [Cost accounting](docs/accounting.md#afm-report).
- Keep printing the report when the engine cannot read the analytics meta (a corrupt `graph_registry.json`, a journal that grew during every read, a directory renamed to anything but a run ID): the analytics catalog has no stages and no agents, even ones the job and usage records name, and the report carries an `analytics_meta_unavailable` diagnostic. Two limits of the engine's read remain: the meta of a directory not named like a run ID is not available, and a run of a plain flow file that recorded neither a stage registry nor a stage order lists its stages alphabetically, as its flow is not stored.
- Remove runs of `keep_runs` with the engine's `RemoveRunStorage`, which also removes the Assistant conversation, instead of deleting the directories itself. A run another process still holds is kept, and the cleanup warning names it; a run the cleanup selected whose removal failed after its directory was moved is removed again by the next cleanup while its directory is absent, and only such a run. Needs afm-engine v1.4.1.
- Take the reason of a stage whose retries ran out from the engine's exported constant instead of a copy of the string. The dashboard's feed entry for it now reads "no retries left".

## 2026-12-09

### Improvement:

- Name the run in the `run <id> is active` refusal of `afm approve`, `retry` and `revise`, and, when `--run-id` was not given, print the command that changes a stopped run instead (`afm approve --run-id='<run-id>' <stage>`, with the same afm directory and quoting as the other printed commands). Continuing a `--pipeline` run now takes the run to reopen from the engine and checks that no other afm process holds it by reading the lock, not by taking it. Needs afm-engine v1.4.1. See [Getting started](docs/getting-started.md#which-run-a-cli-command-changes).

### Fix:

- Answer a manual **Continue** of a stage that a budget holds with `409 budget_held` instead of `500 internal`, and give MCP `afm_stage_continue` the same code; a graph commit refused by a budget hold answers the same `409`. The message names the held scope and the reason. The discussion and the helper tree of a stage the run does not have answer `404 not_found` instead of an empty discussion page or `500`. The status and code of every engine refusal now come from the engine's typed error; the other answers are unchanged. Needs afm-engine v1.4.1. See [Core mode](docs/core-mode.md#errors-and-limits-of-the-http-api), [Budgets](docs/budgets.md#http-api) and [MCP](docs/mcp.md#errors).
- Pin contracts v0.4.2, which turns on the fixes that waited for it: the question scan skips a FIFO, a symbolic link, a hard-linked or an oversized question file instead of hanging `GET /dialog` and MCP status; `loop` bodies accept stage IDs with a dot; YAML aliases work in `verify:`; and the memory commit runs git without `GIT_*` variables and transport secrets. See [Interactive stages](docs/interactive-stages.md), [Loops](docs/loops.md), [Verify](docs/verify.md) and [Agent memory](docs/agent-memory.md).

## 2026-12-08

### Improvement:

- Treat `SIGTERM` like `Ctrl+C`: `afm run` drains the run, stops the server, closes the run and exits with code `130`, so `docker stop`, supervisors and CI cancellation no longer kill the run without cleanup. A signal that arrives while afm prepares the run (loading `--task`, preparing a `--pipeline` package, creating the worktree) ends the command with `130` before any run starts. After `Ctrl+C` the first drain wait no longer runs: there is one wait of 30 seconds, not two. See [Stopping afm run](docs/stage-lifecycle.md#stopping-afm-run) and [Core mode](docs/core-mode.md#lifetime).
- Bound the stop of the HTTP server to 15 seconds after a drain that finished: a client stuck in the middle of a request can no longer keep `afm run` alive. The remaining connections are dropped, afm says so and exits with a non-zero code.
- Refuse a foreign `Origin` on every mutating request and on the `/ws` WebSocket, not only on some routes; requests without `Origin` (scripts, the SDK, agents) pass. Limit request bodies to 1 MiB (attachment uploads keep 10 MiB) and client WebSocket frames to 4 KiB. See [Core mode](docs/core-mode.md#security).
- Answer every failed stage-command, flow, graph, assistants and mesh request with JSON `{"error"[, "message"]}`; an unexpected error shows a generic message and logs its text with secrets redacted. See [Core mode](docs/core-mode.md#errors-and-limits-of-the-http-api).
- Make the dashboard approve exactly the plan revision it shows (`capabilities.conditional_approval`); if the plan changed, it reloads the plan instead of approving. **Approve** stays disabled until the plan is loaded, with a **Reload plan** button. See [Dashboard](docs/dashboard.md#inline-plan-comments).
- Show one `budget_hold` action per budget scope that caused the hold in the MCP `afm_run_status`, and report a stage paused by a budget with the hold's reason and scope instead of a manual pause with `continue`. See [MCP](docs/mcp.md#tools).
- Keep the `afm mcp serve` session alive with a ping every 5 minutes, so an idle bridge no longer loses its session to the 30-minute idle limit. See [MCP](docs/mcp.md#stdio-bridge-afm-mcp-serve).
- Give `afm serve` cancel a grace period of 95 seconds, the longest stop `afm run` allows itself, before it kills a native run, and refuse to cancel or release a Docker run whose container outlived its afm process (`orphaned_container`). See [Serve](docs/serve.md#cancel-and-release).
- Make `afm check` and `afm report` take the run with the latest start time, ignore directories without `events.jsonl` or `state.json`, cut LAST ACTION by characters, and warn when `config.yaml` cannot be read. `keep_runs` now also removes the run's `.afm/side-agent` directory. See [Cost accounting](docs/accounting.md#afm-report).
- Allow YAML aliases in `verify:` (needs a published contracts release; see [Verify](docs/verify.md)).
- Remove the HTTP routes for accepting agent proposals and for confirming side-agent action drafts: nothing in the dashboard or the SDK used them. They now answer `404`.

### Fix:

- Make `afm serve` pick the live process of a run when a dead registry record names the same run, remove records of processes that are gone when it lists runs, ignore hung unrelated processes when it resolves a run, read the outcome of an ended launch from its saved receipt, and clean up temporary receipt files left by an interrupted write. See [Serve](docs/serve.md#how-the-host-finds-runs).
- Keep the owner token and the `--listen-any-port` socket for the whole `afm run` process: in a second `repeat` cycle the owner routes answered `404` and the port was released between cycles.
- Stop `afm mcp serve` from hanging when several forwards fail at once, from rejecting a client call that reuses the id of its own ping, and from hiding a budget or approval read that failed while the run drains (it answers `mcp_closed`).
- Read the files of a run (plan, verify report, raw helper answer, images, phase logs) only as regular files without following symbolic links, so a FIFO no longer hangs a request; serve an image at the size that was checked; and fix the same reads on Windows. A numeric cursor past the last message no longer crashes the Discussion route, and a non-numeric `cursor` or `after_seq` is `400`. `GET /api/events` reports a journal read failure instead of an empty feed.
- Hide `.git` and `.afm` in the file browser in any letter case.
- Keep the helper routes (`/api/assistants/...`) working when collaboration is off, as the engine already allows.
- Stop the question scan from reading a FIFO, a symbolic link, a hard-linked or an oversized question file, and accept stage IDs with a dot in `loop` bodies (needs a published contracts release). The memory commit preflight no longer sees `GIT_*` variables or transport secrets, and neither does the commit itself once the pinned contracts version includes the same fix.
- Fail with `cannot be continued` instead of silently starting a new run when a pipeline run that finished without stages has no snapshot. Fix `afm init` overwriting a flow edited by hand, `afm approve`, `afm retry` and `afm revise` printing a usage dump for ordinary refusals, `afm memory rebuild` in Docker choosing another run than the host did, running `afm run` in Docker from a subdirectory with a relative flow path, and the Docker browser check waiting without a limit.
- Make the budget "Save to flow.yaml" check refuse a second YAML document, `...` and an indented root in advance, the way the save itself does.

## 2026-12-06

### Improvement:

- Add `--run-id` to `afm approve`, `afm retry` and `afm revise`: the command changes only the run whose directory in `.afm/runs` you name, including an older run of the same flow. See [Getting started](docs/getting-started.md#which-run-a-cli-command-changes).

### Fix:

- `afm run` no longer waits forever for work that outlives the run, and no longer exits 0 when the run did not finish its work. It keeps the dashboard and API up while the run drains: up to 5 minutes when nobody asked it to stop (the Assistant works through its accepted queue within that time), up to 30 seconds after `Ctrl+C`. Work still running then is named and given one more wait of the same length; if it is still running when that wait ends, afm stops the server at once and drops its open connections, dashboard WebSockets included, names what did not finish and exits with code 1, unless the run already set its own exit code (an interrupt between repeat cycles still exits 130); no further repeat cycle starts and `keep_runs` removes no run. See [Stage lifecycle](docs/stage-lifecycle.md#stopping-afm-run).
- `afm approve`, `afm retry` and `afm revise` given only a stage ID no longer change a run of another flow or `--worktree` name, or an older run when the newest one cannot be read. When runs of several run names hold the stage, the newest two runs that hold it started in the same second, or a run that may hold it cannot be read, the command changes nothing and prints why and how to repeat it with `--run-id`, with a ready command for each run when several runs hold the stage; the command names the afm directory with `--dir` when `--dir` or `AFM_DIR` gave it. `--feedback` and feedback on stdin work as before. See [Getting started](docs/getting-started.md#which-run-a-cli-command-changes).

## 2026-11-29

### Fix:

- Take each stage's name and declared artifacts in the MCP `afm_run_status` response from one stage-configuration read, so a response no longer mixes two registry revisions. See [MCP](docs/mcp.md#tools).

## 2026-11-27

### Improvement:

- Report run outcomes and host cancellation requests in `afm_runs_list`. Desktop shows when a process exited before its workflow completed. See [Serve](docs/serve.md#tools).

## 2026-11-26

### Improvement:

- Keep downstream stages pending when a dependency fails. Retry the failed stage to unblock them automatically. Concurrent pre-note edits now save complete notes. See [Stage lifecycle](docs/stage-lifecycle.md#waiting-for-a-failed-dependency).

- Add a **View in Feed** button to the **Stage failed** banner in the dashboard; it opens the Feed of the failed stage (see the Failed view in [docs/dashboard.md](docs/dashboard.md)).
- Update the Docker image to Claude Code 2.1.326 and Codex CLI 0.172.0 for runs with Claude Fable 5.2 and GPT-6.2 models.

## 2026-11-24

### Improvement:

- Keep the dashboard focus mode on until you click **Exit focus** or press **F** or **Escape**, including after you answer a question or approve a plan. See [Feed focus](docs/dashboard.md#feed-focus).

## 2026-11-21

### Improvement:

- Add `stage_context` to helper profiles to pass a helper only chosen stage inputs instead of the stage plan and all inputs, with afm-engine v1.2.4 and contracts v0.4.1. See [Stage context](docs/collaboration.md#stage-context).
- Verify and run the archived Intel macOS AFM executable before publishing a CLI release.
- Add repeating Assistant tasks with model selection, result history, and Telegram delivery to AFM Desktop.
- Show message times and run tab status dots in AFM Desktop.
- Queue follow-ups and paste image attachments in the AFM Desktop Assistant.
- Show a report in finished AFM Desktop run tabs. The host report accepts an instance ID to select the exact run.
- Use Command on macOS or Ctrl on Linux for Desktop Home, notification navigation,
  the quick model chooser, and numbered run tabs. Open the project picker with Shift+K and the same modifier.
- Add Costs to AFM Desktop: spend and time across observed runs, 24h and 7d ranges, an As of slider, Compare runs, Hide prices and Home tile charts. See [Desktop changelog](desktop/CHANGELOG.md).

### Fix:

- Preserve interrupted Desktop watch summaries, link their events to the exact run, and avoid late banners for already-open questions.
- Open AFM Desktop chat at the newest message and keep tab shortcuts working across finished runs.

## 2026-11-20

### Improvement:

- Publish AFM Desktop for macOS and Linux (Apple Silicon/arm64 and x64) from separate `ds-vMAJOR.MINOR.PATCH` tags. Each release includes the bundled AFM executable and SHA-256 checksums. See `docs/releases.md`.
- Show the running AFM Desktop version next to Settings.
- Continue an interrupted Desktop run in its existing worktree from the run tab.
- Add Desktop system notifications and deletion of stopped runs. See [Desktop changelog](desktop/CHANGELOG.md).

### Fix:

- Let users remove recent projects from Home and choose an assistant model from the provider list or enter a custom ID.
- Discover individual packages when a Desktop Library Git source contains multiple pipelines.

## 2026-11-19

### Improvement:

- Add `afm run --no-worktree` and `no_worktree` in `afm_run_start`: run in the project checkout even when the flow or config enables worktrees. `afm_runs_list` rows now carry the run's `pid`.
- AFM Desktop (first macOS prototype, `desktop/`): projects and runs through `afm serve`, an app-wide assistant over Claude Code/Codex and an embedded stage browser. Not part of the CLI release.
- Add `AFM_CHROME_EXECUTABLE`, an opt-in override of the managed browser's Chrome executable, so a host application such as AFM Desktop can provide the stage browser. Without it nothing changes. See `docs/browser.md`.
- Add the helper trigger `pre_completion`: helpers review the stage agent's result before verify. The stage waits in the new status `awaiting_pre_completion`; a required helper that asks for changes sends the work back to the agent, limited by the new stage field `pre_completion.max_failures` (default 1). Update afm-engine to v1.2.3 and contracts to v0.4.0. See `docs/collaboration.md`.
- Show the review round in `/api/status` stage views, the MCP `afm_run_status` summary (`pre_completion`, `pre_completion_blocked`, a pending `assistants_blocked` action with reason `pre_completion`), `afm check` and the Go SDK (`StageAwaitingPreCompletion`). The dashboard labels the status, shows the corrections used and treats only a round that needs a decision as attention. The Attach helper dialog offers **Pre-completion review**.

## 2026-11-17

### Improvement:

- Add `afm serve`: a persistent loopback host that serves MCP for every afm run on the machine. It lists runs, starts new ones from the projects and pipelines in `~/.afm/serve.yaml` (`afm_run_start`, idempotent by `request_id`, limits `max_running` and `max_starting`), attaches runs started elsewhere, cancels or releases the ones it started, and forwards the tools of each run by `run_id`. Stopping the host leaves runs running; a restarted host finds them again. See `docs/serve.md`.
- Register every `afm run` with an API in `~/.afm/active-runs/` so that hosts can discover it; the record has no secrets and is removed on exit. Runtime now reports an `instance_id`.
- Add `afm run --task <text|@file|@-|URL>`: an initial task appended to the flow prompt, kept in the run directory for resume and repeat cycles. Inline text is visible in the `afm run` argv (use `@file` or `@-` to avoid it); it is never passed in `docker run` arguments, and the SDK and `afm serve` pass it by stdin or a file. Go SDK gets `Client.StartWithOptions` with `StartOptions.Task` and `Run.InstanceID`.
- Extend `afm mcp serve --connect` to connect to an `afm serve` host as well as a single run.
- **Breaking:** `/mcp` is now served by default whenever the run has an HTTP API, with every permission group. Earlier, `/mcp` needed `--mcp` and was read-only without `--mcp-allow`. Use `--mcp-allow read` for the old behavior or `--mcp-off` to disable it. See `docs/mcp.md`.

### Fix:

- Show yellow Codex subscription-quota warnings in the dashboard when a reported
  window is at least 90% used. The adapter checks account quota before and after
  each turn; unavailable quota information does not interrupt the agent.

## 2026-11-16

### Improvement:

- Show declared stage helpers in the dashboard before a stage starts: a hub in the stage rail opens an orbit of helper circles with name and trigger tooltips. `GET /api/status` stage views gain `declared_assistants` when collaboration is enabled. See `docs/dashboard.md`.

- Upgrade afm-engine to v1.2.1: increase the fixed helper prompt limit from
  200 KiB to 2 MiB, allowing larger inline stage inputs.

- Add MCP for AI clients: `afm run --mcp` serves read-only tools and resources on `/mcp` of the HTTP API (core and dashboard), and `--mcp-allow=reply,stages,approve,budget` enables changes group by group. Plan approval is strict: the client approves the exact revision it read, otherwise `approval_stale`. `afm mcp serve --connect <url>` bridges stdio clients to a running run. See `docs/mcp.md`.
- Add `GET`/`POST /api/stages/{id}/approval` and Go SDK `ApprovalSnapshot` and `ApproveExpected` to approve only a plan the caller has read. Uses afm-engine v1.2.0.

## 2026-11-15

### Improvement:

- Extend `afm report`: `--format json` (`schema_version: 1`) next to the markdown default, `--stage <id>` to limit it to one stage, the complete list of agent jobs, and figures equal to the dashboard Cost tab. With accounting display off it now prints the time-only report instead of nothing. Exit code 3 also covers an unusable agent-jobs journal. See `docs/accounting.md`.
- Publish contracts v0.3.0 with additive conditional-approval request, snapshot and result types. Atomic enforcement and MCP integration require a subsequent engine and AFM implementation.
- Reorganize the README around reusable pipeline packages, real-run evidence, cost exploration and budget controls. Add a synthetic playground with development, review and refactor scenarios.
- Add visual playground reports and a captioned video tour covering cost charts, budget controls and run recovery, with scripts to reproduce the recording, a playground walkthrough and a new documentation navigation entry.

### Fix:

- Publish pipeline snapshots on macOS before locking their root directory, preserving read-only permissions on the completed snapshot.
- Use an admissible read-only adapter in the pipeline team resume regression test so it also exercises saved profiles on Linux hosts.

## 2026-11-14

### Fix:

- Pin afm-engine v1.1.2 so release checks use published example dependencies and exercise the budget task-debt scenario with an admissible read-only adapter on Linux and macOS.

### Improvement:

- Run reusable pipeline packages without installing them: `afm run --pipeline <source> [--pipeline-options <file>]` takes a local folder or Git source (`<repo>[//<subdir>][@<ref>]`), pins it to an immutable snapshot and assembles agent recipes and helper profiles in memory, leaving `.afm/config.yaml` unchanged. `afm pipelines inspect` shows roles, effective models and missing requirements without starting an agent. The same command continues an interrupted run on its recorded snapshot, and the options file can be edited between Ctrl+C and the next start. See `docs/pipelines.md`.
- Spending budgets: declare `budget` (`tokens`, `money`, `stop_policy` of `hard`, `medium` or `info`) on the flow, a stage, a declared helper, a team member or a helper profile. The dashboard warns at 80% and at the limit in the stage feed, shows a `Budget N%` badge, a **Stopped by budget** banner, a header **Budget** tile and **Cost → Budgets**, and a budget window with **Save** and **Save and continue**; a custom limit can also be saved to `flow.yaml`. Money limits need explicit rates; `afm validate` checks them. `afm check` and `afm report` print a Budgets section, `afm run` without a dashboard exits with code 75 when a limit holds the run and stops `repeat`, and the HTTP API serves `/api/budgets`. Uses afm-engine v1.1.0 and contracts v0.2.0. See `docs/budgets.md`.

## 2026-11-11

### Improvement:

- Any pending agent question now accepts a free-text answer in the dashboard and the Telegram bot, and inline line feedback in the dashboard, including saved questions with `allow_custom: false` and questions with listed options. `from_options` still marks a clicked option, and feedback is not a plan approval. Uses afm-engine v1.0.2.
- Declared stage helpers can carry a `loop` (`every`, `prompt`) that prompts the helper at a fixed interval while its stage is open. It requires `trigger: on_message`, is validated before the run starts and appears in the stage Feed and `/loop list`. Uses afm-engine v1.0.3.

### Fix:

- Keep long stage feeds filled to the latest row after buffered output replaces older history, including when returning from a background tab. Preserve the reading position when older rows expire.
- Respect a question's explicit `allow_custom: false` for inline feedback as well
  as free-text answers, avoiding an HTTP 400 from **Send feedback**. Keep existing
  comment drafts available to copy and the listed answer options usable.

## 2026-11-10

### Improvement:

- The Feed and the Team **Activity** tab are virtualized: only rows near the viewport are rendered, the whole client-side history scrolls continuously and **Show earlier** is gone from the Feed. Browser find (Ctrl/Cmd+F) and text selection reach only the rendered rows.
- Tool-call series, verify reports and **Raw** bodies keep their open state when you scroll away and back; clicking a quote outside the loaded history shows a notice instead of loading more rows.
- The `scripts/dashboard-load/` fixture covers the virtualized lists: tool series, conversations, JSON result, delayed image, long history, a verify report and a controllable helper.

### Fix:

- Preserve Claude streaming and permission flags when `client.extra_args` adds
  options such as `--model`, including non-interactive stages and the Assistant.
  Keep repeated argument values and options intact, including
  `--model sonnet --fallback-model sonnet`.

## 2026-11-09

### Improvement:

- Cost tab shows how much of each stage's time was idle, for example `42m 31s (28m 35s idle)`: approval/reply waits plus pauses. The time itself still includes it, and a tooltip explains the note.
- Dashboard stays responsive and keeps a flat memory profile on long runs: live events are applied in batches, the Feed shows the latest 150 rows with **Show earlier**, tool-call series render their calls only when expanded, and the Team Activity tab renders only while selected.
- Add the `scripts/dashboard-load/` fixture (fake agent, no LLM) to measure dashboard memory and render cost on tens of thousands of events.

### Fix:

- Keep custom answers enabled when a dialog history question omits `allow_custom`
  or sets it to `null`. An explicit `false` still restricts answers to the options.
- **Jump to latest** counts events arriving below your reading position even when the stage's event list is capped.

## 2026-11-07

### Improvement:

- Embed the private, independently versioned AFM Engine module while retaining one AFM executable and the dashboard/core SDK contracts.
- Preserve the 2.x maintenance line with independent build, CI, Homebrew, and Docker channels.
- Separate public contracts/UI/SDK checks from trusted full-product builds and record exact dependency revisions in release manifests.
- Dashboard checkboxes (composer options, file picker, dialogs) follow the active theme in dark and light mode instead of the browser's native look.
- Pin AFM Engine v1.0.0 and keep its internal tests in Engine CI while validating the AFM integration in product builds.

### Fix:

- Shell verification stops promptly on pause or cancellation even when a descendant keeps its output pipe open.

### Improvement: SDK core mode

The Go SDK can start the API-only core: set `Config.Mode` to `ModeCore`, then use
`Run.WaitResult` for the workflow's final status and `Run.Shutdown` to stop the
process the client started. Without `Mode` the SDK behaves as before. See the
[SDK guide](docs/sdk.md#core-mode) and the [SDK release notes](sdk/release-notes.md).

### Fix: `ready` of a resumed run

`GET /api/runtime` reports `ready: true` only after the workflow of the current
process has started. Before, a resumed run could answer `ready: true` while the
status still showed the result of the previous process.

### Improvement: `afm run --mode core`

`afm run --mode core --port <port>` runs the engine and the HTTP API without the
Web UI and without opening a browser tab. `GET /api/runtime` reports the mode and
readiness. Core keeps the API up after the result until interrupted (Ctrl+C, exit
code 0). The default `--mode dashboard` is unchanged. See [Core mode](docs/core-mode.md).

## 2026-11-05

### Improvement: message queue in the Assistant

You can keep sending messages while the Assistant is replying. They wait in a
durable server-side queue (**Queued (N)**), can be deleted with **Remove from
queue**, and survive closing the window, reloading and restarting afm. Waiting
messages with the same context are merged into the next turn; file comments sent
while the Assistant is busy are queued too, and Agent Mesh messages are never
merged. See [Dashboard](docs/dashboard.md#assistant-a-free-form-chat-alongside-the-run).

### Fix: human questions use the stage dialog in assistants mode

Interactive stage agents in `collaboration.mode: assistants` now receive an explicit
prompt rule to ask human questions through `afm stage ask` and `afm stage wait-answer`,
instead of substituting mesh messages and waiting for an `@mention` to continue.
See [Interactive stages](docs/interactive-stages.md).

### Improvement: visible helper work in the dashboard

A selected helper now shows its messages and tool calls as they happen: a
message is one row updated in place, a tool call is one row that goes from
**Started** to **Finished** or **Failed**, and the final answer appears as
**Answer submitted — see the result**. A `codex` helper keeps its idle timer
alive on real Codex events. The AI-verify step no longer streams the verifier's
own messages and tool calls to the stage Feed; they stay in the step's
`agent.log`. Custom wrappers keep working and can opt in to the
[stream extension](docs/internals/prompts.md#8-helper-stream-extension). See
[Selected helper activity](docs/collaboration.md#selected-helper-activity).

### Improvement: Stage note folds into a one-line row

Once a stage starts, its Stage note folds into a one-line row with a preview and
a **Read only** badge, so the Feed gets the space back. Click the title (or press
Enter/Space) to expand or fold it again; the choice is remembered per stage until
the page is reloaded. See
[Stage note](docs/dashboard.md#stage-note).

## 2026-11-04

### Improvement: `assistants` mode turns the Board off for everyone

With `collaboration.mode: assistants` the Board (shared facts, typed and legacy
tasks, `board_key` waits) is no longer just hidden in the dashboard. The API,
`afm agent board`, `afm agent task` and `afm agent wait --condition board_key`
refuse every request with `feature_disabled` (HTTP 404, CLI exit code 1) before
anything is read or written, and the built-in agent instructions no longer
mention the Board or carry `<your_board_tasks>`. Messages, `team:` run agents,
helpers and the required and `on_completion` helper gates work as before; `team`
mode is unchanged. See
[The Board in `assistants` mode](docs/collaboration.md#the-board-in-assistants-mode).

### Improvement: the run-wide Board tab shows board facts

The run-wide **Board** tab in `team` mode lists non-task board entries in a
**Facts** section under the task columns, with the same cards as Team's Board
subtab. See [Board tab](docs/dashboard.md#board-tab).

### Improvement: one Feed composer for Chat and Restart with note

A stage's Feed now has a single input. **Chat** and **Restart with note** became a
**Send as** choice for what Send does with it: switching changes nothing that you
wrote, and the text, images, selection and cursor stay in the same field. Replying
to a thought with **↩** or to a message with **Reply in conversation** is context for
that input rather than a separate draft: the thought's author stays a required
recipient, the quote is added only when you send (in Chat and in a restart note
alike), and a conversation reply is kept, but not sent, while Restart with note is
chosen. A send that is still running blocks the other way from sending the same
input, and a late result no longer clears what you typed after pressing Send. A
choice that has become unavailable is explained instead of being switched for you,
and **Hold the agent while you type** applies to Restart with note only. See
[Writing to a stage from its Feed](docs/dashboard.md#writing-to-a-stage-from-its-feed).

### Improvement: stage helpers that wait for messages (`trigger: on_message`)

A stage helper can now stay attached and answer requests one by one. With
`trigger: on_message` (in `assistants:`, the **Attach helper** dialog as **On
message**, or `afm agent spawn --trigger on_message`) the helper starts no
process until it is sent a message. Each message is a request: the helper runs
one turn for it, saves a result bound to that request, replies to the sender and
rests again as **Waiting for message**. Requests are queued durably and handled
in order, also across **Pause** and a restart of afm; a failed turn fails only
its own request. Read the answer to one request with
`afm agent helper-result --task-id <id> --message-id <id>`. A resting helper
does not keep the run open and is closed without a model call when its stage is
done; after that it takes no new requests. A `required` helper lets the stage
finish only after its last request passed, otherwise the stage waits for a new
request or **Waive…**. `one_shot`, `checkpoints`, `on_completion` and `team:`
agents are unchanged. A flow that uses the new trigger needs this version of
afm. See
[Helpers that wait for messages](docs/collaboration.md#helpers-that-wait-for-messages)
and [`examples/on-message-helper/`](examples/on-message-helper/).

## 2026-11-03

### Fix: a stage agent no longer hangs waiting for its own `on_completion` helper

A stage agent that ran `afm agent wait` on its own `on_completion` helper froze
the stage: the helper starts only after the agent finishes, so the wait could
never end. Such a wait is now refused with `wait_cycle` before it is recorded;
the reason names the helper and the stage, and the agent keeps working. The
stage agent's prompt also says that the helper starts by itself. See
[Do not wait for your own on-completion helper](docs/collaboration.md#do-not-wait-for-your-own-on-completion-helper).

### Fix: a failed stage no longer keeps the run open through its unstarted `on_completion` helper

When a stage failed, its `on_completion` helper that had not started stayed
waiting and kept `afm run` from finishing. The pass is now cancelled with a
system reason (`parent stage failed before completion: …`), including after a
restart of afm, and **Retry** of the stage prepares it again. See
[When an on-completion helper starts](docs/collaboration.md#when-an-on-completion-helper-starts).

### Fix: an `on_completion` helper starts only after the stage result is ready

A stage helper with `trigger: on_completion` could start while the stage agent
was still writing output, so a log collector reported on an unfinished stage.
It now starts only when the stage's own result is ready (`awaiting_assistants`
or `done`), however the start is requested: by output, a message, **Continue**,
a `/loop` tick or a restart. It gets one final pass, which survives a restart of
afm and **Pause** / **Continue**, and a helper attached after the result is
ready starts at once. A required helper still holds the stage until it passes or
is waived. A stage that fails or is cancelled does not start it. `checkpoints`
helpers are unchanged. See
[When an on-completion helper starts](docs/collaboration.md#when-an-on-completion-helper-starts).

### Improvement: advisory helpers can report without a verdict

An advisory helper may answer with just a summary and evidence; the verdict is
optional and afm never makes one up. The helper view and the stage Feed show
such a report without a verdict badge instead of "Needs changes". A required
helper must still send an explicit verdict, and only `pass` (or a waiver) closes
its gate. Runs that contain a result without a verdict cannot be opened by an
older afm. See
[Helper answers and protocol errors](docs/collaboration.md#helper-answers-and-protocol-errors).

## 2026-11-02

### Improvement: readable executor names and Verify step names in the dashboard

The dashboard shows a readable executor name instead of the raw command: `Codex Reviewer`,
not `codex-as-claude`. Set names once in global or project `config.yaml` with `command_names`
(keyed by the exact command; project overrides global per key). Without an entry, five built-in
names apply (`Claude Code`, `Codex`, `Cursor Agent`, `OpenAI`, `OpenAI Agent`), then the file name.
Names appear in the People panel, message headers, the Feed context line, the attach and **Add run
agent** dialogs, the **+ Stage** preview and the Assistant window; the raw command stays in the
tooltip. The Assistant is now a participant named **Assistant** with its executor shown as a
separate chip. A skin can hide raw commands from tooltips with `--afm-raw-command-tooltip: none`,
and `unknown_command_name` sets the label prefix used when the server sends no name.

`verify` steps accept an optional `name` saying what the step checks, for example
`Verify passed · Unit tests: ...`; unnamed steps keep their previous labels. Names are
presentation only: execution, participant IDs and journals do not change, and a restart applies new
names to the existing history. See [Configuration](docs/config-reference.md#executor-names),
[Web dashboard](docs/dashboard.md#executor-names) and [AI-verify](docs/verify.md#naming-a-step).

### Improvement: hide the manual Attach helper buttons

New `collaboration.hide_attach_helpers` setting (global or project `config.yaml`) and
`AFM_HIDE_ATTACH_HELPERS` environment variable hide **Attach helper to stage…** in
People and **Attach helper…** in the stage header. It is off by default; a non-empty
env value takes precedence over project and global config (`1` or `true` hides,
any other value shows). It changes visibility only: collaboration stays enabled,
and the Feed `@` **Attach to stage** group, `afm agent spawn` and the API keep
working. See [Config reference](docs/config-reference.md) and
[Collaboration](docs/collaboration.md#hide-the-attach-helper-buttons).

### Improvement: the dashboard URL in `afm run` stands out

`afm run` prints the dashboard URL as a separate block set off by blank lines:
`  ➜  dashboard: http://localhost:<port>`, followed by the browser hint when
`server.open_browser` is `false`. In a terminal the block is coloured (green arrow,
bold label, bold cyan URL, gray hint). When `NO_COLOR` is set or stdout is not a
terminal (pipe, file, CI), the same text is printed without colour codes, so it
stays easy to `grep`. With `repeat`, every cycle prints the block. In Docker mode a
host `NO_COLOR` is passed into the container. See
[Web dashboard](docs/dashboard.md).

### Improvement: clearer Feed composer modes

The stage Feed composer modes are renamed from **Message** / **Revise** to
**Chat** / **Restart with note**, and their hints say what happens to the agent:
in Chat it keeps working on its task, while Restart with note stops it and
restarts its current phase with your note. The API, CLI (`afm revise`) and
event names are unchanged.

### Fix: Run conversations appears only when there is a conversation

In `assistants` mode the **Run conversations** button, panel and the space it
takes are shown only while the run has a conversation with you and someone else
that does not belong to a stage. Without one, the dashboard looks as usual; the
panel starts closed when the first conversation appears and is closed again when
the conversations disappear or a new run starts. Run agents declared in `team:`
or started from the dashboard already have a conversation with you, so the button
is shown for them from the start. History stays readable after agents finish and
after the run ends. See [Web dashboard](docs/dashboard.md#run-conversations).

### Fix: shell verify steps receive `AFM_STAGE_DIR`

A shell `verify` step now gets the absolute directory of the verified stage in
`AFM_STAGE_DIR`, like agents and script stages. Previously the variable was
unset, so a step that checked the stage's artifacts failed with
`AFM_STAGE_DIR: parameter not set`.

### Improvement: agents ask questions with `afm stage ask` and `afm stage wait-answer`

A stage agent no longer writes question and answer files by hand. `afm stage ask`
takes the question text on stdin (with `--option` and `--allow-custom`), picks the
next id, checks the question and creates it; `afm stage wait-answer` returns the
answer, or exit 75 after `--timeout` (default `AFM_WAIT_ANSWER_TIMEOUT`, else 100 s)
so the agent runs the same command again. A mistake in the call exits 1 with
`{"error","message"}` naming the field, where the agent can fix it. Asking the same
question twice returns the same id. The commands work for the stage's own agent
only (`AFM_DIALOG_PHASE` is set for it, not for verify or helpers), and afm puts its
own binary first in the agents' `PATH`. The `<interactive_rules>` prompt now teaches
these commands and keeps hand-written files as a short fallback; the dialog files
and the dashboard poller are unchanged. See
[Interactive stages](docs/interactive-stages.md).

### Improvement: verify and helpers answer in the CLI's native schema mode

Verify steps and helpers that cannot delegate ask the CLI for its own structured
output, so a format mistake is caught while the agent is still answering: `claude`
(and any claude-family recipe, whatever the provider) with `--json-schema`, codex
with `--output-schema`, and openai-agent through a schema check in its tool loop.
A `pass` the CLI had to force out of a verifier is not accepted: the step is re-run
once with the schema in the prompt only, without spending the correction budget. If a
provider refuses native mode, the step falls back the same way. Every verify step
and helper turn now writes an `output.recovery.json` receipt that records whether
the answer was `native`, `prompt`, `repair` or `format_agent`. The original contract
remains the only gate; local repair and the format agent stay as the last resort.
See [AI verify](docs/verify.md#native-schema-mode) and
[Collaboration](docs/collaboration.md#helper-answers-and-protocol-errors).

### Improvement: openai-agent gives the model feedback about malformed output

The `openai-agent` adapter answers a tool call with invalid `arguments` with a tool
error instead of running an empty command, and checks its final answer against the
required schema (`afm schema validate`), asking the model to correct it up to twice.
It also defaults `AFM_WAIT_ANSWER_TIMEOUT` to 600 seconds.

### Improvement: `type: cursor` runs the local `cursor-agent`

The `cursor` recipe type now runs the `cursor-agent` CLI baked into the Docker image
(version `2026.10.22-27dcf5f`, installed by `scripts/install-cursor-agent.sh` after a
sha256 check) with `CURSOR_API_KEY` from `auth`, never in argv or logs. A run that
exits with an error or without a successful result fails instead of reporting success.
`url` is ignored and no longer required. **The Cursor Cloud Agents API adapter
(`scripts/cursor-as-claude.sh`, `CURSOR_BASE_URL`) is removed.** `cursor` is still not
accepted as a verify command: its structured verdict is unverified. See
[Docker mode](docs/docker.md#non-claude-agents-in-docker-autoshim).

### Improvement: the dashboard labels stages by id

The stage rail, the workspace header, its stage tab, Feed author rows, Team,
Cost and analytics show the stage `id` from `flow.yaml` again instead of the
long `name`; the name stays as a tooltip on the rail row and the header.
Keyboard focus on tabs is an underline instead of a box.

### Improvement: helpers run the executor of their stage

A helper profile can be a role only: without `command` the helper runs the
command of its stage, or `client.command` for a run agent, and a built-in
`default` profile is always available. This covers helpers attached in the
dashboard, from `assistants:` and `team:`, started with `afm agent spawn` and
delegated children. The executor, with the stage's reasoning and the model
arguments of `client.extra_args`, is saved with the task, so a restart or Retry
keeps it. If the `docker.agents` recipe behind a command changes meanwhile, the
task fails with `executor_changed` instead of running on another model or
account. **Attach helper…** and **Add run agent** show the executor and where it
comes from, and why a role is unavailable; `GET /api/assistant-profiles` takes
`?stage_id=`. New `runtime_context: wrapper` (`collaboration` or per profile)
keeps the Claude credentials of afm's process for a helper's wrapper. See
[Helpers and collaboration](docs/collaboration.md#which-executor-a-helper-runs).

### Fix: helper wrappers lose their system prompt and authentication

A helper started through a generated recipe wrapper now receives its own system
prompt, and a failed helper turn names the role, command and source of its
executor. A CLI error such as *Not logged in* is reported as a CLI error, not a
broken result contract, and output repair no longer runs for it.

## 2026-11-01

### Improvement: larger text and compact panels in the dashboard

Feed messages and the composer are set at 15 px; **Stages**, the workspace tabs and
**People** use 16 px headings; the run header, tab strip, stage toolbar, Feed filters
and composer take less height, and the `@` mention menu has larger rows and avatars.
On phones (up to 600 px wide) the text and header are sized separately. Theme colors
are unchanged.

### Improvement: Feed focus mode

**Focus** on the stage toolbar (or **F**) hides the run header, tabs, **Stages** and
**People**, leaving the stage toolbar, the Feed and its composer; **Exit focus**, **F**
or **Escape** brings the layout back. The draft, reading position and panel widths are
kept. See [Dashboard](docs/dashboard.md#feed-focus).

## 2026-10-31

### Improvement: Models & agents — usage and agent time by model, agent and job

The **Cost** tab has a **Models & agents** view with **Breakdown** (by model or by
agent), **Agent jobs** (filters, sorting, pages) and **Charts**, including a timeline
of when agents worked. afm now records every AI process start and finish in
`agent-jobs.jsonl`, so agent time is measured for stage agents, helpers, verify,
run agents and the Assistant, and tokens are tied to the exact job. The view works
without money (tokens and time) and with accounting off (time only); unknown
durations are shown as `—`, never `0s`. See
[Dashboard](docs/dashboard.md#models-and-agents) and
[Cost accounting](docs/accounting.md#agent-jobs-and-agent-time).

### Improvement: stage time and tokens in `stage_finished` / `stage_failed` hooks

The payload of these lifecycle events has a new `data.analytics` block with the
stage's cumulative time, agent jobs and tokens, never money. An unknown figure is
`null` with a `reason`, and a script-only stage reports a proven zero. See
[Lifecycle hooks](docs/lifecycle-hooks.md#stage-analytics).

### Improvement: skills for helpers declared on a stage

A helper in a stage's `assistants:` list now accepts `skills` and `skills_dir`,
like a stage or a `team` member. The helper loads its own skills; it still does not
inherit the stage's. A helper without `skills_dir` uses the flow's or the config's
library. See [Flow reference](docs/flow-reference.md#declared-helpers).

### Improvement: quieter comment icons and a visible Draft label

In a plan or question, the comment icon at the right edge of a line now appears only
when you hover or focus the line, or when the line already has a comment. The
**Draft** label of an unsaved comment uses the theme's accent color.

### Fix: Run elapsed after a crash stops at the last log record

A run that died without a clean shutdown now counts its elapsed time up to the last
record in the event log, and the figure is the same after every reload and on
`afm check`. The time until you resumed the run is no longer added. See
[Dashboard](docs/dashboard.md#stage-time).

### Improvement: stage time in the rail and the Cost tab

Each started stage shows its time in the stage rail, and the **Cost** tab has a
**Time** column, a run summary and a per-stage breakdown into working, waiting and
paused time. With accounting off the tab shows time only, as **Stage time**. See
[Dashboard](docs/dashboard.md#stage-time).

### Improvement: Stage note above the Feed

A note for a stage that has not started now lives in a **Stage note** block above
its Feed, with **Add note**, **Edit note**, **Save note**, **Cancel** and **Remove
note**. An unsaved draft survives switching stages, and after the start the note
stays visible as read only. See [Dashboard](docs/dashboard.md#stage-note).

### Improvement: stage buttons moved to the stage header, kebab menu removed

Buttons declared with `buttons:` now sit in the header of the selected stage after
its name and status. The per-stage kebab (⋮) menu is gone: **Pause**, **Continue**
and **Retry** are in the header, and **Attach helper** is in the People panel (or
in the header when there is no People panel). See
[Dashboard](docs/dashboard.md#stage-buttons).

### Fix: keep helper and verifier reviews when their answer has a format error

A helper whose finding `detail` came as a list of lines lost its whole answer:
the format repair could not finish in time, and the task failed with
`helper execution failed: context deadline exceeded`. A finding's `detail` now
accepts a string or a list of strings, like the other free-text fields; so do
a verifier's `summary` and its findings' `title`, `requirement`, `evidence` and
`minimal_fix`. The format-only repair call is told the exact validation error.
If repair still fails, the helper fails with the original `protocol_error`, and
the stage agent that spawned it gets a reply with the unvalidated answer and the
path to the full answer. See
[Helpers and collaboration](docs/collaboration.md#helper-answers-and-protocol-errors)
and [Verify](docs/verify.md#outcome-semantics).

## 2026-10-30

### Fix: the Feed follows new events again after a tool call series is collapsed

Expanding an `N tool calls` series at the bottom of the Feed stopped it from
following the agent until a page reload, even after the series was collapsed.
Collapsing it near the bottom now follows new events again, and **Jump to latest**
shows how many events arrived while you were reading. See
[Dashboard](docs/dashboard.md).

### Fix: People button shows and hides the stage People panel

The **People** button in the stage header toggles the People panel on any screen
width again and is highlighted while the panel is visible. On a wide screen the
panel starts open and stays open when you pick a person, add an agent or press
Escape; the narrow-screen drawer starts closed and is remembered separately.
See [Dashboard](docs/dashboard.md).

### Improvement: animate the tool call counter in the feed

The number in a collapsed `N tool calls` series briefly grows and flashes in the
accent color when a new call is added to a series you already see. It stays still
on first display, reload, and stage or filter changes, and respects reduced
motion. See [Dashboard](docs/dashboard.md).

### Fix: remove a sent image from the feed composer

An image sent from the feed composer no longer stays attached when the line break
after its `[Screenshot: …]` label was edited. See [Dashboard](docs/dashboard.md).

### Fix: publish releases for separate major version lines

Fixed release packaging after introducing the 1.x maintenance line. Publication
now selects the correct Homebrew cask and GitHub Latest policy without failing
on the numeric major version supplied by GoReleaser.

### Improvement: refresh the dashboard workspace

The dashboard now has a denser stage rail and header, resizable panels, and
responsive Feed, People and Team views. Feed follows the selected stage without
a visible Full feed tab. The Message and Revise composer keeps separate stage
drafts, including reply and attachment context, as you move between views.
Plan comments attach to exact source lines, including blank lines, table rows
and code fences; Files shows comment counts on collapsed folders. Board,
Assistant and the existing actions use the updated layout. See
[Dashboard](docs/dashboard.md).

### Improvement: maintain independent 1.x and 2.x release lines

`make release-patch v1.x` and `make release-minor v1.x` publish the pushed
maintenance branch commit. Stable 1.x releases update the `afm@1` Homebrew cask
(command `afm-1`) and Docker `1`, while the main cask, Docker `latest`, and GitHub
Latest remain on the current major. See [release commands](docs/releases.md).

## 2026-10-29

### Fix: recover malformed agent results without changing their verdict

afm repairs bounded JSON formatting errors in helper, run-agent, verifier, and
interactive question answers. It checks repaired answers against their original
content and contract, preserving findings and recommendations; invalid repairs
still fail. Supported CLI schema modes can guide format-only responses, with a
prompt fallback when the CLI or provider cannot use them. See
[Helpers and collaboration](docs/collaboration.md#helper-answers-and-protocol-errors)
and [Verify](docs/verify.md#outcome-semantics).

### Improvement: help autonomous authors finish their summary

For a missing or empty `execution_summary.md`, afm can remind a Claude, GLM, or
supported Codex author once in its current session, then offer up to two
post-exit continuations. The budgets survive restart, and the reminders and
outcomes remain visible after reconnect. Existing user Stop hooks and CLI
settings are preserved; an unavailable Stop hook falls back to the post-exit
continuations. See [Autonomous track](docs/autonomous-track.md).

### Improvement: stop a run when a stage fails

`afm run --exit-on-fail` (or `AFM_EXIT_ON_FAIL=1`) returns exit code 1 after a
stage enters `failed`, without waiting for other stages or dashboard drain.
The run journal remains resumable. An explicit `--exit-on-fail=false` overrides
the environment value; without the option, existing behavior remains. Automatic
Docker mode forwards the setting and container exit code. See
[exit-on-fail configuration](docs/config-reference.md#exit-on-stage-failure).

### Fix: resume coordinators waiting for spawned helpers

A helper can ask its coordinator a callback question while the coordinator
waits for the helper's spawn reply. The callback wakes the coordinator for an
answer; the same wait then remains pending until the helper finishes or cannot
answer. Equivalent single pending waits reuse their original ID. A fresh
completion marker during a pending wait now produces a durable diagnostic
instead of completing or running verify. The run owner can list and cancel
selected stage waits through a separate bearer-protected recovery API on a
native run. See [helper wait migration](docs/agent-wait-migration.md).

## 2026-10-28

### Improvement: assign skills and a local skill library to flow agents

Stages and `team` members can require one skill or a list and can use an
additional local `skills_dir`. Agents receive native-first loading instructions
and a catalog for exact-name fallback or task-based selection. The library path
resolves against the effective project root, survives resume, and can be
mounted read-only in automatic Docker mode when authorized by config. See
[Agent skills](docs/flow-reference.md#agent-skills).

### Improvement: follow a selected helper's activity

Select a helper under its stage to see messages and tool calls while it works,
with its latest action and the existing result card after completion. Saved
activity returns after reload or reconnect; older actions load on demand.
The activity panel remains separate from stage and Full feeds, and old runs
without activity history show an empty state. See
[Helpers and collaboration](docs/collaboration.md#selected-helper-activity).

## 2026-10-25

### Improvement: install reusable pipelines through a bundled skill

The new `afm-pipelines` skill guides catalog discovery, project installation and
per-role model configuration using the separately versioned AFM Pipelines
repository. It ships through `afm install-skills` and the normal pre-run sync.
`afm-init` can offer a matching ready-made workflow before creating a custom one.
See [Skills for Claude Code and Codex](docs/getting-started.md#skills-for-claude-code-and-codex).

## 2026-10-24

### Improvement: repeat prompts to existing agents with /loop

Schedule prompts from a stage's Feed with `/loop 5m @watcher Check the logs`,
inspect them with `/loop list` and stop them from any Feed with `/loop stop L1`.
Run-agent loops continue across stages, optionally bounded by
`--until-stage-end`; stage-helper loops reuse the helper and end with its stage.
Agents can create their own schedules through `afm agent loop add|list|stop`.
Fixed slots skip busy, paused and unread recipients and resume without a
catch-up burst. Schedules and delivered ticks survive restart, and list results
explain why a loop ended. See [Repeating prompts](docs/loops.md).

### Improvement: escalate repeated mesh development failures

The bundled mesh development skill now requires independent diagnosis after
repeated unsuccessful repairs, explicit file ownership handoffs for specialist
fixes, and evidence before dismissing flaky tests as environmental. It also
reuses applicable check results while preserving required final gates. These are
agent instructions; automatic engine monitoring is unchanged. See
[Mesh development escalation](docs/collaboration.md#mesh-development-escalation).

## 2026-10-23

### Improvement: keep and send file comments from Files

Draft comments on file lines now stay available while switching files or closing
Files within a run; leaving a file folds an open editor into a **Draft** card,
and files with comments show **● N** in the file list. **Comments (N)** lists
them, and **Send** or **Send all (N)** delivers one message to the Assistant or a reachable agent after source checks.
Clicking a file line no longer starts a flow-wide review pause; existing external
review pauses and their notes remain supported. See [Dashboard](docs/dashboard.md#file-comments-docker-mode).

### Fix: retain unfinished plan and question comments

Unsent plan and question text stays available while moving between dashboard
views during a run. Closing an editor folds nonempty text without discarding it;
comments on an earlier plan version can be shown, copied or dismissed.

### Improvement: send messages and feedback with Enter

Dashboard message and feedback fields now submit with **Enter** and add a line
with **Shift+Enter**. The `@` menu keeps Enter for choosing a person or role;
hints show the new shortcuts. Creation forms keep their existing behavior.
See [Dashboard](docs/dashboard.md).

### Improvement: wait for provider usage limits without spending retries

When a stage agent, verifier or helper hits a provider usage limit, afm records
the wait and resumes after the reported reset or a timed probe. Other work using
that provider shares the hold. Resets beyond the maximum wait and exhausted
quotas with no reset pause with a reason;
the dashboard shows the wait and lets you Pause then Continue to try sooner.
`usage_limit` configures the timing and refusal limit. See
[Stage lifecycle](docs/stage-lifecycle.md#stage-lifecycle) and
[Usage limits](docs/config-reference.md#usage-limits).

### Improvement: control adding stages during a run

Set `add_stage.enabled` in global or project config, or override it with
`AFM_ADD_STAGE`, to allow or prevent new stages during a run. Adding stages is
enabled by default. When disabled, **+ Stage** is hidden, graph API routes
return 404, and agent proposals cannot add stages. See
[Configuration](docs/config-reference.md#adding-stages-during-a-run).

### Improvement: collect replies and start temporary stage helpers

Stage agents can use `afm agent wait --condition reply_to_all --message-ids ...`
to collect up to 16 request outcomes under one durable batch and resume after
they have all ended. `afm agent wait-status` reports each outcome and the reason
for a missing reply. Stage agents can also start an advisory, one-shot helper
with `afm agent spawn` and read its full committed result with
`afm agent helper-result`. See [Helpers and collaboration](docs/collaboration.md).

### Improvement: repeat successful flows in fresh runs

Set `repeat: true` in `flow.yaml` to restart a successful flow in a new run, or
set `max_cycles` and `keep_runs` to limit the passes and retain recent successful
runs. afm reloads the flow between cycles, emits `flow_repeated` with cycle
metadata for lifecycle hooks, and lets an open dashboard tab follow the new run.
See [Repeat in flow.yaml](docs/flow-reference.md#repeat--run-successful-flows-again).

## 2026-10-22

### Improvement: typed Board tasks with explicit assignment

A new run keeps Board tasks as typed tasks: each task has a title, an optional
coordinator and explicit assignments that move through Assigned, In progress and
Done, and its status follows from them. Agents manage tasks with
`afm agent task list|get|create|assign|claim|start|progress|done|release|reopen|edit`,
see their own assignments in a `<your_board_tasks>` prompt block, and a
coordinator is notified when someone else finishes, releases or reopens its
task. The dashboard Board shows assignees before they start and lets you
assign a task when you create it, and assign, release or reopen it from its
details. Runs started by an older afm keep the free-text `in progress:`/`done:`
convention when resumed. See [Typed tasks](docs/collaboration.md#typed-tasks).

### Fix: lifecycle hooks report a resumed run as resumed

Reopening a run now restores the journal's last position, so `afm run` on an
interrupted run fires `flow_resumed` instead of `flow_started`. See
[Lifecycle hooks](docs/lifecycle-hooks.md#event-catalog).
### Improvement: emulate reduced motion, contrast and forced colors in the managed browser

The pinned Chrome DevTools MCP is now 1.12.0. Its `emulate` tool adds
`prefersReducedMotion`, `prefersContrast` and `forcedColors`, so a live run can
check these media features in the real browser. Native runs need the new version
on `PATH`: `npm install -g chrome-devtools-mcp@1.12.0`. See
[Managed browser](docs/browser.md#supported-hosts).

### Fix: link answers to agent requests in the Team tab

In Team conversations, the latest unanswered agent request is now preselected
as the reply target, and **Reply** is offered on each request, as in Run
conversations. Before, an answer typed in Team was sent as a plain message, so
the agent's `reply_to` wait never resolved and a run agent kept the run open
after every stage had finished. See [Team workspace](docs/dashboard.md#team-workspace).

### Improvement: choose Team or Assistants dashboard mode

Set `collaboration.mode` to `team` (the default) or `assistants` in global or
project config, or override it in `flow.yaml`. The flow takes precedence over
project and global config. Assistants mode hides Team, Board, and People while
keeping stage helpers, the Feed's Message/Revise and conversations, and agent
messaging and board work available. Run-wide conversations with you appear in a
closed-by-default, resizable right panel (a drawer on narrow screens). Explicit
agent messages to you raise a persistent new-message signal until viewed, and
answers to agent requests are linked to the request. Human Add run agent and
board task controls remain in Team mode. See
[Collaboration modes](docs/collaboration.md#collaboration-modes) and
[Run conversations](docs/dashboard.md#run-conversations).

### Fix: reject Agent Mesh waits that would deadlock

The `wait_cycle` check now accounts for every pending wait of a helper or run
agent, and for a run agent waiting for delegated children. It rejects a new
wait that would leave those agents waiting on each other, even when another
pending wait has an independent responder. See [Agent Mesh waits](docs/collaboration.md#team-conversations).

### Fix: worktree runs from a project opened through a symlink

A second `afm run` with worktrees enabled no longer fails with "branch is already
checked out" when the project path goes through a symlink (for example `/var` →
`/private/var` on macOS): afm now compares worktree paths after resolving symlinks,
the way git reports them. See [Worktrees](docs/config-reference.md).

### Improvement: afm skills for Claude Code and Codex, kept in sync with afm

afm's skills now live in one place, `~/.afm/skills`, and `afm install-skills` links them
into both `~/.claude/skills` and `$CODEX_HOME/skills` (default `~/.codex/skills`) with
relative symlinks that, with the standard layout, also resolve inside afm's Docker
container. `afm run` refreshes them on the host before every run (a failed refresh
only prints a warning), so the skills follow the installed afm.

- All afm skills are now named `afm-*`: `/afm` became `/afm-run`, `live-run` became
  `/afm-live-run`, and the new `/afm-mesh-driven-development` (executing a plan
  through named team/mesh agents) ships with afm. Skills under the old names are
  never touched; delete old copies yourself if you no longer need them.
- One-time migration: folders installed by an older `afm install-skills` are real
  directories and are left alone (each run prints a one-line hint). Run
  `afm install-skills --force` once to replace them with links; the old folders are
  moved to a `.afm-skills-backup-*` directory next to the skills folder.
- The `--skills-dir` flag is removed.
- The Docker image now pins Codex CLI 0.163.0.

See [Skills for Claude Code and Codex](docs/getting-started.md#skills-for-claude-code-and-codex).

### Improvement: rename the dashboard Side agent to Assistant

The dashboard now calls the run's built-in chat **Assistant** in its button,
modal, Team roster and related actions. Newly registered runs address it as
`@assistant` in Agent Mesh and the Feed; saved runs with `@side` keep their
existing handle. If a flow already uses `assistant` as a stage ID or as a team
or run agent title, that participant gets the first free `@assistant-N` handle
instead. The CLI warns when startup registration reassigns a handle; Team shows
the current handle. Independent helper tasks are labelled **Helper**.
See [Assistant](docs/dashboard.md#assistant-a-free-form-chat-alongside-the-run)
and [Team conversations](docs/collaboration.md#team-conversations).

### Fix: Team unread markers and drafts

**New to you** and the per-conversation **New messages** markers now work when the
side agent is disabled; the dashboard status always reports the run id. Leaving
Team for the Feed and coming back keeps the selected conversation, its unsent
draft and its reading position instead of reopening at the bottom with an empty
composer. See [Team workspace](docs/dashboard.md#team-workspace).

### Fix: shell verify checks the run's worktree

A shell verify step such as `go test ./...` now runs in the agents' project root:
the run's worktree, else `flow.root_dir`, else afm's working directory. Project
artifacts (paths without `./`) and a stage's `plan:` file resolve from the same
root. Previously they used afm's working directory, so a worktree run tested and
read the main checkout instead of the changed code. afm now resolves the
run directory and project paths to absolute ones, so run, memory and helper scratch
paths handed to agents stay valid from a worktree, and a plan an agent writes at a relative path is
read from the agent's directory. See [Verify](docs/verify.md).

## 2026-10-21

### Improvement: make Team a conversation-first inbox

Team now opens on Conversations, with People one switch away. Conversations sort
by their latest saved message, show author and preview, and offer search and a
page-local **New to you** filter. Working run agents appear first in People;
Board and Activity show run-wide content. Narrow screens use a list and a
conversation view with **Back**.

Conversation topics are optional. An untitled direct message remains separate
from a titled discussion with the same person. You can edit or clear a topic,
including on a closed conversation; the change survives replay without changing
message order. See [Team conversations](docs/collaboration.md#team-conversations)
and [Collaboration journal compatibility](docs/collaboration-journal.md#conversation-topic-edits).

### Fix: Claude Opus 5.5 in the runtime image

Bump the pinned Claude Code CLI from 2.1.212 to 2.1.304 (the npm `stable` tag). The old CLI failed
with an API error on `claude-opus-5-5`; 2.1.304 passed a live ARM64 container
smoke check with a tool call at `xhigh` effort.

### Improvement: show board tasks by status

The dashboard now has a run-wide Board tab with Todo, In progress, and Done
columns, search, assignee filtering, and a completion count. Team's Board keeps
its mixed layout while task cards use gray, blue, and green status colors. Agents
claim and finish tasks through their own `in progress:` and `done:` board reports;
people can post tasks but cannot set their status. See [Board tasks](docs/collaboration.md#board-tasks).
Dashboard dialogs, including the Feed's assistant preview, now keep a waiting
action from switching the workspace while they are open, and return focus to
where it was when they close.

### Improvement: show host-local message times in conversations and feeds

The stage Feed, Full feed, Side agent history, and Team and stage conversations
now show `HH:MM` in the afm host's time zone. Hover or keyboard focus reveals the
elapsed gap, with a full date, time, and gap in the timestamp's tooltip and
accessible label. Automatic Docker mode carries the launching host's zone into
the dashboard; a signed UTC offset is used when its IANA name is unavailable.
See [Dashboard message times](docs/dashboard.md#message-times).

### Fix: honor the configured model in Claude Docker recipes

Claude recipe wrappers now pass their configured model explicitly on every
invocation, including resumed sessions. A model selected in Claude Code settings,
the inherited environment, or client arguments no longer overrides the recipe.
See [Docker mode](docs/docker.md#non-claude-agents-in-docker-autoshim).

## 2026-10-20

### Improvement: address the Side agent through Agent Mesh

The Side agent now appears as `@side` in Team and can receive messages from
Team, a stage Feed, or another agent. These messages run one at a time in its
existing side conversation. Its modal shows who sent each message and names the
sender while it is replying; **Stop** remains available only for turns started
in the modal. A successful final answer returns to the source conversation
unless the agent already answered there with `afm agent reply`. Failed turns and
unavailable reply destinations settle as **Could not answer** or undeliverable
instead of leaving the sender waiting. Automatic turn results do not cause a
reflex reply. See [Dashboard](docs/dashboard.md#assistant-a-free-form-chat-alongside-the-run)
and [Team conversations](docs/collaboration.md#team-conversations).

### Fix: show explicit Side agent replies in its modal

When the Side agent answers a Team message with `afm agent reply` and produces no
separate final text, the modal now shows that reply instead of reporting that the
agent gave no answer.

### Improvement: start the Telegram bot with the notifier's existing secrets

Run `./runbot.sh` from a source checkout to start the Telegram control bot using
the existing `~/.afm/secrets/telegram-bot-token` and private `telegram-chat-id`
files. Environment variables can override these settings, and command-line
arguments such as `--port` and `--store` are forwarded to the bot. The launcher
works from any working directory. See the [Telegram bot guide](docs/telegram-bot.md).

### Improvement: numbered alpha and beta releases with separate Homebrew commands

`make release-{major,minor,patch}-{alpha,beta}` publishes prerelease tags such as
`v2.0.0-alpha.1`, increasing the counter for each version and channel. Version
bumps use stable tags. Pushes to `main` now run CI checks only; releases require
an explicit version tag, so alpha code is not automatically published as a
stable patch. Prereleases are marked in GitHub and keep Docker `latest` and the
stable Homebrew cask on stable versions. The `afm-alpha` and `afm-beta` Homebrew
casks install commands
with those names alongside `afm`. See [Releases and prereleases](docs/releases.md).

### Improvement: control local AFM runs from a private Telegram chat

A standalone `telegram-bot/` Go module can connect to an already running AFM
dashboard on the same host. An operator explicitly registers a dashboard port
with `/connect PORT` or the bot's loopback registration endpoint. The bot offers
run selection, agent and conversation views, interactive answers, plan review,
stage pause/continue, profile-backed agent creation, and Agent Mesh messages.
It persists outbound receipts so queued, accepted, replied, failed and
uncertain sends remain distinguishable across restarts. See the
[Telegram bot guide](docs/telegram-bot.md) for setup and limits.

The Go SDK now also connects to an existing local dashboard with `Connect` and
exposes run identity, richer stage views, dialog and discussion, Agent Mesh,
profiles, plan reading, pause/continue, typed dashboard HTTP errors and bounded
responses. See the [SDK README](sdk/README.md).

### Improvement: resize the People and Team panels

Drag the divider beside the stage Feed's People panel or the Team roster to set
their widths independently. Focus a divider and use the arrow keys for 16 px
steps, or double-click it to restore its default width. Browser storage keeps
both widths across reloads and tab changes. Each panel stays within the space
available for its content; on narrow layouts it uses its existing drawer.

## 2026-10-19

### Fix: a reviewer's invalid answer no longer leaves the stage waiting forever

A run agent whose answer failed the result contract (for example `limitations`
written as a list) used to become failed for good, shown as finished, and a
stage waiting for its reply stayed in `awaiting_peer` forever. Now the free-text
fields `summary`, `evidence`, `suggested_change` and `limitations` (and a
delegation's `summary`) accept either a string or a list of strings, in the
decoder and in `schema/assistant-result.schema.json` alike. A run agent whose
answer is still invalid goes back to idle and replies with why it could not
produce a result — to the message that woke the turn and to any request an
earlier turn ended waiting on whose sender still waits for the reply (a turn
woken only by a colleague's passive result still answers the request it was
working on), so the waiting stage
continues and the agent can be asked again. When such an answer cannot be
delivered (the conversation or an inbox is full), the requester's wait for it
is cancelled in the same commit with the reason instead of staying pending. A
wait whose every possible answerer has finished — failed, cancelled, or a stage
done without answering — is cancelled and its waiter continues, also after a
restart; of two resolutions of one wait, only the one that ended it announces
it and wakes the waiter. The failure reason is redacted and bounded before it
is recorded. The People list and conversations say how a finished agent ended
(*"failed: invalid result — …"*, *"was cancelled by user"*) instead of only
that it finished.

### Fix: a stage continued after a colleague's reply no longer starts over

A stage agent resumed by a reviewer's answer used to begin its task again in a
fresh session and ask the same colleagues once more, round after round. Every
turn's prompt now lists the requests the stage sent earlier with their answers,
the waits still open and the ones that ended without an answer (with status and
reason) — open requests first, at most 20 requests and about 24 KiB, with a
count of what was left out. A continuation without a resumed session also gets
the earlier turns' actions, even after a restart before its agent started, and
an answer the agent already read during its turn no longer earns the stage
another turn. The `agent-team-review` example checks where the review stands
at the start of each turn and finishes when a reviewer is unavailable.

### Improvement: the stage conversation lives in the Feed

With collaboration on, the **Discussion** tab is gone: your conversation with a
stage's agent is in its Feed. A new **Message** whose recipients include the
stage's agent is posted in that conversation (the others you named join it), so
it keeps everything the Discussion had — **Interrupt agent** (a switch in the
**To** row while the stage is running, chosen per send), the **Not answered**
mark on a post the stage finished without answering, the question in the
agent's next prompt, and safe retries. Replies and messages without the stage
agent go to exactly their recipients as before. `@` also lists **Other stages**.
Conversation bubbles in the stage feed render Markdown. Runs recorded earlier
show their old stage conversation posts, helper results with their evidence
included, as read-only bubbles in journal order, each once. The proposal cards
are removed with the tab; proposals are still recorded. Agents are told their
reply appears in the stage feed. A `team_warning` notice shows in the Full feed
as a warning line.

### Fix: the Feed composer never changes who gets a message

A picked recipient who left the run stays as a chip with the reason and blocks
Send instead of the stage agent taking over. **↩ Reply in conversation** is
addressed to that conversation only: earlier picks wait and picks made during
the reply end with it, and the reply has its own draft, so the text and
`@mentions` you were writing to others come back after it. **×** on a chip removes every mention of that person,
also a full id shown by its alias. A reply ends when its conversation closes. A
recipient shows *Delivered* only after afm actually hands it the message; until
then *Accepted · waiting for an inbox check*. On the server, a conversation you
start from a stage's feed is that feed's own (two feeds writing to the same agent
at once no longer share one), an older conversation of agents you are not a
member of is not reused for your message, and retrying a request id from another
feed is a conflict instead of the first send's receipt (a send recorded before
the feed was kept is retried as before). **Interrupt agent** is reset after a
successful send. The finished stage's agent can be named on purpose again: the
post is recorded in its conversation and reaches the others named, as the
Discussion allowed. Old stage-conversation posts are placed by journal order
(both readers now return the journal `seq`), keep their role and evidence as
tags, and an agent's old answer to your post stays under **Author's work**.
The composer's drafts and picked recipients are kept per stage for the page
session, so the Feed following the run to the next stage no longer drops them; a
composer that appeared before Agent Mesh answered switches to **Message** once
it does (unless you chose a mode or are writing a Revise note); and a hint shows
that **Cmd/Ctrl+Enter** sends, highlighted after a plain Enter. The stage
menu offers **Pause** for a stage in `awaiting_peer` too. A refused stage
conversation post (and any other refused dashboard request) shows the server's
reason instead of a bare status code, and the draft is kept.

### Improvement: the stage Feed composer writes to several people

With Agent Mesh and collaboration on, the stage Feed composer opens in
**Message** mode and is there for any non-script stage while the run is going;
**Revise** is a tab only while the stage takes one (`running`,
`awaiting_approval`, `awaiting_assistants` — the Revise API now accepts
`awaiting_assistants` too). A **To** row shows the recipients as chips: a click
in the People panel adds one, `@handles` typed in the text count, **+** opens the
`@` list, and with nobody named the message goes to the stage's agent if it can
read it. An unknown, ambiguous or unreachable recipient is an error with its
reason, never a silent redirect. One message reaches all recipients through the
new `POST /api/mesh/messages`: the server resolves the names, continues their
open conversation that the stage's feed shows or opens one in the same
operation, and replays the original receipt for a retried request id. Each
recipient gets its own delivery state. **↩ Reply in conversation** is one active
reply, told apart from a Revise reply to a thought; the conversation preview
above the input is gone, since conversations show in the feed. The People panel
has **Add run agent…** and **Attach helper to stage…** side by side.

### Fix: a just-added run agent shows under its name

`POST /api/mesh/attach-and-send` now returns the new participant's roster entry,
so an agent added from the People panel or Team shows and is addressed as
`@alias` at once instead of `@run:t-…` until the next roster poll.

### Improvement: a team review example

`examples/agent-team-review/` shows `team:` at work: two reviewer run agents
from collaboration profiles in the example's `.afm/config.yaml`, and a stage
agent that sends each of them its change with `afm agent send`, waits for both
answers with `afm agent wait --condition reply_to`, fixes the valid findings,
and then passes a `go test` and Codex `verify:` gate. The schema check now also
validates the examples' `.afm/config.yaml` files.

### Improvement: a team of run agents in flow.yaml

A flow can declare its run agents with a top-level `team:` list (`id`,
`profile`, `title`, optional `instruction`). afm adds them in the listed order
before the first stage starts, through the same path as **Add run agent**, so
stage agents can write to them from their first turn; each `@name` is made from
the title, with `-2`, `-3` on a collision. A resumed run reuses the agents it
already added (Ctrl+C and resume never add one twice) and adds only new ids; a
member changed in `flow.yaml` keeps its saved version with a `team_warning`
notice, and a removed one stays until the run ends. With collaboration on, an
unknown profile of a member not added yet stops `afm run` at preflight and fails
`afm validate` (which checks the flow as a fresh run); with collaboration
disabled, afm warns and runs the flow without the team. A member that keeps
losing its `@name` to agents added from the dashboard at the same moment stops
startup instead of being dropped. Request ids starting with `team/` are
reserved for the team: an attach from the dashboard or the API under such an id
is refused, and an older operation under it that the team did not create is
reported instead of being taken for the member's agent. The flow schema covers
the new key.

### Fix: a stage continues when its waits are answered before it exits

A stage agent that registered waits (`afm agent wait` answered `yield`) and got
the answers while its process was still exiting — for example two reviewers'
turn results arriving right after the yield — went to the completion check or
an incomplete-work retry. It now continues in a new turn, exactly once, as if
the answers had arrived after it parked; a yielded wait that was cancelled or
expired meanwhile continues it as a wait that ended without an answer. A wait
that was already answered when it was registered (`ready`) still lets the turn
finish normally. The park records the waits it depends on (`peer_waits`), and
the exit, the live reply paths and recovery after a restart decide the
continuation by the same rule, so a crash right after the park no longer loses
it when one wait was answered by a turn result and another is still open. A
Pause, Continue or Revise that lands while the process is exiting wins: the
stale exit neither parks nor completes the stage (also not the park of the
process that replaced it), a Revise of that turn runs exactly one feedback
turn, and a continuation queued for an earlier park is dropped instead of
resuming the next one. A parked stage (`awaiting_peer`) can be paused through
`POST /api/stages/{id}/pause`; it keeps its waits, and Continue resumes it if
one was answered meanwhile. A stage whose process stopped right after
`afm agent wait` answered `yield`, before the park, is parked on those waits at
the next start instead of rerunning its agent or finishing from a completion
marker.

### Fix: a stage post that mentions a finished agent is refused

A stage post that mentions someone who can no longer read it — a stage or
helper that finished, also after you opened the `@` list — is refused with the
reason, under the same lock that commits the post, instead of being recorded
as sent with an undeliverable receipt. A post to the feed's own finished stage
is still recorded, as before.

### Fix: only a recipient answers a `reply_to` wait

A `reply_to` wait now resolves on a reply from a recipient of the awaited
message. The human takes part in every conversation, and their reply to a
message for a reviewer no longer counts as the reviewer's answer; a reply to a
message addressed to the human still does. New `reply_to` waits carry the rule
(`recipient_reply_only`); a wait from an older journal keeps the old one, so
replaying it resolves its waits exactly as before.

### Fix: the stage Feed with collaboration off

With collaboration off (`AFM_COLLABORATION=0`) the stage **Feed** is the plain
feed again: no **People** panel or 👥 button, no **+ Add agent**, no
conversation chips or bubbles (the dashboard does not request them), and the
composer is the note-to-agent field without the **Message** / **Revise** tabs
or `@` mentions, sending a Revise. Earlier releases showed the composer tabs
whenever Agent Mesh answered, even with collaboration off. The **Team** tab is
unchanged.

### Improvement: a stage's conversations in its feed

The stage **Feed** now shows the stage's conversations between its own events,
in time order, with the same message bubble as Team: author, the command they
run, recipients, time, a quote of the answered message (click it to jump there)
and the **turn result** tag. Chips filter the feed to **All**,
**Conversations** or **Author's work**, with counts; messages addressed to you
stay visible under every filter. **↩ Reply in conversation** fills the composer
with the author's `@handle` and answers in that conversation, and a line such as
*@qa is working* shows who is in a turn now. A conversation belongs to a stage
when it was opened from that stage (recorded as `origin_stage` on
`mesh_thread_opened`) or when the stage's agent or one of its helpers takes part;
conversations from older runs show by their members. The server reads them from
`GET /api/mesh/stages/{id}/messages`; each response carries the messages and
the conversations opened or closed after the client's cursor, so a conversation
closed without a new message shows as closed on the next poll, and a quiet poll
returns nothing.

### Improvement: you are in every new conversation

Conversations agents start with `afm agent send`, board task notices and the
thread where a delegated child's result reaches its parent now include you, so
you can read along and answer there. You do not count toward the 8-agent limit
of a conversation. Agents continue their conversations from before this change
after a resume instead of opening second ones, and their own conversation never
lands in a stage's Discussion. The Team roster no longer lists you twice.

### Improvement: a People panel next to the stage feed

The stage **Feed** now shows who the stage can talk to on the right: this
stage's agent and helpers first, then run agents and the Side agent, then the
other stages in flow order. Each person shows the command they run and, for run
agents and helpers, whether an OS sandbox keeps them read-only; both come from
the server's participant list (`command`, `readonly_enforcement`). A live
agent's guarantee is the one the current environment gives it; the value
recorded when it was added is kept as `admitted_readonly_enforcement`. Clicking
a person puts their `@handle` into the feed composer and addresses them, also
for an agent added a moment ago. Finished participants and script stages (no
agent reads their messages) are listed but cannot be picked; stages that have
not started can.
**+ Add agent** opens the Add run agent dialog. On a narrow window the panel is
a drawer behind the 👥 button.

### Improvement: a run agent's turn result answers the message that woke it

When a run agent finishes a turn, afm posts the result's summary as a reply to
the message that started that turn, in the same conversation, marked with a
**turn result** tag in Team, the feed preview and the Discussion. The reply does
not wake its recipient: it waits for the recipient's next turn, so two agents
cannot keep each other busy with turn results, and it never keeps the run open.
An agent waiting for an answer to that very message is still resumed. The reply
is skipped when the agent already answered the message itself. A reply that
cannot be delivered (closed or full conversation, full inbox, finished
recipient) no longer matters for the turn: the result is recorded and the feed
says why it was not delivered. This also fixes a delegated child that could stay
running when its result could not be mirrored to its parent. Answering a
Discussion post that mentioned the agent clears its **Not answered** mark.
Journals written before this change load unchanged.

### Fix: a paused agent's unread message keeps the run open

A paused agent or helper with work waiting — a message it has not read yet or
a turn it was in — now keeps the run open until you continue or cancel it.
Before, the run could finish with the message never read.

### Fix: processes an agent leaves behind end with its turn

When an agent's turn ends, every background process it started is stopped,
whether the agent succeeded or failed and whether the process still holds the
agent's output or not. afm keeps reading output for as long as it flows, so a
slow consumer no longer loses the agent's last lines; output is cut off only
when a process that left the agent's process group keeps it open, and the agent
log then says so. A large prompt no longer keeps the turn open when a background
process holds the agent's input. Before, such a process could keep the turn
open until the idle timeout or keep changing the project after a failed turn.
Cancelling a run stops an agent's background processes too. A background
process that keeps writing after the agent exits holds the turn open for at most
ten seconds; cancelling, **Pause**, **Revise** or the idle timeout stop it at
once. A single output line longer than 16 MiB is cut there and marked
`…[truncated]` instead of growing afm's memory. In Docker the
container runs with `--init`, so stopped processes do not pile up as zombies,
and agents start in images without `/bin/sh`.

### Fix: the sandbox a helper is told about is the one it runs in

A helper's prompt now states the read-only sandbox of the environment its turn
runs in, not the one it was admitted under: a task admitted on the host and
resumed in a container is no longer told it cannot write. Each turn records
that guarantee (`readonly_enforcement` on the turn's `task_status_changed`),
and People and Team show a finished task with the guarantee its last turn ran
under.

### Fix: turn results no longer push the waking message out of a turn's prompt

A turn's inbox now fills its 64 KiB with the messages an interrupted turn was
handed first, then the messages that wake the agent, and only then turn
results. Before, an idle run agent with many large turn results waiting could
take several turns before your message reached its prompt.

### Fix: the stage feed shows a Discussion post once and counts what it shows

A Discussion post that reached the stage agent no longer appears twice in the
stage feed — once as its message and once as a raw `discussion_message` line;
a post without a message shows as *"You posted in the Discussion"*. The
**Author's work** chip counts the messages addressed to you that it also shows.
**↩ Reply in conversation** is no longer offered on a closed conversation, and
the feed keeps at most the newest 2,000 conversation messages of a stage.

### Fix: picking a second person in People replaces the first

Clicking a person in the stage's People panel while the composer already
addresses someone now replaces that `@handle` instead of adding the new one in
front and leaving the old one in the text, and puts the cursor at the end. A
reply under way stays only when the new person is in that conversation. The
People drawer on a narrow window takes the keyboard focus, keeps **Tab** inside
and gives the focus back when it closes, and a long command chip is shortened
with an ellipsis and a tooltip.

### Fix: a helper turn interrupted after its process ended keeps its messages

A helper's turn input used to live only in `turn-inbox.json`, and the file was
deleted before the turn's result was recorded. If afm stopped in between, the
retried turn lost the messages that had started it. Each turn is now numbered
in the journal with the messages it was handed, before its process starts, and
that input is consumed together with the turn's recorded outcome.
`turn-inbox.json` is kept as a copy. Runs written by an older afm still resume
from that file.

### Fix: secrets no longer leak through helper results, logs and artifact references

Secret values were replaced in message bodies but not everywhere else. They are
now also replaced in message and board artifact references, a helper's title
and instruction, every text field of a helper's result (`result.json` and the
journal), and the helper's own logs (`agent.log`, `agent.jsonl`,
`agent.stderr.log`) and raw answer. A retry of the same request still matches
the stored, redacted copy. A background process left by a helper that holds its
stderr open no longer keeps the turn from ending.

### Improvement: helpers work in the project root and know where the changes are

Helpers and run agents now start in the project root, like the stage agent,
instead of their own scratch directory. Their task context names the project
root, a base revision for `git diff <base>` (the fork point in a worktree,
otherwise `HEAD`), and the scratch directory, which is also passed as
`AFM_SCRATCH_DIR` for notes. The protection of project files depends on the
environment: the host codex adapter is read-only, a Docker run is not. A helper
in the host's read-only sandbox cannot write its scratch directory either; its
prompt says so and asks for notes in its answer. The
collaboration docs list these guarantees. The stage feed now shows *"The
working tree changed during <agent>'s turn"* when a helper turn saw the tree
change.

### Fix: a helper that waits for a colleague no longer fails with protocol_error

A helper or run agent that ends its turn with `afm agent wait` prints no final
answer. afm used to check for the missing answer first and failed the task with
`protocol_error: helper produced no final answer`. Now the wait is recognized
first and the task parks in `waiting_peer` until the reply arrives. A reply that
lands while the agent process is still exiting no longer leaves the task stuck:
it resumes right after it parks.

### Improvement: ask a running stage agent a question from the Discussion tab

The Discussion composer has an **Interrupt agent** switch, shown while the stage
is running and off by default. When it is on and the agent is working, the post
interrupts its current turn. The agent gets the post as a question from the
human, answers it with `afm agent reply` (the answer appears in the Discussion),
and then continues its work. If the agent has not started yet, the question is
in its first prompt. The question stays in the agent's prompts until it replies,
also across a restart, and the post is not treated as a revision of the plan.
Agents are also told to answer every message from the human, even briefly. If a
stage finishes without replying, the post is marked **Not answered** and a feed
notice says so.

### Fix: Revise and Pause no longer race

A Revise (from the feed, a stage button, an accepted proposal or a discussion
question) now applies only if the stage is still in the status it was decided
for, and manual Revise is decided together with the flow review pause. A Pause
that lands first is no longer undone by a Revise moving the stage back to
`revising`. When a Pause wins, an accepted proposal stays accepted and is
delivered later instead of being marked delivered, and a stage button answers
409 instead of reporting success.

### Improvement: `@` mentions in the stage Discussion

Type `@` in the Discussion composer to bring run agents, helpers or other
stages' agents into a post. Agents that have finished are not offered. Mentioned
agents receive the post together with the stage agent. The post shows who it
was addressed to, and their replies to it appear in that stage's Discussion
under their own names. Discussions from earlier runs load unchanged.

### Fix: the feed's conversation preview stays when you erase the mention

In the feed's **Message** mode, erasing the `@name` no longer hides the
conversation above the input. The conversation stays until you pick someone else
or close it with ×. **Reply** on an agent's message addresses its sender again,
so you don't have to retype the mention. A response that arrives after you
switched recipients and back no longer updates the current conversation.

### Fix: agent messages show text, not a raw JSON result

Agents are told that messages they send are plain text, and that the JSON result
object is only for their final turn output. If a message still arrives as that
object, Team, the feed preview and the Discussion show its summary with a
verdict chip (pass, needs changes, inconclusive) instead of the raw JSON; the
original text is under **Raw**. JSON that you write yourself is shown as is.


### Fix: a stage no longer finishes with a teammate's question unread

A stage agent whose turn ended while a message to it was still unread used to go
to `done` with the question unanswered, leaving the asking agent waiting forever
and the run open. Now the stage gets one more turn with the unread messages in
its prompt and a note to answer them before finishing, at most 5 times per
stage. If a stage still finishes with unread messages (the limit was reached, or
the stage failed), a notice lists them, they are marked undeliverable, and the
senders' waits for an answer to them are cancelled and the senders resumed, so
the run can finish. This also holds across a restart and when two recipients of
the same question finish at once, and a new wait for an answer nobody can send
any more is refused.

### Fix: an interrupted run keeps its team's coordination

Stopping `afm run` (Ctrl+C) no longer fails a run agent or helper that was in the
middle of a turn — it is retried when the run resumes — and no longer closes the
agents' pending waits: they stay open and their deadlines keep running after
`afm run` resumes. Ctrl+C prints one line instead of the command's usage text and
exits with code 130. A board task's notices are committed together with the task,
retried requests are answered from what was originally committed, impossible
waits (on a stage that already finished differently, or on the waiter itself)
are refused, every active secret source is redacted, and the human's inbox keeps
the newest 1000 messages.

### Fix: Agent Mesh keeps old runs loadable and accepted work safe

Runs written before a board key was owned by its author alone, or before a
conversation's own message limit applied, load again. A message, attach or
dynamic stage is either accepted before the run decides to finish, and then
handled, or refused with `run_finalizing` — never accepted and dropped. A
`task_result` wait on a run agent resolves on the first result after the wait,
`stage_status` waits resolve, and waits that could never end are refused.
Retrying a request whose response was lost returns its original result. Posting
a board task never fails because of its notices, and a run agent's `@name` is
unique in the run. Secrets from `secrets.env` and live mesh tokens are redacted
like environment secrets, `max_tasks` counts every attached task, and one turn's
inbox is bounded.

### Fix: Team and chat composers never send twice or lose a draft

Resending after a lost response reuses the same request, so it is not duplicated;
editing the text first sends it as a new message. Only the text that was sent is
cleared, a late response never switches you back to a conversation you left, and
polls can no longer show an older state over a newer one. A conversation's default
route skips members who have finished and says so, `@` mentions always address
exactly one participant, the Board badge counts tasks only, and the Team and
composer tabs work with the keyboard.

## 2026-10-18

### Fix: run agents work side by side and answer each message once

Several run agents with the same recipe (for example two reviewers, or QA and
DevOps) now run in parallel under the run's `max_parallel` instead of strictly
one after another. `afm agent inbox` lists only messages the agent has not been
handed yet (`--all` shows the history), so a standing agent no longer answers an
old question on every new turn, and a message that arrives mid-turn is neither
lost nor marked read before the agent sees it. A queued agent with an unread
message keeps the run open; `task_result` waits resolve on a turn's result.
Agent Mesh checks run against the current state, so concurrent sends, waits and
board updates cannot slip past reachability, cycle or limit checks. A board key
can be updated only by its author, board text is redacted like messages, a
thread's own message budget is enforced, and an agent added without a title is
named after its role.

### Improvement: Team shows who is doing what

Run agents and helpers show whether they are working, waiting, idle, paused or
done. Posting a board task can notify the agents (all working ones by default),
and the Board tab counts its tasks. Conversations open at the latest message,
replies quote the message they answer, group conversations show their members'
initials, one-to-one conversations show the person, and finished stages are not
offered for new conversations. Discussion names authors as the roster does, and a
stage added during the run keeps its name in the rail.

### Fix: let agents start conversations and report clear errors

Run agents are standing roles: each new message starts their next turn and they
stay idle (never holding the run open) in between. You can post tasks to the Team
board, and agents report on them under the task. Agents can now message each other
without a pre-made thread: `afm agent send`
reuses or opens the conversation with its recipients, accepts `@name`s, and
returns the `thread_id`; `afm agent reply` and a thread-less `afm agent wait`
work without thread ids. Rejected Agent Mesh requests return a 4xx with the
reason instead of a bare HTTP 500, and unexpected errors are logged. Several run
agents can share a role, an agent added without a first message starts on its
first message, a failed helper shows the actual process error, and in Docker a
helper role's recipe (for example codex) runs the image's binary instead of a
mounted host one.

### Improvement: Team view and chat composers match the prototype

The Team roster lists stages in flow order with live status, avatars, `@name`s
and nested helpers; conversations show who wrote to whom and when, and the
composer stays at the bottom. All chat composers share one send button and input
row, `@` mentions float above the input and pick recipients in Team
conversations, and the roster becomes a drawer on narrow screens. The header
keeps its run metrics readable with long flow descriptions and on phones.

### Improvement: add run-wide Team conversations and agent messaging

The dashboard now has a Team tab with a roster, direct and group conversations,
a shared board, and an activity view. Operators can add a standing run agent from
a configured role. A running stage's Feed composer can send a message to an
existing participant or attach a helper through a preview; its Revise mode keeps
the existing stage-feedback behavior. Agents can read their inbox, send messages,
and wait for replies through the shared Agent Mesh service.

### Fix: keep Team conversations usable across switches and send failures

Switching conversations sends to the selected thread, long conversations load
all message pages, and reselecting a person reuses the existing direct thread.
If the first send fails, the draft and error remain visible for retry; a
successful retry registers the conversation. Team styling now loads correctly,
and incoming message bubbles align to the left.

## 2026-10-17

### Fix: retry agent transport failures with bounded backoff

Agent stderr from the current attempt now contributes to failure classification,
so network errors reported only on stderr can trigger a retry. Recognized rate
limits, server errors, and network failures retain the 15-retry budget; other
agent process failures and idle timeouts get up to 3 retries. A process that
cannot start still fails immediately. Retry delays now double from 5 seconds to
a 60-second cap, with up to 20% subtracted as jitter; notices show the actual
delay. The OpenAI compatibility wrapper now exits on curl failures and non-2xx
HTTP responses instead of reporting an empty success.

### Fix: make stage completion paths explicit and reliable

Agent prompts now include a code-generated completion contract with the absolute
path for `.done` (implementation and review) or `execution_summary.md`
(autonomous), even with custom prompt templates. `AFM_STAGE_DIR` is passed as an
absolute path, and lifecycle hooks receive absolute `AFM_RUN_DIR` and
`AFM_ROOT_DIR` values when set. Missing, empty, and unreadable completion files
now report the path and cause in the completion error.

## 2026-10-16

### Fix: recover valid helper results from malformed answer formatting

afm now gives helpers an explicit JSON output contract and makes one mechanical
repair attempt when an answer fails strict decoding, such as a fenced or
prose-wrapped JSON object. The repaired answer must still pass schema validation;
its verdict is unchanged. The dashboard marks accepted repaired results and adds
a stage-feed warning. For a helper that fails with a protocol error, its task view
can reveal the raw answer when available.

### Improvement: declare stage helpers in flow.yaml

Stages can use `assistants:` to attach configured helper profiles automatically
when execution starts. The field accepts a profile name, an object with optional
title, instruction, mode, and trigger, or a list of both. Attachments survive
retries and recovery without duplication; a new revision can attach a fresh
task. Unknown profiles fail startup, while disabling collaboration skips declared
helpers with a warning.

### Improvement: configured helpers can observe and gate stage completion

Helpers can run once or watch stage output. A watcher configured for stage
completion may run on sufficient output before the stage result is ready; if
still active then, it receives a final turn. Attach helpers after their stage
starts: tasks attached to a `pending` stage remain in `waiting_parent`. Required
helpers hold stage completion until they pass or a human waives them with a
reason. Configured roles can delegate to child helpers when `delegate: true`
and the run's depth and task limits allow it. The Side agent now suggests
configured roles after `@` in the message composer; a mention alone does not
create a task.

### Improvement: review agent proposals in the dashboard

The Discussion tab now shows a stage's pending proposals as proposal cards
(clearly badged "not a user command") above the discussion thread, each with
Accept / Dismiss — the explicit human confirmation step before a supported
proposal applies its change (`/api/stages/{id}/proposals`,
`/api/proposals/{id}/{accept,dismiss}`). The delegation breadcrumb was already
mounted in the helper-task view.

### Improvement: add a dynamic stage from the dashboard

A "+ Stage" button in the stage rail (shown when the add_stage capability is on)
opens a dialog to insert a dynamic `agents: [auto]` stage into the running flow,
with a live `HEAD → preview` of where it lands and what it waits for before
committing (`/api/run/graph/{preview,commit}`). The dashboard now also reads the
`add_stage` capability and `graph_revision` from `/api/status` (previously
unparsed), so the committed stage appears in the rail on the next poll.

### Improvement: stage discussion tab in the dashboard

A "Discussion" workspace tab (shown when collaboration is on) renders a stage's
discussion log and lets the operator append a human message
(`POST /api/stages/{id}/discussion`, observational — never touches the stage
FSM). Previously discussion messages only appeared as terse rows in the event
feed with no way to read the thread or post into it.

### Improvement: helper-task controls (pause/continue/cancel/waive) in the dashboard

The helper-task detail view now has an action bar: pause/continue/cancel a live
task, and waive a required task that will not pass (with a required reason). This
is how an operator unblocks a stage held by a required helper that returned
needs_changes — previously the "blocks stage" state was shown but could only be
resolved over raw HTTP. Buttons are gated by the task's current status; the
server's CAS remains the final authority.

### Improvement: attach a helper to a stage from the dashboard

The stage kebab menu now has an "Attach helper…" item (when collaboration is on
and the stage can still host helpers). It opens a dialog to pick a role, write an
instruction, and choose mode (advisory/required) and trigger, then attaches the
helper via `POST /api/stages/{id}/assistants`. Previously helpers could only be
attached over raw HTTP — there was no entry point in the running dashboard.

### Fix: side-agent context selector no longer shows blank rows

The side-agent conversation's "Context" stage dropdown rendered an empty row for
any stage whose display name was blank. It now falls back to the stage id (the
stage rail already did this; `state.Store.SetStageNames` documents that the UI
must handle empty names).

### Fix: make helper delegation reachable and bound its rejection loop

Recursive helper delegation was unreachable in production: no configured
profile could ever carry the `Delegate` capability (`collaboration.profiles`
had no field for it and the registry is built with no built-in layer), so every
`kind:"delegate"` turn was rejected with "this profile is not permitted to
delegate". A profile now opts in with `delegate: true`
(`config.ProfileConfig.Delegate`), wired through to `assistants.Capabilities`.
Separately, a task whose delegate turn is rejected is requeued with a follow-up
note so the model can react — but a model that ignored the note and re-sent the
same rejected delegate every turn would spin `running`⇄`queued` forever with no
backoff. That loop is now bounded: after three consecutive delegation
rejections the task fails instead of requeueing (the counter resets on any
successful delegation).

## 2026-10-15

### Improvement: one advisory helper-agent, dashboard surface (frontend)

The dashboard can now show a stage's helper tasks and let you open one. The
stage rail gets collapsible child rows under a stage that has attached helper
tasks (own 3s poll of `GET /api/stages/{id}/assistants`, independent of
`/api/status` — the status payload stays as small as before); a collapsed
branch shows a count + attention badge instead of the rows. Selection is a
typed union (`{kind:'stage',...}` / `{kind:'assistant',stageId,taskId}`, not a
concatenated string) so a helper task's completion can never be mistaken for
its root stage finishing, and a manually-opened task — even a completed one —
is never auto-switched away from. Picking a task opens a new `'assistant'`
workspace view (`AssistantTaskView`) with empty/error/completed-result states,
the completed result rendered through the existing safe markdown renderer; a
new skin-agnostic `assistants.css` (imported by all four built-in skins) styles
it with semantic tokens only, distinguishing required/advisory and verdicts by
text/icon, not color alone.

### Improvement: one advisory helper-agent, end to end (backend only)

Backend plumbing for attaching a single one-shot advisory helper agent to a
stage: a shared hardening layer for isolated subprocess runs
(`executor.RunHelperAgent`, same env-filtering/fresh-session discipline as
AI-verify, plus a shared `pkg/jsonstrict` strict-JSON decoder reused by both
verify and the assistants envelope), owner-keyed concurrency so helper tasks
share the command semaphore with stages instead of bypassing `max_parallel`,
task admission/lifecycle (`Attach`/`PauseTask`/`ContinueTask`/`CancelTask`) with
a reproducible server-built context (`ContextVersion`, redacted, byte-capped)
and its own file namespace under `.afm/runs/<run_id>/assistants/<task_id>/`, a
narrow HTTP API (`/api/stages/{id}/assistants`, `/api/assistants/{id}/...`), and
cost attribution (`task_id`/`profile_id`/`root_stage_id` on usage records, with
own/subtree cost computed without double-counting). An advisory helper does not
affect its root stage's status. Now wired into `afm run` itself: with
`collaboration.enabled` and at least one usable profile, `POST /api/stages/{id}/assistants`
attaches a real task and `GET /api/stages/{id}/assistants` / `GET /api/assistants/{id}/events`
read its status and durable history back.

### Improvement: collaboration feature switch and assistant profile registry (backend only)

Added the `collaboration` config block (`collaboration.enabled`/`AFM_COLLABORATION`,
default ON; `collaboration.max_depth` in global/project config and per-flow
`flow.yaml`) and a local assistant-profile registry (`collaboration.profiles`,
builtin → global → project layering, each layer fully replacing a same-id
profile). A profile's command is only considered usable without an unrestricted
agent risk when it has a verifiable read-only guarantee (the codex adapter on the
host, or any command inside a container, which is treated as container-trust
instead). `GET /api/assistant-profiles` and `/api/status`'s
`capabilities.collaboration` expose this for the dashboard.

## 2026-10-14

### Improvement: send file comments to the Side agent without pausing the flow

The Docker file browser now offers **Without pause** when you click a file line
while the flow is running and the Side agent is enabled. Save comments across
lines and files, then use **Send to side agent** to attach them to a chat message.
The comments reach the Side agent when you type and send that message. Drafts stay
in the browser across closing and reopening the file browser, but are cleared by
**Clear**, a page reload, or a run change. The existing paused review-notes
workflow still delivers notes to a chosen stage.

### Improvement: choose a worktree per run and rebuild its memory

`afm run --worktree <name>` enables worktrees for that invocation and uses the
name for the branch, `.worktrees/<name>` directory, and run directory prefix.
`afm memory rebuild --worktree <name>` selects that worktree's completed run and
resolves relative `memory.path` inside it. Pass the flag to rebuild worktree runs
even when the worktree name matches the flow name.

### Fix: focus the Side agent message field on open

Opening the Side agent modal now moves keyboard focus to its message field in
the browser, including after closing and reopening it.

### Improvement: clearer pause toggle in the note composer

The note composer now shows one right-aligned toggle labelled **Hold the agent
while you type**. Its label is clickable, and the separate hint above the input
has been removed. Pausing and resuming behavior is unchanged.

## 2026-10-13

### Improvement: clearer entrance for new feed messages

The newest feed message now slides and fades in over 420 ms with a brief glow in
the active theme's accent color. The glow fades away completely, and reduced-motion
settings make the entrance effectively instant. Older messages do not animate.

### Improvement: file browser shows a worktree flow's committed work ("vs base")

In Docker mode with [per-flow git worktrees](docs/flow-reference.md#per-flow-git-worktrees),
the project file browser now baselines a per-file diff against the worktree branch's
fork point (the merge-base with the main checkout) instead of `HEAD`, so changes the
agent has already committed on the branch stay visible instead of showing an empty
diff. A new **vs base** changed-files view — shown only when the browsed root contains
a linked worktree — lists those committed-on-branch files under `.worktrees/<flow>/`.
A plain (non-worktree) repository is unaffected: it still diffs against `HEAD`.

### Improvement: `verify:` accepts any agent command, not just codex

A `verify:` agent step's `command` can now use a bare `claude`, a `docker.agents`
recipe, or a compatible custom binary instead of only `codex-as-claude`.
Preflight still rejects text-only recipes (`type: openai`, `type: cursor`), which
cannot guarantee the JSON verdict verify needs. A bare `claude` verifier keeps
its Claude credentials; other verifier commands do not inherit them. A
`type: codex` recipe is accepted without Docker autoShim, though afm generates
its adapter wrapper only in Docker autoShim mode. Host `codex-as-claude` uses a
read-only sandbox; inside Docker its wrapper uses full access. afm now emits a
`verify_tree_modified` feed warning when Git fingerprints detect a working-tree
change during any AI verify step. This best-effort warning does not change the verdict or fail
the stage.

### Improvement: fresh author sessions after verify rejection

When a shell or AI verify step rejects an interactive stage, its correction now
starts a new author session by default. The new attempt receives the rejection
details and a digest of answered questions from that phase's dialog history, so
earlier user decisions remain available. Set `verify.fresh_correction: false` in
`config.yaml` or in a stage's `verify: {steps: [...], fresh_correction: false}`
container to keep resuming the prior session. The default is `true`; stage config
overrides project and global config. The dialog digest is included when a retry
starts without resuming and answered dialog history exists.

## 2026-10-12

### Improvement: optional per-flow git worktrees

Flows can run in `<project-root>/.worktrees/<flow-name>` on a branch named after
the flow, keeping stage changes separate from the main checkout while `.afm/`
run state stays in its original location. Opt in with top-level `worktrees: true`
in `flow.yaml`, `AFM_WORKTREES=1`, or `worktrees.enabled: true` in `config.yaml`
(flow > environment > config; off by default). afm reuses an existing matching
worktree, including uncommitted changes, and prepares it on the host for Docker
runs. `afm run --worktree-clear` discards uncommitted changes while keeping branch
commits; `--worktree-clear-force` also recreates the branch from the project
root's current `HEAD`. Both flags start a fresh run. See the
[flow reference](https://github.com/akopichin/afm/blob/main/docs/flow-reference.md#per-flow-git-worktrees).

### Fix: a transient AI-verify crash no longer fails the stage

An AI [`verify:`](https://github.com/akopichin/afm/blob/main/docs/verify.md) step
whose reviewer *process* fails to execute — a flaky infra hiccup rather than a
verdict — is now retried instead of immediately failing the stage. This covers any
non-timeout, non-interrupted process-execution failure: the verifier failing to
launch, its output stream breaking mid-run, or the verifier running and exiting
non-zero. afm retries that step up to 2 times with an 8-second backoff, and the step
passes as soon as a retry succeeds; only after the retries are exhausted is it a
terminal "verify execution failed". The retry budget is fixed and is entirely
separate from the
[correction budget](https://github.com/akopichin/afm/blob/main/docs/verify.md#the-correction-budget-verifymax_failures),
so a crash never consumes a correction. Everything else stays fail-fast (step
timeout, idle-timeout, protocol error, Pause/Revise/cancel, and direct
executor/storage errors are not retried), and the backoff wait is interruptible so
pausing or revising during it is immediate.
Each retry shows a `Verify retry N (step M)` warning line in the
[dashboard](https://github.com/akopichin/afm/blob/main/docs/dashboard.md) Feed
(durable, so late-connecting clients still see it), and a genuine failure now carries
the tail of the verifier's stderr — including the codex adapter dumping its last
output lines on a non-zero exit — so the reported reason shows why the verifier
crashed rather than a bare "verify execution failed".

### Improvement: configure agent reasoning effort

A new `client.reasoning` knob in
[`config.yaml`](https://github.com/akopichin/afm/blob/main/docs/config-reference.md#reasoning-effort)
sets the reasoning (thinking) effort for the default claude client. afm maps the
level — `minimal`, `low`, `medium`, `high`, `xhigh`, or `max` — to claude's
`--effort` flag for the author (stage) agents, the dashboard side agent, the
interactive JSON-repair helper, and `afm memory rebuild`, on the host and in Docker
alike. The independent AI `verify:` reviewer does not receive it. Each level is
clamped to claude's native set (claude has no `minimal`, so `minimal` becomes `low`);
leaving the field empty passes no flag. Non-claude
[Docker autoShim recipes](https://github.com/akopichin/afm/blob/main/docs/docker.md#non-claude-agents-in-docker-autoshim)
take an equivalent per-recipe `reasoning` field, clamped to each family's own control
(`codex` → `model_reasoning_effort`, `openai`/`openai-agent` → `reasoning_effort`,
`claude` → `--effort`; `cursor` has no control and ignores it). The field is not an
enum: an unrecognized value is not rejected by afm's `afm run` preflight — it is
forwarded verbatim and `afm run` prints a one-line startup warning (the provider
backend may still reject it and fail that invocation).

### Fix: stage-rail dots stop blinking green↔amber during normal progress

A stage dot in the [dashboard](https://github.com/akopichin/afm/blob/main/docs/dashboard.md)
stage rail no longer flips between green and amber while the stage is simply making
forward progress. Success-green is now reserved strictly for the terminal `done`
status; every queued or active state (`planning`, `ready`, `running`, `awaiting`,
`revising`, `retrying`, `paused`) uses the active amber color. Previously `planning`
and `ready` were green, so a stage changed color back and forth on its way through
those states, and a queued/active dot could be mistaken for a finished one — now a
`done` dot is the only green one and sits cleanly beside its still-active amber
siblings. A terminal (`done`/`failed`) stage also no longer shows a stale pulsing
`running` verify badge.

### Improvement: single source of truth for stage-dot status colors

The per-status dot color map, previously copy-pasted into every skin
(`graphite`/`coffee`/`goga`/`novacorps`), now lives once in the base token layer and
resolves against each skin's own palette at use-time. Skins only supply the raw
palette; the status→color rule is shared, so the four skins can no longer drift apart.

## 2026-10-11

### Improvement: disable the dashboard side agent with a toggle

The dashboard [side agent](https://github.com/akopichin/afm/blob/main/docs/dashboard.md#assistant-a-free-form-chat-alongside-the-run)
can now be turned off. It stays ON by default; disable it with `side_agent.enabled: false`
in `config.yaml`, `AFM_SIDEAGENT=0` for a single run, or `side_agent: false` at the top
of `flow.yaml`. Precedence is **flow `side_agent` > env `AFM_SIDEAGENT` > config
`side_agent.enabled` > default ON** (mirroring the file-browser toggle). When off, the
manager is never created: the `/api/side-agent*` routes are not registered, the
`side_agent` capability reports `false`, and the header **Side agent** button is hidden.

The dashboard's loopback boundary no longer depends on this (or the file-browser) toggle.
Because the dashboard exposes unauthenticated mutating stage/flow APIs, it now **always**
binds to `127.0.0.1` on a native host and is **always** published loopback-only
(`-p 127.0.0.1:<port>:<port>`) in Docker mode — turning the side agent or file browser off
never widens the publish. Use an SSH tunnel for remote access.

## 2026-10-02

### Improvement: managed browser (Chrome DevTools) for live runs

A stage agent can now drive a real Chrome on the host to run the app it built — click
through it, read the console and network, screenshot it — via a managed `afm_chrome`
MCP ([Chrome DevTools MCP](https://github.com/ChromeDevTools/chrome-devtools-mcp)),
the automated form of a "живой прогон". It works both natively and when afm
re-executes into Docker; afm owns a small host-side helper that lazily launches a
dedicated Chrome per stage (its own profile) and proxies CDP over a token-authenticated
loopback WebSocket — you never start Chrome, enable Remote Login, or open a CDP port.
Enable it with a `browser:` block in `config.yaml` (tri-state `enabled`: omitted =
auto and degrades silently on an unsupported host, `true` = required, `false` = off;
`AFM_BROWSER=1/0` overrides). A stage opts out with `browser: false`. The agent gets
`AFM_BROWSER_APP_PORT`/`AFM_BROWSER_APP_URL` and serves its app there; the bundled
`live-run` skill automates build → run → walk the scenario → capture evidence.
Read-only verify, JSON-fix, and memory agents never receive the browser or its
transport token, parallel stages never share a browser, and the token lives only in
per-call `0600` files (never in argv, the agent env, the claude `.mcp.json`, or
logs). The first release targets
macOS + Docker Desktop + Chrome; cleanup on a hard `SIGKILL` is best-effort (swept on
the next start). See [Managed browser](https://github.com/akopichin/afm/blob/main/docs/browser.md).

### Fix: AI-verify no longer fails on a raw newline in the reviewer's JSON

A codex reviewer that put a multi-line code excerpt into a string field (e.g.
`evidence`) could emit a raw, unescaped newline inside a JSON string literal. The
strict result decoder rejected it — and, worse, reported the lexical error as a
misleading "duplicate key …" because the duplicate-key scan ran first. afm now runs
the structural parse first (so the real "failed to parse …" cause is reported) and,
only for a genuine JSON syntax error, applies a **narrow** repair that escapes raw
control characters (newline/carriage-return/tab) found *inside string literals* and
re-decodes. The repair is deliberately not a general normalizer: it never strips
fences, JSONP wrappers, or comments, and never drops trailing content, so every
other strict guarantee is preserved — duplicate keys, unknown fields, trailing
content, and markdown-fence wrapping are all still rejected. A transient
control-character glitch in a reviewer's output no longer fails a verify gate red.

### Improvement: `verify.review_patience` — break reviewer/author stalemates

An AI verify reviewer runs fresh each round and can keep finding ever-subtler
refinements indefinitely; when the author disagrees and stops editing, the stage
used to burn its correction budget and `fail` over a dispute rather than a real
defect. The new `verify.review_patience` option is an opt-in backstop: when a verify
rejection is the N-th **consecutive** one that left the git working tree **unchanged**
(the author made no edits in response to the review), afm **accepts the stage as
complete** instead of looping to failure — the implementer wins the dispute. The
default is `0` (disabled), so existing flows behave exactly as before. Set it globally
under the top-level `verify:` block in `config.yaml`, or per stage via the container
form of a stage's `verify:` field (`{steps: [...], review_patience: N}`); resolution
is stage > global > default. Guardrails keep it safe: only an AI step's `needs_changes`
with no shell step after it can be accepted — a red `go test` is never accepted this
way; "unchanged" is measured between rejections by fingerprinting HEAD, staged/unstaged
diffs, and each non-ignored untracked file's content (afm's own `.afm/` excluded), so a
change visible between two consecutive rejection snapshots resets the counter (an edit
reverted before the next snapshot, or one confined to gitignored files, is not detected);
if afm cannot prove the tree is unchanged it never accepts on uncertainty; and
for the backstop to engage at all you need `max_failures >= review_patience`. When a
stage is accepted this way the dashboard shows a distinct **accepted (stalemate)**
verify badge so it reads differently from a clean pass.

## 2026-10-01

### Improvement: side agent — a free-form chat in the dashboard

The dashboard now hosts a **side agent**: a large centered modal where you talk
directly to the same agent the flow uses (`client.command`), in the same working
directory and environment as the stages — handy for asking questions or probing the
project without disturbing the run. Open it with the header **Side agent** button or
**Cmd/Ctrl+`** (recognised by physical key, so layout doesn't matter); the header
button lights while a reply is in flight and flags an unseen result that arrived while
the window was closed. The conversation is **fully isolated from the flow**: it keeps
its own journal and cost accounting, is not part of any stage, and never appears in a
stage's Feed, changes a stage's status, or triggers stage timers or lifecycle hooks —
an error in the chat cannot fail a stage. There is one conversation per run and one
request in flight at a time. Once a message is accepted the agent runs under afm's own
lifetime, so closing the window or reloading the page does not interrupt it — only
**Stop**, `Ctrl+C`, or shutdown does. afm assembles the conversation context itself
(rather than the agent's native resume) within an explicit byte budget; exceeding it
is a `context_limit` error that preserves your history and draft rather than silently
dropping older turns. The side agent is available whenever the dashboard is up. Because
it runs an arbitrary agent command with full project access, its endpoints require a
trusted local client: on a native host afm binds the dashboard to `127.0.0.1`, and in
Docker mode the dashboard port is published loopback-only. Remote/authenticated access
is not supported in this version.

### Fix: the side-agent header action now keeps its label on one line

The shared header icon-button rule fixed every action to a 34px square. Unlike the
Files action, the new Side agent action did not override that width, so its label
wrapped and overflowed the button border. The action now expands to its content on
regular screens and collapses to the chat icon at the existing narrow-screen
breakpoint.

### Fix: the side-agent modal now starts hidden and stays closed

The side-agent overlay's base `display: flex` rule overrode the browser's default
styling for the `hidden` attribute. As a result, the modal was painted immediately
even though React correctly considered it closed and marked it `inert`: the close
button, composer, and Send button appeared disabled, and closing with the shortcut
only replayed the exit animation before the inert window became visible again. The
overlay now has an explicit author-level `[hidden] { display: none; }` rule, while the
closing animation remains visible until its normal timeout.

### Improvement: subtle entrance animations in the dashboard

Three dashboard surfaces now animate gently as they appear, so new content reads as
arriving rather than popping in: the **reply-to-thought** quote chip and the
**line-comment** quote mark glow in with a brief accent flash that settles to rest,
and the **newest feed message** slides and fades in — but only when its content
actually differs from the previous last message, so re-renders and autoscroll never
replay it. The two quote glows take their color from the active theme's accent; the
feed message animates with just a small translate and fade that doesn't fight
stick-to-bottom scrolling. All of it honors
`prefers-reduced-motion`: with reduced motion requested the animations collapse to
effectively instant. Presentation only — no change to the event feed, orchestration,
or any stage behavior.

## 2026-09-30

### Improvement: a completed stage's plan and Q&A history are always reachable

A finished (`done`) stage that has a plan or an answered-question history now shows a
contextual detail tab in the workspace, giving you a one-click entry point back into
its **Plan | Dialog** history. Previously such a stage exposed no detail tab once it
completed, so its plan and dialog — though still stored and served — had no way to be
reopened from the dashboard. Selecting the stage from the rail still stays on Feed and
never forces the history open; the history opens only when you click the detail tab
yourself. Stages with no plan and no dialog (for example a bare autonomous stage) get
no tab, as before.

### Fix: codex verify no longer fails inside Docker

The codex-based `verify` gate ran `codex -s read-only`, whose sandbox (bwrap) cannot
create a user namespace inside an unprivileged container — every read-only command
failed with "bwrap: No permissions to create a new namespace", so codex could not
read the plan/diff it was meant to review and the stage failed as inconclusive.
Inside afm's own container (`AFM_IN_DOCKER=1`) the verify adapter now runs codex with
`--dangerously-bypass-approvals-and-sandbox -s danger-full-access` — no sandbox, no
bwrap — matching the trust model of the regular agent path (the container is the
isolation boundary). On the host, codex verify keeps its strong OS-enforced read-only
sandbox unchanged.

### Fix: selecting a stage from Feed no longer jumps into its dialog/plan history

Clicking a stage in the rail while you're on **Feed** now keeps you on Feed instead of
yanking the workspace into that stage's dialog or plan history. Previously a live stage
that merely *had* history — for example a question you'd already answered (its dialog
history persists) — would force the history view open every time you selected it, so
returning to such a stage bounced you onto the old question rather than its Feed. The
stage's plan/dialog is still one click away on the detail tab; a stage that genuinely
needs action still auto-surfaces.

### Fix: attention actions arriving while you type are deferred, not dropped

When a stage started waiting for you (a question, approval, pause, or failure) while
the dashboard was temporarily not allowed to steal focus — you were typing in a note
field, an overlay was open, or a **Pause on focus** operation was mid-flight — the
action used to be marked as already-seen on that first status snapshot and would
never auto-open afterwards, even though its tab kept glowing. Such an action is now
**deferred**: it glows as a beacon immediately and opens automatically the moment the
suppression lifts (you blur the field or close the overlay), provided it's still
current. Separately, focusing a non-text input — notably the **Pause on focus**
checkbox — no longer counts as typing, so a question arriving in that moment opens
right away instead of being suppressed.

## 2026-09-29

### Improvement: "Pause on focus" — freeze a stage while you write a note

The Feed note composer gains a **Pause on focus** toggle. With it on, clicking into
the note field pauses the running stage so the agent can't finish before you're done
typing; a banner shows the stage is on hold. **Send** resumes the stage and delivers
your note in one step, **Resume now** (or leaving the field empty) un-pauses without
sending, and turning the toggle off restores the previous behavior. The preference
persists across sessions. It reuses the existing pause and note-delivery paths — no
new orchestrator machinery — and only the stage you're writing to is paused; other
running stages keep going.

### Improvement: afm version pinned to the bottom of the stage rail

The dashboard now shows the running afm version (for example `afm v1.1.28`) as a
quiet monospace line hard-pinned to the bottom-left corner of the stage rail, so
the current version is always in view. The stage list scrolls above it; the
footer never scrolls away. The version is the same string `afm --version` prints
(`dev` for plain local builds, the git tag for releases) and is delivered on
`GET /api/status`. To keep the footer pinned, the stage list now scrolls inside
its own region rather than the whole rail panel.

### Fix: consistent Q&A on completed and restored non-interactive stages

A completed non-interactive stage that afm auto-answered (for example a planning
stage with `auto_approve`) now shows both the question and the automatic answer
in the Feed, and each opens the full dialog history. Previously only the answer
appeared and neither row was navigable. The auto-answer row is rendered as a
system message (distinct from a human reply) and carries the question text and a
`dialog` marker so it stays navigable after a page reload and after an afm
restart, restored purely from persisted HTTP history. Technical repair notices
for malformed question files stay non-navigable and are never collapsed with real
answers. Live and replayed events dedupe by content (type, stage, phase, id,
answer), so the same Q&A never appears twice, and stage filtering keeps an early
stage's Q&A visible even under more than 10,000 notices from other stages.

### Improvement: deeper event feed

Raise the per-stage feed cap from 200 to 2000 events and the global (Full feed)
cap from 1000 to 10000, on both the backend replay and the frontend buffers. The
per-phase log read window grows from 1200 to 2400 lines so a single stage's feed
can actually fill to its new 2000 cap. Questions and answers on completed stages
stay visible as long as they fall within the (now much larger) per-stage window.

## 2026-09-25

### Improvement: vendored Go dependencies

Check the Go dependencies into `vendor/` so a clone can build and test the Go
code without downloading modules. Regenerate the tree with `make vendor` after
dependency changes.

### Improvement: distinct feed bubbles in the Goga skin

Give agent and user messages their own surfaces in both color modes, so grouped
messages remain visually separate from the feed canvas and command rows.

### Fix: run timers stop at the durable completion boundary

Persist run start and terminal events in `events.jsonl` and expose `run_status`
and `ended_at` through the dashboard status API. Elapsed now stops at the actual
run end, including after the dashboard server closes, and resumes from the
accumulated active runtime rather than including downtime. Idle and Backoff close
their open intervals on terminal events and resume from a new anchor. A failed
blocking hook counts as Idle. All live timers follow fresh HTTP status: a
WebSocket disconnect alone does not stop them, while an unavailable or stale
status endpoint freezes them.

Serialize startup recovery's status read with Continue so a stage resumed
during startup cannot spawn the same agent twice.

### Fix: large requests in OpenAI-compatible adapters

Pass prompts, image payloads, conversation history and responses through files
or stdin instead of process arguments. Large inputs and growing tool histories
no longer fail with `Argument list too long` in Balian/Qwen and other
OpenAI-compatible agents. Generated Bash commands also run from files so large
file-writing commands do not hit the same limit.
Preserve UTF-8 text across large SSE responses and tool calls when using jq 1.7.

### Fix: large agent stream events no longer fail a stage

Read agent stdout and saved stream-json logs without a fixed per-line scanner
limit. A large image or tool result can now be followed by normal agent events
instead of ending the stage with `bufio.Scanner: token too long`.

### Fix: working agent CLI versions in the ARM64 runtime image

Pin Claude Code 2.1.212 and Codex 0.155.1. Newer CLI versions crashed on
Linux ARM64 before an agent could start; both pinned versions passed a live
container smoke check.

### Improvement: simpler run setup and shared stage dispatch

Normal scheduling, retry and recovery share stage preparation, execution-track
selection and completion probes. The ready-stage launch owns dependency and
review-pause checks and the durable start transition. Recovery retains its
verification gates and before-hook behavior.

Run setup is split into environment preparation, lifecycle hooks, workspace and
dashboard startup, with explicit cleanup. Interactive flags are normalized before
creating the orchestrator. Dashboard configuration uses one `StageConfig` per
stage, and best-effort notices share one live/persisted publication path.

Dashboard stage selection, review-note polling and file/diff loading now live in
focused React hooks. Historical comments have been shortened to current contracts.

### Fix: retry with a cached plan respects dependencies

Retrying a failed stage with an existing `plan.md` now waits for its dependencies
to finish, including when `eager_planning` is enabled. Previously, this retry
path could start implementation while a dependency was still running or failed.

### Fix: dependent interactive stages without a plan

Interactive stages that use their description as the initial task now prepare
the same `plan.md` whether their dependencies finish during the run or were already
complete at startup.

### Fix: stale file reloads after returning to the same preview

A late Reload response is discarded after switching files or preview tabs, even
when the user returns to the original file before that response arrives.

## 2026-09-24

### Fix: file-browser comment form layout in CSS

Opening a line comment while the flow is paused now spans the editor across
the file row using CSS, replacing the React inline-style workaround. A wildcard
path inside a CSS comment prematurely closed the comment, causing browsers to
discard the form's layout rule entirely. The comment is corrected and the grid
placement, text wrapping, and gutter spacing now apply normally.

### Improvement: token-only accounting display with an opt-in money toggle

Cost accounting has always recorded both tokens and an estimated dollar cost,
but the display now separates the two. A new `accounting.show_money` switch
controls whether the monetary (`$`) figures are shown; tokens are shown
regardless. It defaults to **off**, so out of the box afm surfaces token usage
without ever putting a list-price estimate on screen — the estimate is only a
qualifier some deployments would rather not show. Collection into
`usage.jsonl` is untouched either way; this is presentation only.

- **New `accounting.show_money`** (bool, default `false`) plus the environment
  variable `AFM_ACCOUNTING_SHOW_MONEY`. Priority is **env > config > off**, the
  same shape as `AFM_ACCOUNTING`.
- **Dashboard.** A new **Est. tokens** header tile (compact `1.2M`/`345K`
  format) shows whenever accounting is supported, placed before Est. cost. The
  **Est. cost** tile, the Cost tab's `Cost` column, and the per-stage rail's
  `$` figure all appear only when `show_money` is on.
- **CLI.** With money off, `afm check` drops its `EST. COST` column but keeps
  `TOKENS`/`CACHE`, and `afm report` omits every `$`/Est. Cost figure while
  still printing all token output.

### Improvement: configurable verify correction budget (`verify.max_failures`)

The number of verify rejections (`needs_changes`) an author is allowed to
correct before the stage fails is now configurable. It was previously
hardcoded to a single corrective attempt (sharing the `attempt == 0` retry
slot); the new budget makes that count explicit and independent.

- **`verify.max_failures`** — `N` = the number of author corrections allowed.
  **Default 1** (unchanged behavior); `0` is strict (the first rejection fails
  with no correction); `3` allows up to three corrections and fails on the
  fourth rejection. A negative value is a load-time error.
- **Global** via a top-level `verify:` block in `config.yaml`; **per-stage**
  via a new object form of the stage's `verify:` field —
  `verify: { steps: [ ...step objects... ], max_failures: N }`. The existing
  scalar / single-object / list forms are unchanged and do not carry
  `max_failures` (they fall back to the global config). Resolution is
  **stage > global > default 1**.
- **Only real verify rejections consume the budget** — an AI `needs_changes`
  or a shell step's non-zero exit. A verifier *execution* failure (unreachable/
  broken verifier) still fails the stage immediately. Transport/rate-limit
  retries and plan-incomplete retries are counted separately and do not draw
  from the verify budget (nor vice versa).
- The counter is in-memory and resets on resume, and verify corrections still
  ride the overall retry loop — so the effective ceiling is
  `min(N, MaxRetries=15)`.

## 2026-09-23

### Fix: per-stage Feed no longer goes empty on old completed stages

The Feed tab used to be backed by a single flow-wide list capped at the last
200 events. On a long run with many stages, later activity would push an
earlier stage's events entirely out of that window, so clicking back into an
already-completed stage showed an empty feed. Feed is now scoped to the
selected stage (`GET /api/events?stage=<id>`), each stage keeping its own
last-200 window reconstructed regardless of what else has happened in the
flow — a completed stage always shows its own history.

- **The `This stage | All` toggle is gone.** It existed to work around the old
  flat cap; Feed always shows the selected stage now, with nothing to switch.
- **New `Full feed` tab**, pinned to the far right of the tab row, shows the
  whole flow's last 1000 events across every stage — for the cross-stage view
  the removed toggle used to provide.
- **The AI-verify stage badge is now durable.** It used to be derived from the
  same capped event window and could quietly age out along with everything
  else; it's computed server-side from `notices.jsonl` and served as a field
  on `/api/status`, so it stays visible for the life of the stage.

### Improvement: script/hook stderr and failure reasons are visible in the feed

`script:` stages and `script_before`/`script_after` hooks used to only stream
stdout to the dashboard feed — stderr was captured to disk but invisible
live, and a failure showed only as a bare `→ failed` status transition with no
indication of why.

- **stderr now streams to the feed too**, rendered distinctly from stdout —
  each stderr line is a warning-toned `[hook:stderr] <line>` row.
- **A failed `script:` stage now gets a dedicated `script failed: <reason>`
  row** (red), with a fenced tail of its stderr attached, right in the feed.
- **A failed `script_before`/`script_after` hook's existing `hook_failed`
  notice now carries a stderr tail** alongside the error, the same way.
- The tail is bounded (last 20 lines / 4 KiB); the full stderr output still
  lives on disk at `<stage>/<phase>.stderr.log`.

## 2026-09-22

### Fix: pending stages no longer open an empty plan in the dashboard

Clicking a stage that has not started yet now keeps the workspace on Feed instead
of opening a detail tab with `No plan yet`. Script stages likewise do not expose a
plan panel while running or finished; failed and paused stages still show the
panel when it contains Retry or Continue actions.

Completed stages also stay on Feed when clicked; their read-only history is not
opened automatically. Dialog history is collapsed by default while an active
question is present, leaving the current question visible; with no active
question, the full history remains expanded.

### Improvement: codex adapter streams live into the dashboard feed

`scripts/codex-as-claude.sh` (the bundled codex→claude adapter) now streams in
its normal mode: every codex `item.completed` becomes its own Claude event the
moment it arrives — thoughts (`agent_message`/`reasoning` → text) and Bash tool
rows — so the dashboard feed shows codex working as it goes, instead of one
aggregate blob at the very end.

- **File edits surface as Bash rows.** codex edits files through bash commands,
  so they appear as Bash rows in the feed (there are no separate Edit rows).
  With `CODEX_VERBOSE=1` a Bash row is followed by a text block carrying the
  command's output.
- **Verify mode (`CODEX_VERIFY=1`) is unchanged.** Everything still aggregates
  into one final answer — the strict JSON decoder (`DecodeModelResult`) expects
  a single document, not a stream of phrases and tool rows.
- Usage accounting, exit-code propagation, and model resolution are untouched
  (the terminal `result` line keeps the same contract).

## 2026-09-21

### Improvement: automatic container detection (no `AFM_IN_DOCKER` required)

afm previously knew it was running inside a container **only** from the
`AFM_IN_DOCKER=1` env var it sets on its own re-exec. If someone dropped afm into
their **own** container without that variable, afm didn't realize it was
containerized and — with Docker mode configured — would try to launch a nested
Docker container. It now auto-detects containment by the conventional marker
files `/.dockerenv` (Docker) and `/run/.containerenv` (Podman) and runs natively
instead. See [Docker mode](https://akopichin.github.io/afm/docker/).

- **Auto-detect wins over config.** Inside any detected container the Docker
  re-exec is suppressed even with an explicit `docker.enabled: true` /
  `AFM_USE_DOCKER=1` — the same effect `AFM_IN_DOCKER=1` always had, now extended
  to foreign containers. Browser auto-open is likewise skipped in any container.
- **Two distinct signals, not one.** The generic "am I in a container?" check
  (marker file or env) governs only the re-exec guard and browser skip. The
  transport-dependent features that exist only in afm's **own** managed container
  — autoShim wrappers, lifecycle-hook transport secrets, the file-root manifest,
  the verify preflight — stay keyed strictly to `AFM_IN_DOCKER=1`, because a
  foreign container has none of that transport. autoShim recipes therefore do
  **not** generate wrappers in a foreign container (that combination was already
  broken — it attempted docker-in-docker); install the agent binaries in your own
  image instead.
- In a manual `docker run`, passing `-e AFM_IN_DOCKER=1` is now optional for
  recursion prevention (afm detects the marker either way); afm's official image
  still sets it.

## 2026-09-20

### Feature: AI-verify — an independent verification gate

A stage can now declare `verify:` as an object or an ordered list, not just the
legacy shell-command string: a step is either a plain shell command (unchanged
behavior) or a dedicated **read-only AI reviewer** that checks the stage's result
and returns a strict `pass`/`needs_changes`/`inconclusive` verdict with concrete
findings, instead of freeform text. See [AI-verify](https://akopichin.github.io/afm/verify/).

- **Three YAML forms.** `verify: "cmd"` (scalar, unchanged), `verify: {run: ...}` /
  `verify: {command: ..., prompt: ...}` (one step), or an ordered list of steps
  run fail-fast — the first failing step stops the sequence, and after a
  correction the whole list re-runs from the start.
- **Codex-only in v1.** An AI step's `command` resolves through the same
  command/recipe mechanism as `stage.command`, but only a **codex** adapter is a
  supported verify agent — it's the only one with a real, enforced read-only mode
  (host: `command: codex-as-claude`; Docker autoShim: a `type: codex` recipe).
  Any other alias is rejected at preflight, before the flow starts.
- **Outcomes.** `pass` moves on; `needs_changes` (≥1 blocking finding) gives the
  author one corrective retry (same shared `attempt == 0` budget shell-verify
  already used) with the report injected into its prompt; `inconclusive`/a
  protocol error/timeout/non-zero exit is a diagnosable "verify execution
  failed" that does **not** re-run the author automatically.
- **Reports** persist under `<stageDir>/verify/<verification-id>/` (manifest,
  full `report.md`, per-step logs/results); active machine feedback lives in a
  separate `verify/feedback.md`, never mixed with the human `feedback.md`. The
  dashboard Feed shows each step's start/outcome with a "Show full report" link
  and cost — no new stage status, no new progress bar.

**Behavior change — `agents: [auto]` stages now actually run `verify`.** Before
this release, a declared `verify` on an autonomous stage silently never ran
(autonomous completion only checked for `execution_summary.md`). An existing
`[auto]` + `verify` flow can start failing after upgrading, where it previously
never checked anything — review such stages before upgrading. Rolling back to an
older afm binary while `flow.yaml` still uses the new object/list `verify` form
**fails to parse**, it does not silently fall back to the old scalar-only
behavior; existing `verify/` report directories on disk are untouched by a
rollback.

**v1 limitations:** only the codex adapter is supported for AI verify; shell
verify still runs with CWD `"."` (the afm-root), not `flow.root_dir` (a
compatibility gap for split Docker deployments, tracked as a follow-up); the
correction budget is the existing shared retry counter, not an independently
guaranteed "one review round" per stage.

## 2026-09-19

### Feature: per-element line comments on plans and questions

Plan (and dialog-question) review comments now anchor to the **sub-element** you
click — an individual list item, table row, heading, paragraph, or code block —
instead of only the whole top-level markdown block, while the markdown still renders
correctly (lists/tables/blockquotes/code no longer flatten). See
[Inline plan comments](https://akopichin.github.io/afm/dashboard/#inline-plan-comments).

- **Anchored renderer.** A dedicated markdown-it instance parses the document once
  (global `token.map`) and annotates sub-elements with `data-line`; collisions on one
  source line resolve to the outermost element, and each anchored element gets a unique
  start line. Fenced/indented code is wrapped so the whole block is one target.
- **Interaction.** Hover highlights the element; click (or Enter on the focused
  element) opens a comment form; a roving-tabindex keyboard model (↑/↓ + Enter) keeps
  list/table semantics intact (no role overrides). The `## Assumptions` /
  `## Acceptance Criteria` sections are collapsible via real `aria-expanded` buttons.
- **State model.** Comment state lives in a keyed document-owner component, so a plan
  revision (or a new question) resets it atomically; forms/indicators are ordinary
  React nodes (siblings marked `data-comment-ui`), never invalid DOM nested inside a
  `<p>`/`<tr>`. The agent contract is unchanged — feedback is still `Line N: <text>`.

### Feature: agent-produced images in the feed

An agent can now show you an image it made — a chart, rendered diagram, screenshot,
or downloaded file — inline in the dashboard **Feed**. See
[Images in the feed](https://akopichin.github.io/afm/dashboard/#images-in-the-feed-agent--you).

- **Contract (in the system prompt).** The agent writes the image atomically to
  `$AFM_STAGE_DIR/artifacts/<name>` (temp file → `rename`) and prints
  `[AFM image: <name>]` on its own line. `<name>` matches `[A-Za-z0-9._-]+` and ends
  in `.png`/`.jpg`/`.jpeg`/`.gif`. Any agent can do this — no per-flow config.
- **Serving.** `GET /api/stages/<id>/artifacts/<name>` serves the file read-only from
  that stage's artifact directory, addressed by stage + opaque name (never a
  client-supplied path). Access is fd-sandboxed (`os.OpenRoot`, TOCTOU-free), the
  format is confirmed by decoding the header (PNG/JPEG/GIF only — no SVG), size is
  capped at 10 MiB and dimensions at 8192 px, and the response carries an `ETag`
  with `Cache-Control: no-cache` so an overwritten name (retry/revision) is
  revalidated rather than served stale.
- **Frontend.** The Feed segments each message by standalone markers and renders a
  same-origin `<img>` whose `src` it builds itself from the stage id + name (no agent
  string reaches the attribute). A short backoff retry covers a live publish race.
- **Exfiltration closed.** External markdown images in agent text
  (`![](https://…)`) are no longer fetched: the shared markdown renderer drops
  off-origin `<img>` (keeping the alt text), and the dashboard document now ships a
  `Content-Security-Policy` (`img-src 'self' data:`, `connect-src 'self' ws: wss:`,
  hashed inline script) as defense-in-depth.

## 2026-09-18

### Feature: lifecycle hooks — observer commands for flow/stage events

A new `hooks:` field (global/project config, flow root, or per-stage) declares
**observer** commands that afm runs on flow/stage lifecycle events — for
notifications, metrics, or external status updates. Unlike `script_before`/
`script_after`, a lifecycle hook never touches the FSM: a failed hook is logged
and surfaced in the dashboard, and the flow continues. See
[Lifecycle hooks](https://akopichin.github.io/afm/lifecycle-hooks/).

- **Events & scope.** `events: all` or a list, minus `skip_events`. A public
  catalog of 27 events (flow, stage, and script boundaries) — raw FSM names are
  never exposed. Global/project/flow hooks see all stages; a stage hook sees only
  its own. Layers merge by `id` (`global < project < flow < stage`).
- **Payload.** The event is delivered as JSON on stdin (`schema_version: 1`,
  stable `event_id`) plus scalar `AFM_*` environment variables; the command runs
  via `sh -c` in the effective `flow.root_dir`. Per-hook `timeout`/`retries`;
  one hook's calls are sequential, different hooks run in parallel; logs at
  `.afm/runs/<run-id>/hooks/<hook-id>.log`.
- **Secrets (`env:`).** A hook's `env` map injects secrets by reference —
  `file:PATH` or `env:NAME` (from `secrets.env` layers: project > global >
  process env). Resolved once before the flow starts (fail-fast, error names the
  hook/variable but never the value). By default the hook process gets a minimal
  environment (`inherit_env: true` for the full one); resolved secret values are
  `[REDACTED]` in logs/errors and never written to the payload, event log, or
  command arguments.
- **Docker.** Secrets are resolved on the host and passed into the container via
  transient env vars (no secret-file mount, nothing in `docker run` argv);
  in-container they're consumed and unset so agents don't inherit them.
- **Delivery is live best-effort** (durable at-least-once redelivery after a
  crash is planned but not yet shipped).

## 2026-09-17

### Change: the Feed/Log toggle is gone — the Feed is the only workspace view

The right-hand workspace used to carry a **Feed / Log** segmented control: *Feed* is the
messenger view of the real event log, *Log* was a raw dump of the selected stage's
`<phase>.log` files. The Log view is removed — the agent's thoughts/narrative
(`agent_action` with `tool="text"`) already render as prose **in the Feed**, driven by
events, so the separate raw-log mode was redundant.

- **Frontend:** dropped `useFeedMode` (`afm-feed-mode`), `useStageLog`, the `LogEntry`
  type, the Feed/Log buttons and the `<pre>` log branch in `FeedWorkspace`. The Feed now
  renders unconditionally; the only control left is the **This stage | All** scope switch
  (`useFeedScope`), shown when a stage is selected. Deleted `base/log-panel.css` and its
  `@import` from every skin.
- **Backend:** removed the `GET /api/stages/{id}/log` handler and its route. The raw
  `<phase>.log` files on disk are untouched — they still feed the event stream; only the
  HTTP endpoint that served them verbatim is gone.

### Feature: syntax highlighting for YAML, Markdown and Bash in the file browser

The Docker file browser now highlights **yaml**, **markdown** and **bash** in addition
to the existing go / ts / js / python. `detectLanguage` maps `.yaml`/`.yml`,
`.md`/`.markdown` and `.sh`/`.bash` to the matching highlight.js grammar, and the
frontend registers the three new grammars (seven total, still `highlight.js/lib/core`
so the bundle stays lean).

- **Theme-aware, no new hljs theme.** Added tokens `hljs-section`/`hljs-link` (Markdown
  headings and links) and `hljs-code`/`hljs-variable` (Markdown inline code, Bash `$var`)
  to the existing semantic palette, so highlighting stays readable in every skin ×
  light/dark.
- Known limitation: Markdown's embedded XML and YAML's ERB (Ruby) sub-languages stay
  safely escaped but unhighlighted — those grammars aren't registered.

### Change: a spinner replaces the "…" cost-estimate placeholder in the stage rail

While an active stage's first cost estimate is still pending, the stage rail used to
show a `…`, which read like truncated text. It's now a small, theme-aware spinner sitting
in the same cost slot — it inherits the rail's `--cost-rail` colour (so it matches every
skin), respects `prefers-reduced-motion` (a static ring), and stays hidden from screen
readers while the "Estimated cost pending" sentence still reaches them.

## 2026-09-16

### Feature: agent prose stands out from command rows in the feed

The feed now distinguishes the agent's **prose** (its narration — the `text`
actions it emits between tool calls) from the mechanical **command rows**
(`Bash: …`, `Read: …`). Prose renders at full brightness, medium weight, a touch
larger, with a thin accent bar down its left edge — reading as the agent's
"voice" — while command rows are quieter: muted, monospace, on a subtle chip.

- **Theme-correct across every skin.** The accent bar uses the solid per-skin
  `--accent-primary` (so graphite is blue, novacorps gold, coffee amber) rather
  than a shared RGB that only graphite overrides.
- **Accessible everywhere.** The muted command text is driven by a new
  `--feed-command` token that stays ≥ 4.5:1 (WCAG AA for 12.5px) in all
  skins × light/dark — defaulting to `--text-muted` where that already passes
  (graphite/goga) and overridden with an AA-tuned tone where `--ink-dim` fell
  short (novacorps dark/light, coffee light), mirroring the `--cost-rail`
  precedent. Verified across all eight skin × theme combinations.
- Presentation-only (CSS): it targets only the agent side
  (`data-actor="agent"` prose), so user notes/answers, dialog rows, and status
  lines are untouched.

### Feature: messenger-style note composer in the feed

Sending a note to a live agent moved from the stage kebab (⋮) menu into a
**messenger-style composer pinned to the bottom of the feed**, matching the
chat-like feel of the redesigned dashboard. When a stage is actively `running`
(and is not a `script:` stage), its **Feed** tab shows a note input at the
bottom — a growing textarea, an **Attach** button (paste/upload an image, or, in
Docker mode, reference a project file), and a round send button. Send with the
button or **Cmd/Ctrl+Enter** (plain Enter inserts a newline).

**Delivery is the existing revise path — no new machinery.** The composer calls
the same `POST /api/stages/{id}/revise` used before: the agent finishes its
current step, receives a graceful SIGINT, and restarts the same phase
(planning/implementation/review/autonomous) with your note folded into its
`feedback.md` context. The stage flips through `revising` and back to `running`
on its way to `done`.

**The note shows up in the feed as a right-side bubble** carrying its text —
like a dialog answer, but **not clickable** (it's a record of what you sent, not
a link). This rides a new `agent_note` feed event, published live on the UI bus
**and** persisted to `notices.jsonl`, so it survives a reload or an afm restart.
Each note carries a unique id (the revise transition's sequence number) so the
live event and its replayed copy reconcile without collapsing two distinct notes
that happen to share the same text.

**Reliability details.** `Revise` now reports whether the transition was
actually applied: a no-op revise (the stage left the `running`/`awaiting_approval`
window, or lost a concurrent CAS) returns **HTTP 409** and emits **no** feed
bubble, instead of silently claiming success — and the composer keeps your typed
text so you can retry. A revise against a `running` **script** stage is rejected
with **HTTP 400** (a script has no live agent to interrupt).

**Kebab changes.** The "Add note for agent" item was **removed** from the kebab
for `running` and `awaiting_approval` stages (that job now belongs to the feed
composer). The kebab still hosts stage **buttons**, **Pause**, and — unchanged —
the **pre-note** item ("Add note (before start)") for `pending` stages, so you
can still queue a note for a stage that hasn't started yet. At the
`awaiting_approval` checkpoint you keep redirecting a stage with inline plan
comments + "Send revision".

Design/spec: `docs/superpowers/specs/2026-09-16-feed-note-composer-design.md`.

## 2026-09-15

### Feature: token & cost accounting

afm now records the token usage of every agent invocation and turns it into an
**estimated** dollar cost, surfaced across the CLI and the dashboard. Nothing here is
an invoice — it's a transparent, reproducible **list-price estimate** computed from
the tokens afm actually observed and the rates it knows about (a Claude Max / Codex
subscription, credits, and gateway markups are all invisible to afm). See the full
model in [Cost accounting](https://akopichin.github.io/afm/accounting/).

**How it's collected.** Each agent process ends its stream-json output with a terminal
`result` line carrying a usage object; afm reads exactly that line (never the streaming
`assistant` messages, which would double-count), normalizes the many provider shapes
(Anthropic exclusive-input, OpenAI/Codex inclusive-input, Chat Completions) into one
`Tokens` shape, prices it per category, and appends one record to a **separate**
`.afm/runs/<run>/usage.jsonl` — deliberately not `events.jsonl`, so the reliability
core is untouched. A usage-store failure never affects the run.

**Pricing.** A small built-in rate table covers a conservative set of models; anything
else (an internal model, a renamed SKU, a channel billed differently) gets a
`pricing:` override in `config.yaml`, merged category-by-category onto any matching
builtin. An invocation is priced only if every token category it used resolves to a
rate — a missing category makes the invocation `unpriced`, never a silent `$0`. An
explicit `0` rate is a real "this category is free". Coverage is reported as
`full` / `partial` (`$X+`) / `none` (`—`) from invocation counts, never from money.

**Where cost shows up.**

- **`afm check`** — adds `TOKENS` / `CACHE` / `EST. COST` columns and a `TOTAL` line,
  with a coverage note (`2 unmetered, 1 unpriced`) when the total isn't `full`.
- **`afm report [run]`** — a full markdown report: per-stage token/cost table, a
  `Run overhead` section, a grand total, and a coverage/pricing appendix. A missing
  `usage.jsonl` still renders the stage table; a corrupt one renders a self-contained
  degraded report and exits non-zero.
- **Dashboard** — an **Est. cost** header tile, a permanent **Cost** tab (per-stage /
  overhead / total, each row expandable into a token-mix breakdown), and a quiet
  per-stage figure in the stage rail. All three totals are computed from the same
  `pkg/accounting` helpers, so they're byte-identical for the same run.

**Turning the display off.** `accounting: { enabled: false }` in `config.yaml` — or
`AFM_ACCOUNTING=0` — hides cost everywhere (dashboard tile/tab/rail, `afm check`
columns, `afm report`). It's a **display switch only**: `usage.jsonl` keeps being
collected, so the data is still there and `AFM_ACCOUNTING=1 afm report` shows past
runs on demand. Priority is env `AFM_ACCOUNTING` > config > default on (mirroring
`AFM_FILE_BROWSER`); in Docker mode the env is forwarded into the container.

## 2026-09-11 — v1.0.0

### The dashboard, redesigned

afm 1.0.0 ships a from-the-ground-up redesign of the web dashboard. The old three-column resizable layout (plan / dialog / event-feed all competing for space) and the bottom progress footer are gone. In their place: a calm **stage rail** on the left and a single **tabbed workspace** on the right. Everything below is presentation — the orchestrator, flow format, FSM, and every HTTP/WS API are unchanged, so existing flows and integrations keep working as-is.

**A single workspace instead of three panels.** The right side is one workspace with a permanent **Feed** tab plus one **contextual** tab. Feed is a messenger-style view of the *real* event log across all stages (agent messages on the left, your input on the right, tool actions as compact rows) with a Feed/Log toggle and independent stick-to-bottom. When a stage needs you, the contextual tab becomes an **Approval / Question / Paused / Failed / Hook-failed** tab that fills the whole area — a plan to review or a question to answer is never squeezed next to a history panel again. A per-stage **Plan | Dialog** switch reaches both artifacts of a finished stage.

**Attention that can't get lost.** A queue (in server topological order) drives the workspace: a new pending action auto-opens **once** (suppressed while you're typing or have an overlay open — it only glows, never steals focus), advances to the next item when you resolve one, and returns to Feed when the queue empties. Pending work that isn't on screen shows as a separate **glowing beacon tab** with a count and prev/next navigation, so it stays discoverable from Feed or while browsing history — without disguising history as attention. Desktop notifications, the header dot, favicon pulse, and title flash all track global unresolved attention (including repeat questions from the same stage).

**graphite is the new default theme** — material hierarchy on a cool graphite canvas, indigo interaction accent, mint success, amber attention, in light and dark. `theme: coffee` still works as a deprecation alias that normalizes to graphite. `goga` (QArium teal/blue) and `novacorps` are unchanged. A semantic token layer means every theme × light/dark adapts for free.

**The stage rail is a resizable vertical timeline.** Numbered status nodes, human-readable status lines, run progress in the rail head, and a **draggable divider** to make the rail wider/narrower (small centered grip on hover, default 300px, remembered across reloads, double-click to reset). Run metrics (Started / Elapsed / Idle / Backoff) moved into the header.

**Responsive & accessible.** Below 900px the rail becomes a slide-over drawer (☰ toggle, scrim, Escape, focus management, `inert` when closed so it's out of the tab order); the header actions collapse to icons and the run metrics fold into a "⋯" popover. Stage rows are real keyboard-focusable buttons, the Files overlay traps focus on a visible control and restores it on close, and the graphite palette meets AA contrast for small secondary text. `Cmd/Ctrl+Enter` submits from every input (answer, plan/question comment, agent note, review note).

**Attachments & the Docker file browser.** The paperclip on comment/answer/note fields is now a menu with two explicit paths — *Choose project file…* (Docker file browser) and *Upload image…* (works in host mode too); a failed upload stays as a retryable chip with a visible reason. In Docker, the project file browser gets a mobile tree slide-over, focus management, and a shortcut in the overlay header back to a waiting question/approval so an action is never hidden behind Files.

## 2026-09-10

### Feature: `afm memory rebuild` — backfill agent memory from a run that already finished

The agent-memory write chain used to run only live, right after each stage during `afm run`. The new `afm memory rebuild [flow.yaml]` command runs the **same** distill pipeline **offline** against the session logs of a run that already completed — so you can turn `memory`/`reflect` on for a flow you'd already been running and distill everything it taught you, regenerate memory after editing the prompt templates, or recover from a failed/aborted live reflection. It uses your **current** `flow.yaml` and **current** prompts against the **historical** logs — the whole point of backfill.

```bash
afm memory rebuild                     # latest completed run of the flow in .afm/flows
afm memory rebuild flow.yaml           # explicit flow file
afm memory rebuild --run my-flow-20260910-153000-ab12   # a specific historical run
afm memory rebuild --dry-run           # show the diff for every target, write nothing, never commit
afm memory rebuild --force-reflect     # regenerate every reflect_dataset.yaml from raw logs
afm memory rebuild --commit            # force a git commit of changed memory files (overrides flow.yaml)
afm memory rebuild --no-commit         # force NO commit (overrides memory.commit: true)
```

**Run selection is completed-only and exact-stage-set: newest wins, which can mean an older run.** Without `--run`, afm scans the flow's runs newest-first and picks the first that is fully `done` **and** whose stage set exactly matches the current flow's stage IDs. A newer completed run whose topology has since drifted (a stage renamed/added/removed) is **silently skipped**, not an error — the resolver keeps looking at older runs, so the command may analyze a substantially older run than your most recent one (the chosen run id is printed to stdout and recorded in the attempt manifest). This is deliberate: erroring on every flow edit would block the exact backfill the command exists for. An explicit `--run` bypasses the filter and is checked independently — a stage-set mismatch there is a hard error (sorted missing/extra lists) and a not-fully-`done` run is rejected. A run currently held by a live `afm run` (its `.lock` is taken) is refused immediately — rebuild never analyzes changing logs.

**Dataset reuse keeps it cheap.** Each write-reflect stage's `reflect_dataset.yaml` under `<runDir>/<stageID>/` is the reusable, expensive artifact of the reflect step. If a valid one already exists (from a prior live run or a prior rebuild), rebuild reuses it and skips re-running the reflect agent for that stage; `--force-reflect` discards it and regenerates from the stage's raw source inventory (agent logs, `plan.md`/`execution_summary.md`, dialog/prenote/feedback files).

**The historical run is never mutated — this is the load-bearing guarantee.** Rebuild reads the run's `events.jsonl` and stage directories **read-only**: it never appends an event, never touches `state.json`, never changes that run's FSM status or notices. Only files under the memory directory (and the rebuild's own audit workspace) are ever written. It takes two locks, in order: the run's own lock first (the same lock `afm run` holds while live — a busy lock means "still active", so rebuild refuses), then, only for the short finalize/promote/commit window, the shared memory-directory lock (`~/.afm/locks/memory-<sha256>.lock`) — the same lock a live `afm run` writing memory takes, so an offline rebuild and a concurrent live run can never clobber each other's `memory.md`.

**Reliability & audit.** The write is transactional: agents write to a **staging** copy, the pipeline computes a real diff, and only changed targets are durably promoted (fsync + rename) — a failure or Ctrl-C before promotion leaves the real memory files untouched. `--dry-run` runs the full capture+distill so the printed diff is accurate but never writes a target, never creates the memory directory, and never commits. Every invocation (dry-run included) leaves a fresh, never-reused attempt directory `<runDir>/memory-rebuild/<attempt-id>/` with the staged datasets, per-target distill artifacts, and a `manifest.json` recording full provenance (run/flow/prompt SHA-256, per-target/per-dataset results) and a lifecycle status (`running` → `capturing` → `distilling` → `promoting` → `awaiting_commit`/`published` → `completed`, or `dry_run`/`failed`/`cancelled`); an interrupted attempt is closed out to `failed`/`cancelled` on the next read and stale in-progress attempts are cleaned up automatically. Unlike the best-effort live path, the explicit command is **strict** — any failure returns a non-zero exit. `--commit` scopes the commit to the changed memory files only (never a broad `git add .`) and refuses if the memory directory already has unrelated staged changes; it never pushes.

**Works in Docker mode** exactly like `afm run`: if Docker is enabled, rebuild re-execs into the container (mounting only the memory-agent command — no dashboard, browser, or file-browser), and an external absolute `memory.path` reachable only through a read-only mount is rejected up front with a clear message.

**Breaking change — path-safety validation in `flow.yaml`.** `ParseFile` (so both `afm run` and `afm memory rebuild`) now rejects flows with unsafe path components, since stage IDs and `reflect.file` become on-disk paths: a stage `id` containing `/`, `\`, `.`/`..`, or NUL is a parse error; a `reflect.file` that isn't a local relative path (escapes via `..` or is absolute) is a parse error; and a `reflect.file` resolving to exactly `memory.md` (colliding with the project-wide file) is a parse error. Rename any offending id/file.

Internals: the memory engine moved into a new reusable `pkg/memorypipeline` (a two-phase Capture/Finalize pipeline shared by the live orchestrator and the offline command), with read-only run selection/locking in `pkg/state`, durable atomic writes and path-scoped commits in `pkg/memory`, and the CLI/Docker/root-dir plumbing in `cmd/afm`. See AGENTS.md for the architecture.

## 2026-09-09

### Feature: review notes — pause the whole flow to comment on files (Docker mode)

The Docker project file browser gained a review workflow: pause the **entire flow**, annotate project source line by line, and hand the collected notes to a stage of your choice, which resumes with them in its context. It builds on the existing file browser and is Docker-only (a plain host run doesn't expose it).

**The cycle.** Click a line of any file in the browser while the flow is running — a confirm asks whether to pause the flow for notes. Confirming enters **review mode**: a top banner appears, every currently-active agent stage is gracefully paused (SIGINT), and new stages are held from starting (scripts and already-finished stages are left alone). Write a comment on the line — it saves immediately, the line gets a marker dot, and the banner shows a running note count. Add as many notes as you want across lines and files; each is anchored to `(file, line)` plus the file's content hash, so drift between capture and delivery is flagged to the agent. **Send notes** opens a modal that lists every note grouped by file (edit/delete individually) and asks for a **target stage**, then either **Inject** — render the notes into that stage's `feedback.md` exactly once and resume the flow (the target restarts with the notes; every other paused stage continues) — or **Cancel** — discard the notes and resume unchanged.

**Reliability is part of the feature.** The pause/notes/resume round is a durable transaction: the hold and the collected notes live on disk, so an `afm` restart mid-review re-establishes review mode, and a resume interrupted by a crash finishes on the next start (feedback is re-delivered idempotently, owners are re-spawned exactly once — including a stage caught in retry backoff). Durable cleanup is fail-closed: if deleting the notes/marker fails, the round stays "active" rather than being declared done with stale state left behind, and an un-recoverable (corrupt) resume leaves a durable poison breadcrumb that keeps the run held for manual recovery across any number of restarts. While a review round is open, every ordinary control (approve / retry / continue / dialog-answer) returns `409 flow_paused` so nothing races the review — and a dialog answer submitted in that window is rolled back cleanly (no orphaned answer, no phantom history entry). Notes are bounded (per-note length, note count, rendered-feedback size, request-body size) so even a local dashboard can't be turned into an OOM.

Backend: content-anchored `review-notes.json` + a durable `notes-pause.json` marker, notes CRUD under `GET/POST/PUT/DELETE /api/flow/notes` (optimistic-concurrency `rev`, content-hash staleness checks with machine-readable error codes), and `POST /api/flow/{pause,notes/inject,notes/cancel}`; `/api/status` reports the flow-wide `flow_pause_state`. Frontend: line-anchored comments in the file viewer (with a pause-gate confirm on the first note, and saved notes re-hydrated when you reopen a file), a full-width review banner, and the review-notes modal with per-file grouping and stage picker.

## 2026-09-04

### Feature: file browser — "changed files" view (All / Unstaged / vs HEAD)

The Docker project file browser's left panel gained a tools toolbar at the top with a three-way view switch, so you can jump from the full source tree straight to just the files that changed — without hunting through the tree:

- **All** — the existing lazy source tree (unchanged default).
- **Unstaged** — a flat list of files that differ from the index (`git diff`, working tree vs index), plus untracked files as *added*.
- **vs HEAD** — a flat list of files that differ from the last commit (`git diff HEAD`, working tree vs HEAD), plus untracked files as *added*.

Untracked (new) files show up in **both** changed views — afm agents create files constantly, and you want to see them. The two modes only diverge when someone has staged edits (`git add`): a fully-staged file is absent from **Unstaged** (working tree matches the index) but present in **vs HEAD**. The name **Unstaged** describes the baseline precisely (staged edits are still uncommitted, but are deliberately excluded from working-tree-vs-index); a tooltip on each mode spells out the baseline and notes that untracked files are included.

Each row carries a status badge — **M**(odified) / **A**(dded) / **D**(eleted) — where the letter, not just the color, is the signal, and the status word is exposed to screen readers. A selectable file opens on click (the right pane's **DIFF** tab still shows `HEAD → current file`) and can be checkbox-selected to insert `[AFM file: …]` references, exactly like the tree. Deleted files are shown as a muted, non-clickable marker row (there is nothing on disk to open or reference). The search box is hidden in the changed views (it searches the tree) and returns in **All**; a **Refresh** button re-fetches on demand (no background git polling). The list scrolls within the modal and adapts to every skin × light/dark.

Backend: a new read-only, security-hardened `GET /api/files/changed?root&mode=index|head` (`workspace.FS.Changes`) that runs git only against the verified in-root `--git-dir`/`--work-tree`, with a sanitized environment (ambient `GIT_*` selectors stripped so nothing can redirect git at a foreign index/object store), treats every git-emitted path as untrusted (UTF-8 + path validation, and selectability decided by a real `openat2`+`fstat`, never by git's status letter), bounds its work (per-process byte cap, entry cap, per-path syscalls bounded to the capped survivors, cancellation on request close), and distinguishes a genuinely unborn repo from a corrupt HEAD. Like the rest of the browser it is Docker-only and returns `404` on a plain host run.

## 2026-09-03

### Feature: Docker project file browser — read-only source tree, diffs and file references in the dashboard

In Docker mode the dashboard can show a folder button that opens a read-only project file browser: browse the source tree, view files with syntax highlighting, see a per-file `HEAD → working tree` diff, and insert references to selected files into a plan or question review comment — the agent receives the exact container path and reads the file itself. The whole feature is **Docker-only** (it needs the host launcher's mount manifest) and **strictly read-only** (no create/edit/rename/delete from the dashboard). On a plain host run it is entirely absent: `/api/files/*` returns `404`, the capability is off, and no button renders.

**It is OFF by default — opt in** with `docker.file_browser.enabled: true` in the config, or with the env var `AFM_FILE_BROWSER=1` (accepts `1`/`true`/`0`/`false`). The env var takes **priority over the config** in both directions: `AFM_FILE_BROWSER=1` force-enables even when the config disables it, `AFM_FILE_BROWSER=0` force-disables even when the config enables it (empty/unset → the config decides). The decision is made host-side before Docker re-exec, so it also governs whether the browseable-roots manifest is forwarded into the container at all.

```yaml
docker:
  enabled: true
  file_browser:
    enabled: true            # opt-in; OFF by default (env AFM_FILE_BROWSER overrides this)
  extra_mounts:
    - path: ../shared-contracts
      name: contracts         # optional UI label; default = basename(path)
      browse: true            # a source mount — VISIBLE in the file browser (read-only)
    - path: ~/.ai-free
      browse: false           # credential mount — mounted to the agent, NOT browseable
    - ~/.legacy-agent          # legacy scalar form still works = browse:false (stays private)
```

**What it does**

- **Lazy source tree** of the project mount plus any `extra_mounts` explicitly opted in with `browse: true`; directories expand on demand, listings paginate, and `.git`/`.afm` are hidden.
- **Syntax highlighting** for Go, TypeScript/TSX, JavaScript/JSX and Python via `highlight.js/lib/core` (only those four grammars are bundled); everything else renders as escaped plain text. Highlighting is theme-aware — token colors map to the dashboard palette, so it adapts to every skin (base/coffee/goga/novacorps) and to light/dark mode.
- **`HEAD → working tree` diff** per file: tracked files show staged+unstaged changes together, untracked files render as fully added, a clean file returns an empty diff, and a live `modifiedAt` + **Reload** button let you re-check a file an agent is editing under you (a `304` keeps the current content with no flicker).
- **File references**, not content copies: selecting one or more files inserts a `[AFM file: "<absolute container path>"]` marker (the path is JSON-encoded, so quotes/backslashes/newlines are safe) into a plan or pending-question comment. It rides the existing `revise`/`dialog-answer` chains — no new event types, no bytes copied into `feedback.md`; the agent opens the path with its own tools.

**Security is part of the feature, not a follow-up**

- **Manifest allowlist is the only source of roots.** The host launcher — the single place that knows every mount's real container target — emits a versioned, base64 manifest of browseable roots (`AFM_DOCKER_FILE_ROOTS`); the server never accepts an absolute path over HTTP, only `root=<opaque-id>&path=<relative>`. Credential mounts and legacy scalar `extra_mounts` are never in the manifest, so an afm upgrade never silently exposes a token directory.
- **Kernel-enforced containment.** Every path open goes through Linux `openat2` with `RESOLVE_BENEATH | RESOLVE_NO_MAGICLINKS | RESOLVE_NO_SYMLINKS` — no check-then-open, no symlink escape, no `..` traversal. On a kernel too old for `openat2` (< 5.6) the feature degrades off rather than falling back to anything weaker.
- **Loopback-only dashboard when the browser is on.** With the file browser enabled the Docker dashboard port is published on `127.0.0.1` instead of `0.0.0.0`, so the code the browser can read isn't reachable from other hosts on the LAN. Because the browser is OFF by default, this only affects runs that explicitly opted in (config `enabled: true` or `AFM_FILE_BROWSER=1`) — plain Docker runs keep the previous `0.0.0.0` publish behavior. If you opt in but still need LAN access to the dashboard, use an SSH tunnel.
- **Bounded and shell-free.** File content is capped at 2 MiB and diffs at 4 MiB; git is invoked without a shell, with a 3 s timeout, reading only the `HEAD` blob from a verified in-root git dir. Error bodies carry a fixed code, never an absolute path or raw git stderr; source is served with `X-Content-Type-Options: nosniff` and rendered through exactly one `dangerouslySetInnerHTML` fed only by highlight.js output (no XSS, no Markdown path for file content).

**Hardening from an external review (5 P1 + 5 P2, each verified then fixed with a regression test)**

- **`docker.file_browser.enabled` is now honored through config merge** — `mergeFile` dropped `FileBrowser.Enabled`, so a per-layer override (e.g. a project `enabled: true` on top of a global default) was silently lost. Now every config layer's setting survives the merge.
- **Diff can no longer read a git object store outside the allowlist.** A `.git` symlink or gitfile (`gitdir: /outside`, exactly how worktrees/submodules work) let `git -C` follow it out of the mount. `.git` is now located through the secure fd (a symlink `.git` is refused structurally), the resolved git dir must live inside the root, and git runs with an explicit `--git-dir` (no `-C` re-discovery). Reproduced before the fix; closed after.
- **Diff can no longer OOM the process.** The `HEAD` baseline is size-checked (`cat-file -s`) before it's read, and an oversize baseline skips the in-memory diff entirely instead of buffering hundreds of MB and truncating afterward.
- **FIFO/socket/device files can no longer wedge a handler.** Reads open with `O_NONBLOCK` and require a regular file, so opening a FIFO returns `not_found` instead of blocking a goroutine forever; special files are non-selectable in the tree. Directory scans are bounded by a hard entry cap.
- **The capability flag now hides the comment picker too** — previously it gated only the header button, so a host run still showed "Attach project file" in comments and hit the disabled API. The gate is centralized in the browser provider; an in-flight file-reference request is generation-guarded so a stale response can't restore a selection after a run change, submit, or file switch. Frontend fixes also closed a root-switch tree race and made a failed "Load more" retryable.

**Verified live** (a local image built from the branch, a real Docker container, a real browser via Chrome DevTools): the dashboard published on `127.0.0.1:<port>`, `capability.file_browser` was true, `/api/files/roots` listed the project and the `browse:true` neighbor but **not** the legacy-scalar credential mount, the tree hid `.git`/`.afm`, Go/TS/JS/Python rendered with highlighting, the `HEAD → working tree` diff showed a modified file's added line and marked an untracked file `added`, `../credential` traversal returned `400` and a `.git` segment `404`, the `modifiedAt`/Reload UI rendered, and a file reference selected through the browser picker reached `feedback.md` (`revision 1`) as an absolute container path through the real revise chain. The Linux-only secure-filesystem tests (openat2 traversal/symlink rejection, `.git` symlink/gitfile refusal, oversize-baseline bound, FIFO non-hang, bounded scan, real `git` diff) were run in a Linux container and all pass. `make lint` (0 issues), `make build`, `go test ./...` (all packages, `-race`, no data races), and the dashboard suite (`vitest` + `tsc --noEmit`) are all green. Spec: `docs/superpowers/specs/2026-09-03-docker-project-file-browser-design.md`; plan: `docs/superpowers/plans/2026-09-03-docker-project-file-browser.md`. Docs: README "Project File Browser (Docker mode)" and `config.example.yaml`.

## 2026-09-02

### Fix: reliability audit — 13 races, hangs and durability gaps

An external reliability audit surfaced 13 findings across the orchestrator↔UI boundary, the file-based dialog protocol, and CI. Each was verified against the code before fixing; every fix ships with a regression test that was confirmed to fail when the fix is reverted. Grouped by area below.

**Orchestrator FSM races (Pause/Continue/Retry/complete)**

- **`completeStage` no longer runs side effects when the `EvComplete` CAS is lost.** It previously ignored the `Trigger(EvComplete)` result and unconditionally ran the after-hook, reflection and unblock cascade — so a `Pause`/`Revise` landing between the status read and the transition still fired all of them on a stage that never completed. Worse, it leaked `pendingAfterHooks`: `maybeRunAfterHook` incremented the counter, but `SpawnAgent`'s `shouldRun` skip dropped the decrementing callback on a now-paused stage, so `shouldExit()` never returned true and the run couldn't exit. Both `completeStage` (`orchestrator.go`) and `approveStage`'s planning-only branch (`control_api.go`) now gate every side effect on a successful `EvComplete` — and since a `done` stage can't be paused, the after-hook callback (and its decrement) is now guaranteed to run.
- **Pause→Continue during `script_before` no longer double-launches the stage.** `script_before` runs without an interrupt channel, so a `Pause` could succeed while it was still executing; by the time the hook returned, `Continue` had already spawned the agent independently (`resumeStageAtStatus`), and the hook goroutine — seeing status back at `running` (the ABA `running→paused→running`) — launched a second agent. A per-stage `pauseGen` generation counter (bumped by every `Pause`) is now captured before the hook and re-checked after: any pause during the hook makes `withBeforeHook` abdicate `mainFn`, leaving the single relaunch to `Continue`. This is strictly stronger than the old `currentStatus == paused` check, which the ABA slipped past.
- **Two concurrent `Retry` requests can no longer corrupt an already-restarted run.** `retryStage` cleared the interactive session/`.jsonl` *before* the `EvManualRetry` CAS, so the retry that lost the CAS could still wipe the freshly-created session of the one that won. Cleanup now runs *after* the CAS — only the winner clears.

**File-based dialog protocol (hangs)**

- **Reusing a question id after it was answered no longer hangs an interactive stage.** When an agent removed `answer.json` and rewrote `question.json` with a new question under the same id, the UI kept showing the old *answered* question with no input box. `ReadDialog` (`pkg/mcp/dialog.go`) now re-opens the entry when a fresh question arrives over a complete Q+A pair (adopts the new text, drops the stale answer), and `pollQuestions` re-appends the reused question to `dialog.jsonl` once the prior incarnation is answered — so the entry renders as pending again.
- **A question whose filename id differs from its JSON-body id no longer hangs forever.** `FindUnansweredQuestions` returned the id from the JSON body but checked the answer path by filename; the answer then landed at a path the agent never polled. The **filename id is now authoritative** (it's what the agent's polling loop and the answer-existence check both key off).

**Metrics & dashboard**

- **`STARTED`/`ELAPSED` survive an afm restart/resume.** `NewRunState` stamps `StartedAt = time.Now()`, and log replay restored stage statuses and idle/backoff accumulators but not the start time — so a resumed run's `STARTED` jumped to the moment of restart. `parseEventLog` (`pkg/state/state.go`) now restores `StartedAt` from the first logged event's timestamp; a fresh run's empty log leaves it at ≈Open time as before.
- **`DialogChannel` no longer applies stale `/dialog` responses.** With a 2 s poll and overlapping in-flight requests, an older (pre-answer) response resolving after a newer (answered) one re-opened an already-answered question. A request-generation guard (the same pattern `useStatus` already uses) now applies only the latest response; and a transient fetch error returns `null` (not `[]`), so a single failed poll no longer wipes the visible dialog.
- **Dialog actions can't double-submit and no longer hide errors (finding #8).** The SEND button and options disable while a POST is in flight (a second click used to fire a duplicate the server 409s), "✓ Sent" shows only after success, and a failed submit surfaces a visible, retryable error instead of an unhandled promise rejection.
- **Event-feed rows use stable, unique React keys (finding #12).** The old `${timestamp}-${type}` key collided for several same-type events accepted in the same millisecond (duplicate-key warning, unstable DOM reuse). Keys are now occurrence-disambiguated (`seq` when present, else `timestamp|type|stageId` + `#N`).
- **`GET /log` is tail-capped (finding #10).** The endpoint concatenated every phase log in full and the UI re-fetched and re-parsed it every 3 s, so cost grew unbounded with run length. The response is now capped to the last 1 MB (trimmed to a line boundary, with a truncation marker).
- **Pre-note save is race-honest (finding #9).** `POST /note` re-checks the stage status after writing `prenote.md`; if the stage started between the `pending` check and the write (so the note won't reach the first prompt), it returns `409` instead of a silent `200`.

**Durability & CI**

- **`hook_pending.json` is written atomically (finding #11).** It used a bare `os.WriteFile` with the error ignored; a crash or torn write left an after-hook (which never touches the FSM) with no recoverable Retry/Skip decision. It now writes via temp + fsync + rename + parent-dir fsync, and write errors are logged.
- **CI now runs the UI and SDK test suites (finding #13).** `make build` (a `vite build`) exercised neither Vitest nor `tsc --noEmit`, and SDK tests lived only in un-invoked Make targets — UI/SDK regressions could reach `main` on green CI. The `validate` job now runs `make web-test`, `make web-typecheck` and `make sdk-test` (new Makefile targets for the first two).

- **Verified live** (native build of the branch, docker disabled so the real current source runs, mock agent, real dashboard via Chrome DevTools): a 4-stage flow (planning+auto-approve+hooks → script → autonomous → interactive) ran clean to all-done with hook/script markers written; Pause→Continue during a long `script_before` produced `running→paused→running→done` with the agent launched **exactly once**; a reused question id re-rendered with an input box (not stuck on the answered one); a filename/JSON id mismatch was auto-answered at the filename path and completed; and a kill-mid-run restart resumed the same run with `STARTED` preserved. Tests: `pkg/orchestrator` (completeStage lost-CAS + counter-leak, pause-during-before-hook single-launch, retry lost-CAS, hook_pending round-trip), `pkg/mcp` (reused-id re-open, filename-id authoritative), `pkg/state` (StartedAt restored from first event), `pkg/server` (log tail-cap), `DialogChannel.test.tsx`/`EventFeedPanel.test.tsx` (stale-response guard, error-keeps-history, no double-submit, error surfaced, unique feed keys). `go build ./...`, `pkg/orchestrator`/`pkg/state`/`pkg/mcp`/`pkg/server` `-race`, `golangci-lint` (0 issues), 282 UI tests + typecheck, and `make sdk-test` all green.

## 2026-08-31

### Feature: agent-memory read/write control — `memory.mode` + `memory_use`

Agent memory (v3) previously injected the shared `memory.md` into **every** stage automatically and always rewrote it at end of run. Two new knobs make reading and writing independently controllable — and turn injection into an explicit opt-in.

```yaml
memory:
  path: docs/memory
  mode: rw          # lifecycle of the shared memory.md: r / w / rw (default rw)
  memory_use: true  # do stages READ memory at all? (default false → opt-in)
stages:
  - id: build
    reflect: { file: build.md, mode: rw }   # this stage's OWN file: r / w / rw
  - id: audit
    memory_use: false                        # opt THIS stage out of reading memory
```

- **`memory.mode` (`r`/`w`/`rw`, default `rw`)** governs the **shared `memory.md`**: `r` = read-only (injected into prompts, never rewritten), `w` = write-only (updated by the end-of-run pass, never injected), `rw` = both. `runEndOfRunMemory` now distills into `memory.md` only when the mode allows writing — with `mode: r` a hand-curated project memory is never overwritten, while per-stage `reflect` files are still written during the run.
- **`memory.memory_use` (global, default `false`) + per-stage `memory_use` (`*bool` override, unset = inherit).** This is the master switch for **reading**: a stage is injected memory only if it participates (`stage.memory_use ?? memory.memory_use`). Off by default — you opt in globally or per stage. It does **not** affect writing.
- **Two independent mode axes:** `memory.mode` controls the shared `memory.md`; `reflect.mode` (unchanged) controls a stage's OWN file; `memory_use` is the per-stage read master switch. Reading a stage's own file still additionally requires `reflect.mode` `r`/`rw`; `mode: w` writes it without reading it back.
- **Gates in code:** `memoryBlockForStage` (`memory_inject.go`) applies the participation gate (`MemoryConfig.UseFor`) then `CanReadProject()` for `memory.md`; `runEndOfRunMemory` (`reflection.go`) applies `CanWriteProject()`. `flow.MemoryConfig.Mode`/`MemoryUse` + `flow.Stage.MemoryUse *bool`, defaulted/validated in `ParseFile` (`memory.mode` must be `r`/`w`/`rw`).
- Verified live on real `claude` agents across two runs: with `memory.mode: r` + global `memory_use: true`, the seeded `memory.md` was injected into a plain stage and a `reflect: rw` stage but **not** into a stage overriding `memory_use: false`, and end-of-run left the seeded `memory.md` untouched while the stage's own file was written; with `memory.mode: w`, `memory.md` was **not** injected but was merged/rewritten by the end-of-run chain (preserving the existing seeded pattern). Tests: `pkg/flow` (mode/use helpers, parse defaults, per-stage override, invalid-mode validation), `pkg/orchestrator` (participation-off/override/write-only-hides read gates, read-only-skips-write end-of-run gate); `go build ./...` + `pkg/flow`/`pkg/orchestrator` `-race` + `golangci-lint` green. Docs: README "Agent Memory" (full read/write model + tables) and AGENTS.md.

## 2026-08-28

### Feature: agent memory v3 (directory + pattern chain)

A live run under v2 showed the structured YAML store (`evidence`/`confirm_count`/`first_seen`/`last_seen` per finding, `pkg/memory.Finding`/`Store`/`Reconcile`/`Evict`) was more machinery than the actual payoff justified — metadata nobody read, a two-agent reflect→consolidator pipeline that couldn't be inspected by eye, and per-stage relevance retrieval solving a scale problem that never materialized (the stores stayed small). v3 throws out the structured store entirely and replaces it with a **directory of plain Markdown rules files**, produced by a fixed, auditable chain of prompts.

- **`memory.path` is now a directory**, not a file. `flow.MemoryConfig{Path, MaxRules, Commit}` — the project-wide file is always `<path>/memory.md`, fixed name, cross-run. `max_findings`/`retrieval_threshold`/`core_confirm_count`/`final_reflect`/`project_file` are all **removed**; the end-of-run pass now always runs unconditionally once memory is enabled and at least one stage left a dataset.
- **Per-stage opt-in is an object, not a bool.** `reflect: { file: build.md, mode: rw }` — `mode` (`r`/`w`/`rw`, default `rw`) independently controls whether the stage's own file is written and/or injected back into it, so a downstream stage can read an upstream stage's file (`mode: r`) via `depends_on` without running its own write chain.
- **A five-step chain, not two agents.** **reflect** (RL-style dataset, same P1 exclude-list for afm/agent-protocol mechanics kept from v2) → **aggregate** (mutually-exclusive numbered pattern list) → **prioritize** (High/Medium/Low, all three tiers mandatory) → **code select-High** (`memory.SelectHigh`, deterministic, no LLM) → **update** (merges High patterns into the target file, caps at `max_rules` dropping Low first, rewrites `# Project rules` / `## Pattern` Markdown with priority encoded only by block order). Runs once per reflecting stage into its own file, and once more at end-of-run over every stage's dataset into `memory.md`.
- **`pkg/memory` shrank to pure path/parse helpers + git.** `ProjectFile`/`StageFile`/`AtomicWrite` (`paths.go`), `SelectHigh` (`selecthigh.go`), `Commit(dir, message)` (`commit.go` — `-- .`-scoped `git add`+`diff --cached`+`commit`, no push, only if there are staged changes under that directory). The entire structured-store core (`Finding`/`Store`/`Reconcile`/`Evict`/`Load`/`Save`/relevance `Select`/`Render`) is deleted.
- **`commit: true`** git-commits the memory directory at end of run with a fixed message, best-effort, never pushes.
- The scheduling/lifecycle envelope is unchanged from v2: `maybeRunReflection` triggered from `completeStage` after the unblock cascade, background via `SpawnDetached`, serialized by `reflectMu`, `pendingReflections` gates `shouldExit`, never touches the FSM, `reflect_failed` notice on any step failure.
- Tests: `pkg/flow` (`reflect{file,mode}` parsing/defaults/validation), `pkg/memory` (path resolution, `SelectHigh` parsing tolerant of the prioritize format, `Commit` against a temp git repo including the unrelated-staged-file scoping regression, atomic writes), `pkg/orchestrator`'s `TestMaybeRunReflection_*`/`TestEndOfRunMemory_*` (kept-envelope regressions, mode gating, script-stage skip, commit-on-enable) plus `TestIntegration_MemoryV3_{PipelineWritesStageFile,PointerReachesLaterStagePrompt}` (full reflect→aggregate→prioritize→update chain writes `reflect_dataset.yaml`/`patterns.md`/`prioritized.md`/`high.md` plus the stage's own Markdown file, then the end-of-run pass writes `memory.md` and its pointer reaches a later stage's actual built prompt via `memoryBlockForStage`+`prompts.Build`); `go build ./...` and the targeted `-race` runs green.
- Spec: `docs/superpowers/specs/2026-08-28-agent-memory-v3-design.md` (supersedes v2's storage/pipeline layer, keeps its scheduling envelope); plan: `docs/superpowers/plans/2026-08-28-agent-memory-v3.md`.
- Verified live — two runs of a real 3-stage `claude` flow (`reflect: {mode: rw}` on each). Every stage's chain produced `reflect_dataset.yaml`→`patterns.md`→`prioritized.md`→`high.md` and wrote its own `<path>/stepN.md`; the end-of-run pass wrote `memory/memory.md` with three mutually-exclusive High patterns (e.g. "Single Source of Truth Propagation", "Exact Path Fidelity and Write Verification") — generalized project patterns, **zero afm-boilerplate** (the P1 exclude-list held). Cross-run: run 2 merged into the same three patterns (no ballooning), and run 2's `step1` prompt carried the `<project_memory>` pointer to **both** `memory.md` and `step1.md` (mode `rw` → both injected), confirming per-stage injection-by-mode. Full `go test ./... -race` green.

## 2026-08-28

### Feature: agent memory v2 (structured, afm-owned)

A live 3-stage run of v1 (below) exposed four weaknesses: the captured memory was dominated by generic afm/agent-protocol mechanics rather than durable project-specific facts; every stage read the *entire* memory regardless of relevance; the prose `.md` store couldn't be deduplicated or evicted by value; and the updater/compressor agents rewrote the memory files in place with their own Write tool, so a killed agent could leave a partially written file. v2 replaces the prose store with a **structured, afm-owned YAML store** — `pkg/memory` now owns validation, metadata, eviction, and atomic writes; agents only extract and consolidate findings, never touch the store files themselves.

- **Structured findings, not prose.** `PROJECT_MEMORY.yaml` / `SESSION_MEMORY.yaml` (same cross-run/per-run split as v1) hold `pkg/memory.Finding` records — `scope`/`kind`/`topic`/`statement`/required `evidence` — plus afm-owned metadata (`first_seen`/`last_seen`/`confirm_count`). A finding without evidence is rejected at reconciliation time.
- **Two agents, not three.** **reflect** extracts candidate findings (prompt retuned to exclude afm/agent-protocol mechanics and require evidence); **consolidator** merges them against the current stores and verifies each candidate is durable/project-specific/evidenced (the compressor agent is **removed** — its job is subsumed by consolidation + code eviction).
- **afm-owned reconcile + eviction + atomic writes.** afm code reconciles `new`/`reinforced`/`unchanged` metadata, evicts the lowest-value findings once a scope exceeds `max_findings` (by `confirm_count`, then recency — deterministic, replacing v1's FIFO drop), and writes each store atomically (temp+rename). Agents write only their own candidate/merged byproducts (`reflect_dataset.yaml`, `consolidated.yaml`), never the store files.
- **Per-stage relevance retrieval, not a static pointer.** A small store (≤ `retrieval_threshold` findings) still gets a pointer to both files, read by the agent itself. Once the store grows past the threshold, afm inlines a bounded slice — every "core" finding (`confirm_count ≥ core_confirm_count`) plus findings whose tags/text match the current stage's id/name/description — computed and rendered in code, not by an agent.
- **Config:** `max_findings` (default 60), `retrieval_threshold` (default 25), `core_confirm_count` (default 3), `final_reflect` (unchanged). Removed: `max_bytes`, `compress_retries` (meaningless without a compressor).
- The enablement/scheduling layer is otherwise unchanged from v1: `memory:` + per-stage `reflect: true`, background/best-effort/serialized pipeline (`reflectMu`), `pendingReflections` gating `shouldExit`, never touches the FSM, `final_reflect` at `Run()` exit.
- Tests: `pkg/memory` unit coverage (schema validation, metadata reconciliation, eviction ordering, retrieval selection, atomic writes); `pkg/orchestrator`'s `TestReflectionPipeline_*`/`TestMaybeRunReflection_*`/`TestFinalReflection_*` (kept-envelope regressions) plus the new `TestIntegration_MemoryV2_*` (full reflect→consolidator→reconcile pipeline produces a validated finding with correct metadata, and its statement/pointer reaches a later stage's actual built prompt via `memoryBlockForStage`+`prompts.Build`, in both the small-store/pointer and large-store/inlined-slice cases); `go test ./... -race` and `golangci-lint run ./...` green.
- Spec: `docs/superpowers/specs/2026-08-28-agent-memory-v2-design.md` (supersedes the v1 spec's storage/pipeline layer, keeps its enablement layer).
- Verified live — two runs of a real 3-stage `claude` flow. `PROJECT_MEMORY.yaml` accumulated project-specific findings (no afm-boilerplate); `confirm_count` reinforced across runs (4→6, 2→3) with a new finding added and none lost; run 2's `step1` prompt carried the memory pointer (cross-run injection). In-run forward carry to a later stage did not fire because background reflection (~60–90 s on a real LLM) is slower than the ~30 s stages — the deliberate best-effort/non-blocking design; cross-run accumulation (the primary value) worked fully. (v2 was subsequently superseded by v3 above.)

## 2026-08-28

### Feature: agent memory (reflect → updater → compressor)

Every stage runs its agent in an isolated context, so whatever it learns — an API's real behavior, a required build flag, a rule it broke and had to correct — evaporates when the stage finishes, and the next stage starts blind. Agent memory carries those findings forward. Mark a stage `reflect: true` and, after it completes, afm runs a small **background, best-effort** pipeline of three agents that distills the stage's session into a persistent project memory that later stages (and later runs) are told to read.

```yaml
name: my-feature
memory:
  project_file: docs/PROJECT_MEMORY.md   # non-empty ENABLES the feature; path relative to root_dir
  max_bytes: 20000                        # per-file compression threshold (default 20000)
  compress_retries: 2                     # compressor attempts before the terminal fallback (default 2)
  final_reflect: true                     # also reflect once over the whole flow at the end (default false)
stages:
  - id: build
    reflect: true                         # this stage feeds memory after it completes
```

- **Two files, two lifetimes.** `PROJECT_MEMORY.md` lives in the repo at `memory.project_file` and accumulates **across runs** (long-term). `SESSION_MEMORY.md` is auto-created at `.afm/runs/<run>/SESSION_MEMORY.md` and **reset every run** (this run's short-term context). Both use a "Do's / Don'ts" format (🟩 Best Practices / 🟥 Anti-Patterns), written by the updater agent.
- **The pointer, not the content, is injected into every prompt.** afm appends a short block naming the two files' absolute paths to the global prompt of *every* stage (regardless of its own `reflect` value) — the agent reads the files itself with `Read`, so prompt size never grows with the memory.
- **A code-driven pipeline, not one smart agent.** After a `reflect: true` stage completes (in the background, the same ordering as `script_after`, so downstream stages are never blocked): **reflect** reads the stage session and writes an RL-shaped YAML dataset (`reflect_dataset.yaml`, kept on disk); **updater** merges/deduplicates it into both `.md` files in place; a pure-code **size check** then runs the **compressor** up to `compress_retries` times on any file over `max_bytes` (a dynamic "reduce to under N lines" pass on the last try), with a deterministic FIFO drop of the oldest entries as the terminal fallback (the header and the file itself are never destroyed).
- **Opt-in, best-effort, never touches the FSM.** `reflect` defaults `false`; `script:` stages are silently skipped (no agent session). Any pipeline step failing aborts the rest for that stage and surfaces a `reflect_failed` notice, but never fails the stage or the run. Pipelines are serialized (one writer to the shared files at a time) and tracked so the run can't exit mid-pipeline. `final_reflect: true` runs one extra reflection over the whole flow's session at `Run()` exit.
- **Three overridable prompts.** `reflect.md` / `updater.md` / `compressor.md` ship as embedded defaults under `assets/prompts/`, overridable per project via `prompts_dir` — the same mechanism as the existing phase prompts.
- Verified end-to-end with a **real 3-stage flow driven by live `claude` agents** (`agents: [auto]`, `reflect: true` on each, `final_reflect: true`): all three stages completed; each wrote `reflect_dataset.yaml` and its isolated `reflect.log`/`updater.log`; the updater genuinely read both files and consolidated new items; `PROJECT_MEMORY.md` (cross-run) and `SESSION_MEMORY.md` (per-run) filled with correctly-scoped 🟩/🟥 findings; the memory pointer appeared in a later stage's actual prompt (`autonomous.prompt.log` under `--debug`); and the flow-final reflection ran exactly once over the whole run. Tests: `TestParseMemory_*`/`TestValidateMemory_*` (flow), `TestBuildMemoryPrompt_*`/`TestFileExceeds`/`TestFifoDropOldestBlocks`/`TestReflectionPipeline_*`/`TestMaybeRunReflection_*`/`TestInitSessionMemory_*`/`TestFinalReflection_*`/`TestIntegration_Memory*` (orchestrator), plus `TestBuildMemoryPointer_*`/`TestLoadPrompts_IncludesMemoryPrompts` (cmd/afm); `make lint` clean, full Go suite `-race` green. Spec: `docs/superpowers/specs/2026-08-28-agent-memory-design.md`; plan: `docs/superpowers/plans/2026-08-28-agent-memory.md`.

## 2026-08-27

### Feature: predefined stage buttons in the kebab menu

A stage can now declare named one-click actions in `flow.yaml`. Each button carries a canned prompt; clicking it in the dashboard delivers that prompt to the stage's live agent — the same mechanism as the free-text "Add note for agent", just written once in the flow and reusable with a single click.

```yaml
stages:
  - name: build
    buttons:
      Run linter: "Run golangci-lint and fix every finding"
      Rebuild:    "Rebuild the project from scratch and make sure the tests are green"
```

- **Click == Revise of the live agent.** A click routes the button's prompt into the existing `Revise` path (`feedback.md` + `EvRevise` + interrupt → the agent restarts with the prompt). No new agent-execution machinery. Available only on `running`/`awaiting_approval` (a live agent to feed), never on a `script:` stage — symmetric to the "Add note for agent" gate. Repeated clicks are allowed (each is another Revise).
- **The client sends only the button *name*; the server resolves the prompt from the flow.** `POST /api/stages/{id}/button` `{"name":"Run linter"}` → the orchestrator looks up `Stage.Buttons.Prompt(name)` and delegates to `Revise` — client-supplied text is never trusted. An unknown name is rejected `400`. Menu items render in YAML declaration order (a custom ordered `UnmarshalYAML`, since a plain map would shuffle them).
- **Dashboard:** the kebab menu shows one item per button, in a sub-block below "Add note for agent". Fire-immediately (no modal). Button labels are served as `buttons` on `/api/status`.
- Verified end-to-end in a real browser (Chrome DevTools MCP) against a local afm run with a mock agent: both buttons appear in declaration order, each click writes its own distinct prompt into `feedback.md` (revision 1 = "Run linter", revision 2 = "Rebuild"), the prompt reaches the re-planning agent's actual stdin, and an unknown button name returns `400`. Tests: `TestParseButtons_*`/`TestValidateButtons_*` (flow), `TestButton_*` (orchestrator), `TestHandleStageButton_*`/`TestBuildStageViews_IncludesButtons` (server), plus `StagesList`/`use-status`/`run-client` frontend cases; `make lint` clean, full Go suite + 273 dashboard tests green.

## 2026-08-25

### Feature: attach a note to a stage before it starts (pre-note)

While a flow runs you often realize a *later* stage needs to take something into account — a constraint, a gotcha, a "don't touch X". You can now write that down immediately instead of waiting for the stage to start: the pending stage's kebab menu gains an **"Add note (before start)"** item, and the note is spliced into the agent's context on its very first run — as part of the original task, not as a mid-run correction (that's what the existing "Add note for agent" / `agent_suggest` does for an *already-running* agent).

- **One editable field per stage, stored as a plain `<stageDir>/prenote.md`** — saving replaces the text, saving an empty field removes the note (changed your mind → cleared it). No FSM event, no status change: the stage stays `pending`. The note survives an afm reload/restart (it's on disk) but lives within the current run.
- **Injected on the fresh start of every agent-driven stage** (planning/implementation/review/`agents: [auto]`) via a shared `preNoteBlock` helper, mirroring exactly how the feedback-restart path splices `feedback.md` — the agent sees a `## User note (added before this stage started)` block. Script stages are excluded (no agent to receive it), same as the "Add note for agent" item.
- **Dashboard:** the pending stage's row shows a 📝 indicator once a note is attached; re-opening the modal prefills the current text and the menu item reads "Edit note (before start)". New endpoint `POST /api/stages/{id}/note` (rejects non-`pending` and script stages with 400); the note text is served as `pre_note` on `/api/status`.
- Verified end-to-end in a real browser (Chrome DevTools MCP) against a local afm run with a mock agent: the textarea (incl. Cyrillic), the 📝 indicator, edit-prefill, clear-to-delete, the backend write, and — the crux — the note appearing verbatim in the autonomous agent's actual prompt (`autonomous.prompt.log` under `--debug`). Tests: `TestSavePreNote_SaveLoadClear`, `TestHandleStageNote_*`, `TestIntegration_PreNoteReachesFreshPrompt`, plus `StagesList`/`use-status` frontend cases; `make lint` clean, full Go suite + 266 dashboard tests green.

## 2026-08-24

### Fix: FSM/frontend stability audit — one permanent hang, several lost-status/lost-message bugs

A parallel four-angle audit (FSM transition tables, non-FSM event delivery, flow-hang paths, frontend integration) surfaced seven defects; each fixed with a regression test written to fail first, plus a live Docker+browser run of the flagship hang. All in the same recurring families the codebase's own post-mortems warn about.

- **#1 (critical, permanent hang) — a non-interactive / `agents:[auto]` stage whose agent asked a dialog question and then exited before writing its completion artifact hung forever.** The stage gets parked in `awaiting_user_input` (by `retry.go`'s open-question hold or `onAgentCompleted`), but the non-interactive auto-answer path only wrote `answer.json` — it never drove the stage back out. The FSM's only exit from `awaiting_user_input` is `EvUserAnswered`, published exclusively by `NotifyAnswer` (the *human* HTTP answer path); the auto-answerer never emitted it, so nothing restarted the exited agent. Headless runs were unrecoverable, and even an `afm` restart mis-recovered the autonomous case into a missing-`plan.md` failure. Fixed by extracting `resumeAfterAnswer` (the body of `NotifyAnswer`) and calling it from the auto-answer path too, so auto-answer is symmetric with a human answer: agent still polling → FSM-only no-op; agent exited → critical-bus `EventUserAnswered` → `onUserAnswered` restarts it. Verified live: a mock autonomous agent that asks then exits with no summary now gets auto-answered, restarted, completes — and its dependent stage runs (proving the full completion cascade fired), with a `user_answered` transition appearing in `events.jsonl` despite no human involved.
- **#6 (medium) — a failed auto-answer write was never retried.** `pollQuestions` set `processed[key] = true` *before* `WriteAnswer`; a write error (disk, or an `O_EXCL` race) then left the key marked with no file on disk, so the agent's bash loop waited on `answer.json` until the executor idle timeout (~30 min) and failed. The key is now marked only after a successful write.
- **#5 (medium) — `EvScheduleRetry`/`EvResumeAfterRetry` omitted `AwaitingUserInput` from their `From` lists.** When the poller raced a stage into `awaiting_user_input` (stray question) just before the agent returned a retryable 529, both retry transitions were silently dropped and the whole backoff showed the wrong status; it only self-healed via a fall-through re-run — fragile enough that any future `return` on that path would have turned it into a hang. Both events now accept `AwaitingUserInput`.
- **#3 (high, lost message) — `hook_failed`/`hook_resolved` vanished on reload.** These were published live to the UI bus with no durable backing (the after-hook path never touches the FSM at all; the before-hook path's status transition reconstructs only as a generic `stage_status_changed`, losing the error/resolution text). A reloading user — or a second teammate opening the dashboard — never saw the failure or its resolution. A shared `publishHookNotice` now mirrors both to `notices.jsonl` (which `/api/events` replays), across all six publish sites.
- **#7 (medium) — retry feed lines lost/mis-rendered on reload.** The `EvScheduleRetry` transition was recorded with an empty reason, so on reload `retry_scheduled` reconstructed with no payload (`retry:` with the attempt/backoff gone); the attempt message is now stored as the transition reason. Separately, the "incomplete work, retrying" notice was published as a fake `stage_status_changed` whose data was a message, not a status — it rendered as an empty `→` badge live and was lost on reload; it now uses `EventRetryScheduled` and is mirrored to `notices.jsonl`.
- **#2 (high, stale UI) — the WebSocket-driven status refresh died permanently after 200 feed events.** The effect guarded on `refreshedForEvent === events.length`, but the feed is capped at `MAX_EVENTS = 200`, so once saturated `events.length` stayed `200` forever and the guard always returned early — on any real (long) run, stage-status/attention/desktop-notification refreshes silently fell back to the throttled 3s poll, which browsers throttle hard in a backgrounded tab. Now the effect tracks the last event by object identity (which changes on every new event) instead of by array length.
- **#4 (high, lost/reordered messages) — the reconnect merge reordered and could drop events that happened during a WebSocket outage.** `mergeHistory` did `[...deduped, ...live]`, so events present only in the freshly-fetched (authoritative, server-sorted) history — i.e. everything that happened while the socket was dead — landed at the *front* of the feed (visually oldest, missed by stick-to-bottom scroll) and were dropped first by `slice(-200)` when the buffer was full. History (already time-sorted server-side) is now the base and only genuinely-live-only events are appended at the end.

Verified: `make lint` clean, full Go suite green, dashboard 263 tests + build green, and the #1 hang reproduced-then-fixed in a real `akopichin/afm:latest` Docker run driven through the actual orchestrator.

### Fix: no "Add note for agent" in the kebab menu of a script stage

A `script:` stage has no agent to talk to (and `RunScript` doesn't even accept an interrupt channel, so a mid-run note would be a no-op), yet the "Add note for agent" kebab item was gated only by status (`running`/`awaiting_approval`), not by stage kind — so it briefly appeared during a script stage's `running` window. Added the `!stage.isScript` guard, symmetric with the Pause item's existing script guard. Regression test: `StagesList` — "Add note for agent" is hidden for a script stage.

### Verified (no code change): restart auto-resumes all failed/retrying stages without manual retry

Confirmed the existing `auto_recover` behavior (on by default; `auto_recover: false` disables) end-to-end in Docker: a flow whose stages all failed on the first pass, then a plain `afm run` restart, auto-reset every failed stage `failed → pending` (`autoRecoverFailedStages`) and ran them all to completion with zero manual retry clicks — `afm run` resumes the latest not-all-done run rather than starting fresh.

### Removed: the LLM-supervisor agent — the static `agents: [auto]` autonomous track is the only autonomous path now

- Practice showed the LLM-supervisor (a model call deciding, at runtime, whether a stage should follow the planning/implementation/review track or jump straight to a fully autonomous one) never earned its keep — every real flow that needed autonomy already declared it statically with `agents: [auto]`, and the supervisor's own decision never diverged from what that static flag would have said anyway. Removed entirely rather than left dormant, per explicit direction that practice had shown it unnecessary.
- Backend: deleted `pkg/orchestrator/supervisor/` (the supervisor package) and `supervisor_track.go` (the dynamic-decision call sites), replaced by a much smaller `autonomous_flag.go` that only encodes the path actually used — reading `agents: [auto]` (`Stage.IsAuto()`) and writing `autonomous.flag` via the shared `activateAutoStage` helper. Removed `SupervisorConfig` from the `flow.yaml`/`config.yaml` schemas (`pkg/flow`, `pkg/config`) — a flow that still declares `supervisor`/`supervisor_prompt`/`supervisor_command` now gets a non-fatal `ParseFile` warning instead of a hard error, so nothing already deployed breaks outright.
- Frontend: removed the `supervisor-decision` component, its event-feed rendering branch, and the `SupervisorDecision`/`supervisor_decision` event type end to end (`pkg/web/dashboard/src/types/afm-event.ts`, `EventFeedPanel.tsx`, `use-event-feed.ts`) — one less event type the dashboard has to know how to render.
- Executed via `superpowers:brainstorming` → `superpowers:writing-plans` → `superpowers:subagent-driven-development`: a 9-task plan (`docs/superpowers/plans/2026-08-24-remove-llm-supervisor.md`) against a design spec (`docs/superpowers/specs/2026-08-24-remove-llm-supervisor-design.md`), each task built by a fresh implementer subagent with its own independent task-scoped review.
- **Staged removal across 9 commits, not one big diff** — the plan deliberately ordered the deletions (backend core → flow schema → config schema → `cmd/afm/run.go` → server → dashboard UI → docs) to keep every intermediate commit buildable, since the repo's pre-commit hook runs `make lint && make build && make test` across the whole tree on every commit; committing partway through a multi-file removal would otherwise fail the hook on unrelated files the current task hadn't reached yet.
- One task review caught what `go build`/`go test` couldn't: an unused `writeTempYAML` helper left behind by a scope change, plus gofmt regressions (misaligned struct tags, a trailing blank line) — neither is a build or test failure, only `gofmt -l`/`golangci-lint` catch them, which became a standing instruction for every later task dispatch in this run.
- Verified with no test-suite regressions (unit + integration) and a live Docker + browser pass: built `akopichin/afm:latest`, ran a synthetic multi-stage flow with a mock agent through the real dashboard, and confirmed the preserved `agents: [auto]` track still worked end to end (interactive Q&A, autonomous execution, completion) with the supervisor code path gone entirely.

### Fix: dashboard scrollbars — killed a phantom horizontal scrollbar, replaced the always-visible native bar with a compact translucent thumb

- **Phantom horizontal scrollbar in the three main panels.** `#stages-panel`/`#detail-panel`/`#feed-panel` (`skins/base/layout.css`) set `overflow-y: auto` without an explicit `overflow-x` — per the CSS Overflow spec, a non-`visible` `overflow-y` silently forces the paired axis to compute as `auto` too, not `visible`. A 1px subpixel overflow (border rounding, the active-stage decorative `::before`) was enough to draw a full-width horizontal scrollbar with no actual horizontal content behind it. Fixed with an explicit `overflow-x: hidden` on all three panels.
- **Always-visible native scrollbars looked out of place on the dashboard's terminal-style skins**, especially for users with macOS's "always show scrollbars" setting (the mouse-vs-trackpad-dependent default) or on Windows/Linux, where the OS default renders a wide, light-colored bar that cuts across every dark skin. Iterated through three designs live against a real (non-headless) browser session before landing on the final one: a thin muted bar (WCAG contrast measured at 3.18–8.54:1, good) → briefly a fully-hidden scrollbar (`scrollbar-width: none` / `::-webkit-scrollbar { display: none }` everywhere), which turned out to remove the "there's more content here" affordance entirely and left nothing for the mouse to grab → the final design below.
- **Final design (`skins/base/reset.css`): hidden everywhere by default, a compact translucent thumb only where a panel's own content actually scrolls.** Scrollbars stay fully hidden on textareas, the kebab menu, and any other incidental scroll container. The three main dashboard columns' real scroll containers — `#stages-panel`, `.dialog-scroll`, `.log-content`, `.markdown-body`/`#plan-content`, `.event-feed-scroll` — get a 5px-wide, transparent-track, pill-shaped thumb at `opacity: 0.6` (`color-mix(in srgb, var(--ink-dim) 60%, transparent)` for Firefox's `scrollbar-color`, matching `opacity` on `::-webkit-scrollbar-thumb` for Chrome/Safari). Because it's the browser's own native scrollbar thumb rather than a custom-built widget, dragging it and its position/size being proportional to actual scroll percentage come for free, with zero JavaScript.
- Verified visually against both light and dark themes and multiple skins in a real Chrome session via Chrome DevTools MCP, using a synthetic multi-stage demo flow built specifically to force every panel (stages list, plan/dialog history, event feed) to actually overflow — not just a page that happens to have enough content by coincidence.

### Fix: clicking a plan/dialog line to leave a comment now focuses the textarea immediately

- Clicking a line in the plan review panel or in a question's line-by-line comment view opened the comment box but left focus wherever it already was — typing anything required an extra click into the textarea first. `PasteableTextarea` already supported an `autoFocus` prop that nothing used yet; wired it into both call sites (`PlanPanel.tsx`'s and `DialogChannel.tsx`'s per-line comment form). Since the comment form is a distinct React element per line that mounts fresh whenever a different line is opened (or the same line reopened after being closed), React's `autoFocus` fires correctly on every open with no extra ref plumbing needed.

## 2026-08-19

### Fix: root-caused a long-standing test flake (`storage failure: write events.jsonl: invalid argument`) to a real process-group-kill bug in the executor, not OS flakiness

- The error text was itself the red herring: `(*os.File)`'s methods are nil-receiver safe in Go, so writing to a `Store` whose `eventsLog` had already been nilled out by a racing `Close()` doesn't panic — it silently returns `fs.ErrInvalid`, whose message is literally "invalid argument", indistinguishable at a glance from a genuine OS-level `EINVAL`. That's what made this look like unexplained environment flakiness across many unrelated-looking tests for a long time, rather than the two concrete bugs it actually was.
- **Bug 1 (test infrastructure, ~35 call sites across 11 files in `pkg/orchestrator`): tests started `orch.Run(ctx)` in a bare goroutine and only waited for a stage's status to look terminal, never for `Run` itself to return**, before letting `t.Cleanup` close the store. `Run`'s own shutdown sequence (`cancel` → `concurrency.WaitAgents()` → return) is the actual guarantee that every agent goroutine has stopped touching the store — a terminal-looking status doesn't provide that guarantee on its own. Fixed with one shared helper, `runOrchestratorAsync` (`pkg/orchestrator/testrun_helper_test.go`), applied at every call site: starts `Run` in the background and registers a `t.Cleanup` that cancels the context and waits on a `done` channel closed after `Run` actually returns, with an honest `t.Error` after a generous 10s instead of silently proceeding.
- **Bug 2 (real production bug, `pkg/executor/executor.go`): `cmd.Process.Kill()` only kills the direct child process, not its process group.** A `stage.Command` script whose last line spawns a child without `exec`ing into it (e.g. a plain trailing `sleep N`) leaves that grandchild holding the `stdout` pipe `cmd.StdoutPipe()` created — when the parent script gets killed (context cancellation, idle timeout, or the SIGINT grace-period fallback), the orphaned grandchild keeps that pipe's write end open, and the executor's own read loop never sees EOF: `<-done` blocks for however long the orphan happens to keep running (observed as 11–31s delays, matching test scripts' `sleep` durations exactly). Fixed with `killProcessGroup` (`syscall.Kill(-pid, sig)`, targeting the whole process group) plus `SysProcAttr{Setpgid: true}` so the spawned script becomes its own group leader — applied at all four kill sites in `run()` (idle timeout, context cancellation, and both steps of the SIGINT-then-force interrupt sequence). This is a real, not just test-only, reliability bug: the same mechanism could make afm's own "clean shutdown" (`waitAgents()`, bounded 10s) leave an agent goroutine running in the background well past that bound on a real `afm run` cancellation, if the stage's own command has this shape.
- Root-caused via `systematic-debugging`, not by guessing: the first hypothesis (OS/sandbox quirk) was ruled out by `git stash`-isolating the flake (still reproduced on an unmodified tree) and by a deliberate stress test — running extra concurrent `go test` processes on the same machine made the flake noticeably *more* frequent, the signature of a real race under load, not random environmental noise.
- **A related, narrower finding surfaced while fixing this**: an earlier same-day cleanup (see below) had removed a check in `onAgentCompleted` believing it to be a pure duplicate of a similar check in `runWithRetry` — it wasn't. `runWithRetry`'s check is deliberately gated to interactive/autonomous stages only (non-interactive stages are the auto-answer feature's job, see below); `onAgentCompleted`'s was ungated and covered every other phase/stage combination that gate skips (e.g. a non-interactive planning stage whose mock agent synchronously writes a question and returns immediately, faster than the poller can auto-answer it). Restored with the same "stale vs. live" distinction (current status already `AwaitingUserInput` means a poller raced ahead of a genuinely-finished agent; anything else means the question is live and worth holding for) rather than re-deleted a second time.
- One incidental fix found along the way: `TestRevise_DurableTransition`'s mock planning runner was dead code — it was assigned to the `Orchestrator`'s internal `runner` field directly, but `runnerFor` only ever returns that field when `opts.Runner` is set, which this test never did. The test was unknowingly making a real, slow `claude` CLI call on every run instead of using its mock.

### Fix: dialog poller could hang a stage forever on question-id reuse; malformed `question.json` now retried instead of shown broken

- Diagnosed from two real production logs (`goga`'s `skip-review-on-build` flow, `agents:[auto]` stages driven by a `goga-brainstorm` revision cycle), not reproduced synthetically first — root-caused via `systematic-debugging` before any fix was attempted.
- **Bug 1 — reused question id after being answered hung a stage in `running` forever, invisible to the browser.** The prompt tells agents "never reuse an id within a phase," but a real agent's revision loop reused the same id (`q2`) for a second, genuinely different question after the first `q2` was answered — confirmed byte-for-byte from the agent's own action log (`Write q2.question.json` → `cat q2.answer.json` → `Write q2.question.json` again → `rm -f q2.answer.json`). `pollQuestions`'s `processed` map (`stageID|phase|id → bool`) never released a key once set, so the second, real, unanswered `q2` was permanently invisible: no `ask_user` event, no dialog entry, and no way to fix it short of restarting the whole `afm` process (a page reload can't help — the bug lives server-side, in the orchestrator's memory). Fixed by pruning any `processed` key that drops out of the current unanswered set on every poll tick, so a legitimately reused id is treated as new the moment it reappears unanswered.
- **Bug 2 — a `question.json` the poller couldn't parse was shown to the user as broken forever, when the underlying cause was often a torn read, not an agent mistake.** Byte-for-byte comparison against the same log proved it: the "malformed" preview captured at failure time is an exact prefix of the file's later, fully valid content, which never changed — afm's own poller had read the file mid-write (the agent's `Write` tool call hadn't finished landing on disk yet), and the old code's immediate fallback-stub-and-persist-to-disk behavior locked in that transient snapshot as if it were final, permanently, with a second on-disk overwrite compounding the very race that caused it.
  - New 3-layer state machine in the question poller, interactive stages only: (1) a **grace tick** — the first sighting of broken content is remembered and ignored; if it was a torn read, the very next 1-second tick reads a complete, valid file with zero agent involvement, which is exactly what would have silently fixed both real incidents; (2) **stable + still broken** (the same bytes on a second consecutive tick — proof the write actually finished) — afm nudges the agent through the exact file-based channel its own bash polling loop already reads (`<phase>.<id>.answer.json`), asking it to rewrite the same id with valid JSON, up to 3 times; (3) **exhausted** — after 3 failed nudges, afm gives up asking for valid JSON, persists a real parseable stub with no answer options (free text only), and only then shows it to the user — the dashboard already renders option-less questions correctly with zero frontend changes needed.
  - The synthetic nudge answer is written via a new `mcp.WriteInternalAnswer` (refactored out of `WriteAnswer`) that skips the dialog-history side effect entirely — an interactive stage's dialog panel is watched live, and a stray "→ please fix your JSON" bubble with no matching question would itself be a confusing artifact of an afm↔agent exchange the user was never part of, undermining the whole point of not bothering them during retries.
  - A companion fix in the poller (`unblockRewrittenMalformedQuestions`) handles the agent actually responding to a nudge by rewriting the same id: since the nudge's own answer.json would otherwise make that id look "already answered" forever (the same trap as Bug 1, but self-inflicted by the retry mechanism itself, not an agent mistake), afm detects the content change and removes its own stale synthetic answer so the rewritten file becomes visible again.
  - **Caught only by driving the actual UI in a real browser, not by inspection**: the first version of that companion fix removed the stale nudge answer but never stopped tracking the id once it was genuinely fixed — so the exact same "content changed" check kept firing on every later tick and deleted the next real answer.json too, silently discarding a human's actual reply to the now-working question. Reproduced live (clicked "Yes, continue" on the recovered question, the answer vanished from disk, the stage hung) before being fixed with a new `mcp.CanParseQuestion` check that stops tracking a key entirely once its rewrite is confirmed valid.
  - **A third bug, found while updating an existing test to the new behavior**: the unblock logic only freed an id once it detected the agent had rewritten the file — an agent that never responds to a nudge at all (crashed, ignored it, hung) never changes the content, so the retry count could never advance and the stage hung forever, the same failure class the whole feature exists to prevent. Fixed with `MalformedNudgeTimeout` (10s default, overridable in tests like the existing `RetryBackoff`/`MaxRetries`): a nudge is also considered "done" once the timeout elapses with no response, regardless of content. Verified against all three shapes of agent behavior in one real `afm run` through the dashboard — fixes its own JSON, never fixes it but keeps trying, and never responds at all — watching the event feed show exactly 3 attempts ~10s apart for the last one before the free-text fallback appeared.
  - Six new tests cover all three layers plus the two supporting fixes (`pkg/orchestrator/dialog_poller_test.go`, `pkg/mcp/dialog_test.go`, `pkg/server/handlers_test.go`), including one proving the dashboard's own "always show a pending question, even before dialog.jsonl catches up" fallback path also correctly hides a question mid-retry instead of leaking internal state to the user.

### Fix: a genuinely-finished stage could still hang forever behind an old, abandoned question — plus the architectural cleanup this pointed at

- A **third** real production log showed a stage that had asked and gotten answers to 15/15 questions, had its agent write a valid `execution_summary.md`, and exit cleanly — and still hung in `awaiting_user_input` forever. Root cause: a single question from hours earlier (an artifact of the reused-id bug above, abandoned via a manual workaround once the user moved past it) was still sitting on disk unanswered, and afm's own logic couldn't tell "genuinely still waiting on this" apart from "long-dead tail nobody will ever answer" — an open question, however stale, always overrode a real completion signal.
- Fixed at the source: `runWithRetry` (retry.go) now checks the phase's completion marker *before* checking for an open question, not after — a `nil` completion check (phases that don't have one) counts as already satisfied, so nothing about the original "hold for a legitimately open question" behavior changes for the case it was built for.
- **Then a live test of that exact fix immediately surfaced the same bug's twin**: `onAgentCompleted` (orchestrator.go) had its *own*, fully independent copy of the same "is there an open question" check — and it had already drifted out of sync with the fix above (patched one, not the other), reproducing the identical hang one layer downstream. Rather than patch the copy a second time, it was deleted outright: `EventAgentCompleted` has exactly two publishers (`runWithRetry`, and the script-completion path, which can never have an open question in the first place), so by the time the event is consumed, the decision has already been made correctly — the consumer doesn't need, and shouldn't keep, its own copy of that logic.
- **Widening the aperture further surfaced a third, structurally identical gap**: even with both checks fixed, afm's background question poller (a separate goroutine ticking every second) could independently move a stage to `awaiting_user_input` — because of the same kind of abandoned question — *while the agent process was still alive and about to finish for real*. The FSM's `EvComplete` rule and `completeStage`'s precondition only recognized `Running`/`Retrying` as valid stages to complete from; racing to `AwaitingUserInput` a heartbeat before the agent's own exit silently dropped the completion forever, with no process left alive to retry. Fixed by widening both to also accept `AwaitingUserInput`. Auditing for the same shape in the planning phase (not yet hit live, found by inspection) turned up the identical gap in `EvPlanReady` and `onAgentCompleted`'s planning branch — fixed the same way.
- Verified with a real `afm run` in the browser (a mock agent that leaves a stray question behind but finishes cleanly) and two new integration tests driving the actual race with a real subprocess and a well-timed `sleep`, not a synthetic status pre-seed: `TestIntegration_PollerRaceDoesNotStrandCompletedStage` and `TestIntegration_PollerRaceDoesNotStrandPlanningStage`.
- The broader lesson, now written down for future similar bugs: whenever a fact about stage readiness is derived from the filesystem (`FindUnansweredQuestions`, the various `Check*Completion` functions) and more than one place independently *acts* on that fact, those places are guaranteed to drift the next time only one of them gets edited. The fix isn't "patch both" — it's collapsing to one canonical decision point and one FSM transition table that actually enumerates every status a concurrently-running poller could race a stage into, not just the sequential happy path.

## 2026-08-18

### New: `paused` stage status — pause a stage on purpose, resume it later

- A new stage status, `paused`, for three cases: (1) `auto_run: false` in `flow.yaml` gates a stage's first activation — it pauses instead of starting, showing a panel with a Continue button, instead of running unattended; (2) a "Pause" item in the stage kebab menu gracefully stops an already-running/planning/revising/retrying stage (reuses the existing `interruptChans`/SIGINT mechanism `Revise` already used for agent_suggest); (3) script-only stages (`script:`) can only be paused via (1), before they ever start — mid-script graceful stop isn't architecturally possible (`RunScript` has no interrupt channel), so the Pause menu item is hidden once a script stage is running.
- `Continue` resumes a paused stage exactly the way afm already resumes a crashed-and-restarted one: `StageState.PausedFrom` (the status a stage was paused out of) feeds the same `resumeStageAtStatus` dispatcher `recovery.go` already used for post-crash recovery — "manually paused" and "process died mid-run" reduce to the same question, "the process this status implies isn't running, start it." A stage paused before ever starting (`PausedFrom: pending`) just re-runs the normal first-activation path instead.
- Built via `superpowers:subagent-driven-development` (14 tasks, fresh implementer + reviewer per task, one fix round on Task 13, final whole-branch review on Opus with one Important finding fixed in one fix wave) from a spec+plan (`docs/superpowers/specs/2026-08-17-paused-stage-status-design.md`, `docs/superpowers/plans/2026-08-17-paused-stage-status.md`). Three genuine plan defects found and fixed *during* implementation, not designed for up front: Task 3's `EvPause` FSM rule omitted `Pending` from its `From` list (the auto_run gate would have silently no-op'd); Task 1 silently broke a pre-existing hardcoded-status-list test (`afm-event.test.ts`) that wasn't caught until Task 11 ran the full frontend suite instead of just the build; the plan's own `App.tsx` snippet for the Pause kebab handler had no error handling, inconsistent with the file's own `handleSubmitNote` convention.
- The final whole-branch review caught what no single task's scoped diff review could: `pkg/web/dashboard/src/hooks/use-attention/use-attention.ts` (the header "Action needed" dot / favicon pulse / title flash / desktop-notification pipeline) never learned about `paused` — a stage sitting at the `auto_run:false` gate, the feature's flagship "stop and wait for me" scenario, gave a backgrounded tab zero out-of-focus signal. Fixed in one fix wave alongside two Minor findings (a stale 5-method `StageActions` doc comment, missing `--c-paused` CSS across three skins).
- **A live incident during manual verification surfaced a real bug the automated review missed entirely**: pausing a stage with `agents: [auto]` + `interactive: true` left the dashboard with *no visible way to resume it at all* — `pkg/server/stageview.go`'s `ShowPlan` computation treated `paused` the same as every other non-`failed` status for autonomous stages (i.e. don't show the plan panel, where the Continue button lives), a rule written for a world where autonomous stages could reach `failed` but never `paused`. Fixed (`showPlan := !autonomous || failed || paused`) and used the incident as a prompt for a dedicated audit of every stage-kind × `paused` combination, which turned up two more real bugs: `withBeforeHook` could double-spawn an agent if `Pause()` landed while a plain `script_before` shell script was still running in the background (no interrupt channel there, only the main agent gets one) — both from the paused stage itself resuming later *and* from an already-armed `Continue`; and `resumeStageAtStatus`'s `StatusRetrying` branch never checked for autonomous stages the way its `StatusRunning` sibling already did, so a `Continue` after pausing an autonomous stage mid-retry-backoff misrouted it into a real planning agent — for a stage that never has a `plan.md` and never goes through planning at all.
- Verified twice against a real `claude` agent through the actual dashboard in a real browser (Chrome DevTools MCP) inside the real `akopichin/afm:latest` Docker image, not mocks: once for the two headline cases (auto_run gate, manual pause + resume with `--resume` continuing the same session), and a second, dedicated 5-stage pass specifically exercising the three bugs found above — pausing exactly mid-`script_before`, mid-planning, and on both an autonomous auto_run-gate and a script auto_run-gate — confirming the Continue button, the resume, and the underlying file output were all correct in every case, and that a hook interrupted by `Pause()` finished silently in the background without spawning a duplicate agent.
- **A follow-up "any FSM leaks left?" audit found a fourth bug, same class as the `withBeforeHook` one, at a different entry point**: `SpawnAgent` queues its goroutine behind the `max_parallel` concurrency semaphore before `runWithRetry` ever runs, so `interruptChans` isn't registered yet — a stage re-paused while queued (e.g. `Continue()` resumed it straight into a full bucket, then the user hit Pause again before it got a slot) had nothing to signal, and once a slot freed up the queued call would still start a real agent on an already-paused stage. Initial fix: a `currentStatus == paused` check at the top of `runWithRetry`, mirroring `withBeforeHook`'s check.
- **Architectural follow-up, prompted directly by "why so many places that can leak — can't there be one place that controls this?"**: the two scattered checks are now one. `concurrency.Manager` (`pkg/orchestrator/concurrency/concurrency.go`) gained a `shouldRun func(stageID string) bool` field, checked by `SpawnAgent` right after the goroutine clears the semaphore and right before it calls `run()` — the exact point where a queued call wakes up, regardless of which of afm's many call sites queued it. `orchestrator.New` wires it with `func(id string) bool { return opts.Store.Get(id) != state.StatusPaused }`. This made the `runWithRetry`-level check fully redundant (removed, along with its now-superseded test) since every agent phase funnels through `SpawnAgent` before ever reaching `runWithRetry`; `withBeforeHook`'s check stays, since it guards a different window (the `script_before` hook's own execution time, which is *inside* `run()`, past where a single pre-run check can see). New regression test `TestSpawnAgent_SkipsRunWhenPausedWhileQueuedBehindSemaphore` proves the fix against the real semaphore-queueing mechanism (`ChannelSemaphore`), not just the predicate in isolation. Full suite + `-race` green on `pkg/orchestrator/...` after the change.
- **A fifth bug, the most serious yet, found during a full manual verification pass against a real `glm47` agent through the real dashboard**: `Continue()` could hang a whole flow forever. `resumeStageAtStatus`'s "already complete, recovered from disk" fast paths (an autonomous/script stage whose completion artifact was already written when it got paused) finalized the resumed stage directly, skipping the `failBlockedStages`/`startPlanningForUnblocked`/`startReadyStages`/`tryActivatePrePlanned` cascade every *normal* stage completion goes through — so nothing ever re-evaluated stages waiting on it as a dependency. They sat in `pending` forever; the only way out was restarting the whole `afm` process (whose startup bootstrap runs that cascade once after every stage, masking the bug there). Reproduced live: a `agents:[auto]` stage got manually paused right after writing its completion artifact, `Continue`'d cleanly to `done`, and its dependent never started. Fixed by routing those fast paths through the same `completeStage` chokepoint `onAgentCompleted` already uses (which gained a `reason` parameter so the specific "recovered execution_summary.md"/"recovered .done" log text isn't lost). New regression test `TestContinue_RecoveredCompletion_UnblocksDependent` proves a dependent stage actually unblocks, not just the resumed one — it initially passed for the wrong reason (a goroutine-scheduling race let the bootstrap's own cascade mask the bug) until stabilized with an explicit delay to force the `Continue()` code path specifically.
- Spec/plan: `docs/superpowers/specs/2026-08-17-paused-stage-status-design.md`, `docs/superpowers/plans/2026-08-17-paused-stage-status.md`.

## 2026-08-17

### UI: right-panel Feed/Log toggle replaces the dedicated middle-column log row

- The center detail column used to always reserve a third row for the stage's operational log below plan/dialog, even though it's usually the least-needed panel and ate real vertical space from plan/dialog on every stage. `DashboardLayout.tsx` drops the `log` row entirely — the column now only shows plan/dialog rows that actually apply to the selected stage, with a centered "Nothing to show for this stage" placeholder for the (rare) case where a stage has neither a plan nor any dialog history.
- The stage log didn't disappear — it moved into the right-hand panel as a second mode. `EventFeedPanel` gained a `logEntries` prop and a single toggle button next to its existing maximize button (`⛶`); clicking it swaps the panel between "Event feed" (unchanged behavior) and "Log" (the log content previously rendered by the now-deleted `LogPanel` component), updating the panel title accordingly. Both modes share the same `#feed-panel` chrome (border/corner-notch decoration), so switching modes doesn't visually reset the panel.
- The chosen mode is global and persisted (`localStorage` key `afm-feed-mode` via the new `useFeedMode` hook, `pkg/web/dashboard/src/hooks/use-feed-mode/`) — it survives switching between stages and reloading the page, matching the existing `useThemeMode` pattern rather than resetting per-stage.
- All layout/structural CSS lives in `skins/base/layout.css`, shared by all three skins (`novacorps`, `goga`, `coffee`) — no skin-specific changes were needed; verified visually in a real browser against all three.
- Built via TDD (9 new tests: `use-feed-mode`, `EventFeedPanel` toggle behavior including the ported-over `LogPanel` maximize/empty-state/chronological-order cases, `DashboardLayout` empty-state), plus a real end-to-end check: built the `akopichin/afm:latest` Docker image, drove a real (mocked-agent) flow through the live dashboard via Chrome DevTools MCP, and confirmed the toggle against real event/log data — not just the unit-test fixtures.
- No design spec doc for this one — a bounded UI change scoped and approved in chat via `superpowers:brainstorming`, not an architectural one.

## 2026-08-14

### Fix: dashboard UI could freeze mid-run (stuck stage/progress, permanent OFFLINE) after a long completed flow

- Diagnosed from a real production run's logs (a 13-stage review flow, ~1h23m): the durable event log/state (`events.jsonl`/`state.json`/`notices.jsonl`) showed every stage genuinely reached `done`, but the dashboard still showed a mid-flow stage as running, the footer stuck at `11/13`, and a permanent `OFFLINE` badge — a UI/connection-lifecycle bug, not an orchestration bug (no data loss, no stuck agent).
- Root cause: the header status badge, stage list, and footer are all fed by a single `useStatus()` object polled via a plain 3-second `setInterval` with no timeout/retry/backoff and no tab-visibility awareness (`pkg/web/dashboard/src/hooks/use-status/use-status.ts`), while the Event Feed panel is fed by a separate, self-healing WebSocket channel (reconnect + full-history resync on reconnect). Browsers throttle background-tab `setInterval` polling far more aggressively than delivery on an already-open WebSocket, so a tab backgrounded right as a long flow finishes can miss the existing `dashboardExitGrace` window entirely (a flat 5s hold added earlier, commit `d2ad944`) — by the time the poll would fire, the CLI process (and dashboard server) has already exited, and every later poll/reconnect attempt fails silently forever.
- Two complementary fixes:
  1. `useStatus` now forces an immediate `/api/status` refetch on `visibilitychange` (tab becomes visible) and `window focus` — a throttled background tab catches up the instant it's looked at again instead of waiting for its next, possibly delayed, poll tick.
  2. The CLI's fixed 5s sleep is replaced by `waitForDashboardDrain` (`cmd/afm/run.go`): still waits 5s (`dashboardExitGraceMin`) unconditionally, then keeps the dashboard/WS server alive while at least one client is still connected — tracked via a new `Server.ConnectedClients()` counter (`pkg/server/websocket.go`) — up to a bounded 2-minute ceiling (`dashboardExitGraceMax`), giving a throttled tab real headroom to notice completion without hanging forever if the tab is simply never closed.
- New tests: `pkg/server/websocket_clients_test.go` (client-count tracking), `cmd/afm/run_dashboard_drain_test.go` (drain-timing logic: min-grace floor, early exit on disconnect, hard ceiling, Ctrl-C short-circuit), plus three new cases in `use-status.test.ts` covering the visibility/focus refetch behavior.
- Found via `/superpowers:systematic-debugging` against a copied `.afm/runs/` log directory from the actual affected run, not reproduced live — no formal spec/plan doc for this one.

## 2026-08-13

### New: `afmsdk` — a Go SDK for driving afm flows from another Go program

- New nested Go module at `sdk/` (`github.com/akopichin/afm/sdk`, package `afmsdk`, not yet tagged) lets a Go service launch an afm flow as a subprocess, poll its progress, and drive approve/retry/revise while it's running — for building your own HTTP endpoints on top of afm ("watch progress in the browser") without shelling out by hand. Zero dependency on any `github.com/akopichin/afm/...` package or third-party module — it talks to a spawned `afm run` subprocess purely over CLI flags and its own existing dashboard HTTP API.
- Control of a *live* run has to go through that dashboard API, not the `afm approve/retry/revise` CLI subcommands — those take an exclusive `flock` that the live `afm run` process already holds for as long as a stage sits in `awaiting_approval`. Each run gets its own auto-generated, isolated `--dir` and `--port` so concurrent runs of the same flow never collide.
- Built via `superpowers:subagent-driven-development` (11 tasks, task-scoped review after each, plus a final whole-branch review) and manually verified against a real `claude` agent end to end through a throwaway HTTP wrapper service, not just the automated test suite.
- Full details, architecture rationale, and the three genuine plan defects found and fixed during implementation: see [`sdk/release-notes.md`](sdk/release-notes.md). Usage and API: [`sdk/README.md`](sdk/README.md). Spec/plan: `docs/superpowers/plans/2026-08-13-afm-go-sdk.md`.

## 2026-08-12

### New: desktop notifications for stages needing action

- While the dashboard tab is hidden, afm now fires a browser `Notification` for any stage that needs the user — plan approval, a dialog question, or a failure — titled exactly `Need Approve` / `You have a question` / `Stage failed`, with the stage name and the time the notification fired in the body. Clicking a notification focuses the tab, selects that stage, and closes itself.
- The existing "attention" pipeline (`use-attention.ts`) already tracked `awaiting_approval`/`awaiting_user_input` for the header dot, favicon pulse, and title flash — it's extended to also treat `failed`/`hook_failed` as attention-worthy, so a failed stage now lights up all three of those existing signals too, not just the new notification. A new `stagesNeedingAttention` selector returns the full per-stage detail (`{stage, kind}`) that a run-wide boolean can't carry.
- New `useDesktopNotifications` hook (`pkg/web/dashboard/src/hooks/use-desktop-notifications/`): a single reconciliation pass, triggered both by every `/api/status` poll and by the tab going hidden, dedupes via an in-memory per-stage set that forgets a stage the moment it leaves the attention set — so a stage that fails, gets retried, and fails again correctly notifies twice, not once. The notification icon is read live from the tab's own `link[rel="icon"]` href at fire-time (matching whatever the current theme's favicon actually is, not a hardcoded path).
- A bell button in the header (reusing the existing `.icon-btn` style) toggles the feature on/off: hidden entirely if the browser has no Notification API, disabled with a tooltip if the user already blocked notifications, otherwise a plain click-to-enable/click-to-disable toggle that persists across reloads (`localStorage`). Enabling runs `Notification.requestPermission()` synchronously inside the click handler, as browsers require.
- Built as 4 tasks via fresh subagent per task (attention pipeline extension, the hook, the header/wiring, then a personally-driven live browser verification), each independently reviewed, plus a final whole-branch review (no Critical/Important findings — the only notes were: the widened `ATTENTION_STATUSES` also makes a failed stage pulse in the sidebar list, which is an intended side effect of the same change, not a bug).
- Verified live via Chrome DevTools MCP against a real `afm run` (three mock stages driven to `awaiting_approval`/`awaiting_user_input`/`failed`): the bell button's four states, the permission-request flow, real `Notification` objects constructed with the exact title/body/icon/tag on both "new transition while hidden" and "already waiting when you leave the tab", no duplicate notifications across repeated polls, and a real click firing `window.focus()` plus switching the dashboard to the correct stage.
- Spec/plan: `docs/superpowers/specs/2026-08-12-desktop-notifications-design.md`, `docs/superpowers/plans/2026-08-12-desktop-notifications.md`.
- Also confirmed against a real production run (`lt-flow`, via `AFM_DOCKER_IMAGE=akopichin/afm:latest`) with a genuinely backgrounded tab. First attempt showed nothing despite `Notification.permission === 'granted'` — turned out to be macOS silently swallowing the notification at the OS level (even a manual `new Notification(...)` from the console produced no banner), not an afm bug. If notifications seem to silently not fire despite the bell showing "enabled": check macOS System Settings → Notifications for the browser (must allow banners/alerts, not "None"), that no Focus/Do Not Disturb mode is active, and that the browser's own notification settings page hasn't globally blocked delivery. A `new Notification('test')` in the DevTools console while the tab is backgrounded is the fastest way to confirm the OS will show it at all, independent of afm.

### New: `[Screenshot: <path>]` references become real images for vision-capable models in the `openai`/`openai-agent` shims

- The dashboard's clipboard-paste feature (2026-08-11) splices a `[Screenshot: <path>]` text reference into the field for afm's own `claude`-based agents, which read the file themselves via their Read tool. The `openai`/`openai-agent` autoShim adapters had no equivalent: the reference just sat there as inert text, invisible to the model as an actual image.
- Both `scripts/openai-as-claude.sh` (one-shot text) and `scripts/openai-agent-as-claude.sh` (tool-loop) now scan any prompt text for `[Screenshot: <path>]` markers, read the referenced file, base64-encode it, and splice it in as a real `image_url` content block (`data:` URI) alongside the text — for any vision-capable model on an OpenAI-compatible endpoint. Unreadable paths or unrecognized extensions are skipped with a `stderr` warning rather than failing the request.
- `openai-agent-as-claude.sh` covers a second delivery path unique to the tool-loop: a screenshot reference can also show up *mid-loop*, inside a tool's own output (e.g. an agent takes a browser screenshot to a file and then mentions the path) — that path is scanned too, and any images found are appended as a follow-up user turn so the model sees them before continuing.
- Portability fixes carried into the implementation: `jq` calls building fresh JSON purely from `--arg`/`--argjson` need an explicit `-n` or they silently process zero documents (an easy-to-miss mistake that recurred a few times during development); `grep -oP`/`\K` and `base64 -w0` are GNU-only and fail under `go test`, which runs these scripts directly on the host rather than inside the Linux container — replaced with portable `grep -oE` + shell parameter expansion and `base64 <file | tr -d '\n'`.
- Verified live in a real Chrome tab via Chrome DevTools MCP: uploaded a real image through the dashboard's paste flow, drove a real plan-revision request through it, and confirmed a real vision-capable model (`qwen3-vl-plus` via IdeaLab) correctly identified the image's actual color — not just that the request didn't error.
- Spec/plan: `docs/superpowers/specs/2026-08-12-multimodal-screenshot-shim-design.md`, `docs/superpowers/plans/2026-08-12-multimodal-screenshot-shim.md`.

### New: `openai-agent` autoShim recipe — a real tool-loop for OpenAI-compatible providers with function calling

- The existing `type: openai` autoShim recipe only ever gives the model a single one-shot text completion — fine for `planning`/`review` stages, where afm just takes the raw text, but useless for `agents: [auto]` (autonomous) or `interactive: true` stages, which need the agent to actually write files, run scripts, and answer dialog questions. Plugging an OpenAI-compatible provider into those stage types via `type: openai` just stalled or failed: no tool calls were ever made, so no side effects ever happened.
- New recipe type, `type: openai-agent`, for any OpenAI-compatible `/chat/completions` endpoint that supports real function calling (`tools`/`tool_choice`, including streamed `tool_calls` in the standard index-keyed delta format). The generated wrapper execs a new adapter script, `openai-agent-as-claude`, which runs an actual multi-turn loop: call the API, execute any returned tool call for real, feed the result back into the conversation, repeat until the model answers with plain text or a configurable `max_turns` cap (default 40) is reached.
- The model gets exactly **one** tool — `bash` (run a shell command, return stdout+stderr+exit code) — deliberately, not a set of distinct read/write/skill tools. afm's own stage-completion and file-based dialog protocols are already purely filesystem-poll-based (an autonomous stage just needs `execution_summary.md` to exist; an interactive stage just needs `question.json`/`answer.json` files), so a single shell-command tool is sufficient to satisfy both, plus running project scripts and even blocking-poll dialog waits (the model runs the same `while [ ! -f answer.json ]; do sleep …; done` loop a real agent would, as one long-running tool call). A short system-prompt note teaches the model the one non-obvious convention it needs — that a mentioned "skill" is a markdown file it should read itself via `bash` rather than a built-in tool.
- Each executed tool call is printed live as a claude-shaped `tool_use` stream-json line (the same shape a real `Bash` tool call produces) as soon as it runs, not batched at the end — this drives the dashboard's live action feed during the loop and also resets afm's 30-minute idle-timeout between turns, instead of the process going silent until the whole multi-turn task finishes.
- Deliberate error-handling split: hitting `max_turns` without a final answer is a graceful stop (exit 0, a note appended to the output) — afm's existing incomplete-work/retry handling for autonomous stages already covers this case correctly. An actual request failure (network error, non-2xx) is a hard failure (exit 1) — unlike the existing one-shot `type: openai` adapter, which intentionally swallows a request failure into an empty "success" (safe for a single best-effort text completion, but wrong here: a silently "successful" empty tool-loop would hide a genuinely broken run instead of surfacing it).
- Built as 6 TDD tasks via fresh subagent per task (config/wrapper/CLI plumbing, the adapter script + its tests, the Docker image, docs), each independently reviewed, plus a final whole-branch review (clean, no Critical/Important findings) that specifically re-audited the adapter script's `jq`/shell correctness given how easy this class of script is to get subtly wrong.
- Verified twice against real external endpoints, not just the mocked test suite: once directly (a multi-step file-read/file-write task, confirming the loop actually executes commands and carries results across turns) and once end-to-end through a real multi-stage production flow with interactive dialogs, autonomous execution, skill-file loading, and a non-interactive auto-answered question — including a case where the model made a directory mistake mid-task, discovered it itself via `ls`, and corrected course without any special handling on afm's side.
- Spec/plan: `docs/superpowers/specs/2026-08-12-openai-agent-tool-loop-design.md`, `docs/superpowers/plans/2026-08-12-openai-agent-tool-loop.md`.

## 2026-08-11

### New: paste a clipboard screenshot into agent-facing textareas

- Cmd+V with an image on the clipboard now works in all four places a user writes text that reaches the agent: the "add a note" modal, the dialog panel's free-text answer box and per-line comment box, and the plan panel's per-line comment box. The image uploads to a new `POST /api/stages/{id}/attachments` endpoint (`pkg/server/attachments.go`), gets written to `<runDir>/<stageID>/attachments/paste-<id>.<ext>` (server-generated filename, `image/png|jpeg|webp|gif` only, 10 MiB cap via `http.MaxBytesReader`), and a `[Screenshot: <path>]` text reference is spliced into the field at the caret — the agent reads the file itself with its own Read tool when it decides to. No change to the wire contract of `revise`/`dialog-answer`: the reference just rides as plain text inside the existing payloads.
- Real multimodal image content-blocks were considered and rejected: the most common surface (answering a pending question) hands the answer to an already-running agent through its own Bash `tool_result`, which is always text — there's no point in that path where afm's Go code constructs the API request at all.
- New `useImagePaste` hook (`pkg/web/dashboard/src/hooks/use-image-paste/`) handles the upload and the splice; new `PasteableTextarea` component (`pkg/web/dashboard/src/components/pasteable-textarea/`) composes it with the existing auto-grow-textarea hook behind one drop-in `<textarea>` replacement, wired into all four call sites with zero changes needed to their existing test files.
- Two real correctness bugs found and fixed during the build, not by code review alone:
  1. **Stale-value race**: the first cut of `useImagePaste` captured the textarea's value once at paste-start and threaded that snapshot through the whole upload; typing into the field (or pasting a second time) while an upload was still in flight silently discarded the concurrent edit. An intermediate "fix" (pick whichever of the stale/fresh value was longer) reintroduced the same bug for deletions. Final fix: always read the live value fresh at the moment each upload resolves, with a defensive caret clamp — no heuristic.
  2. **A vitest/tinyspy accessor-restore bug**, not a code bug: `vi.spyOn(HTMLTextAreaElement.prototype, 'scrollHeight', 'get').mockRestore()` doesn't fully restore the getter on this project's `tinyspy` version, corrupting `scrollHeight` reads for any later test in the same file — found by bisecting via running one test in isolation. Fixed by moving that test to be last in its file (the existing `AgentNoteModal` test avoided this only by accident, being already last there).
- Multiple screenshots pasted in one gesture upload sequentially and insert in order; a still-uploading attachment can be removed mid-flight without inserting stray text once it resolves; 413/415 map to distinct, auto-clearing error messages. The paste-attachment thumbnail's remove button is a small round, semi-transparent badge that goes fully opaque on hover.
- Built as 7 planned TDD tasks (fresh subagent per task, spec/quality review after each, one fix loop on the stale-value race) plus a final whole-branch review (no Critical/Important findings) — including a manual verification step that drove a real built binary and a real Chrome tab across all three panel surfaces, confirming actual bytes landed on disk and the UI reflected them.
- Spec/plan: `docs/superpowers/specs/2026-08-11-clipboard-image-paste-design.md`, `docs/superpowers/plans/2026-08-11-clipboard-image-paste.md`.

### Fix: maximized plan panel capped to half height when an approve/auto-approved badge shared the frame

- `PanelFrame`'s generic layout rule (`.panel-frame-body > * { flex: 1 1 0 }`, `layout.css`) gives every direct child an equal share of available height — harmless for panels with a single child (dialog, log, event feed), but `PlanPanel` is the only consumer that renders the plan alongside a second sibling section: the "Auto-approved" badge, or the Approve/Send-revision buttons. In maximize mode, where `#plan-content` drops its `max-height` cap specifically to fill the whole overlay, the sibling's equal flex share instead capped the plan to roughly half the screen — content got cut off with no effective way to reach the rest by scrolling.
- **Fix:** the sibling sections (`#actions-section`, `#auto-approved-section`, `#retry-section`, `#hook-failed-section`) get `flex: 0 0 auto` in `plan-panel.css` — an ID selector, specific enough to override the generic rule regardless of file load order — so only `#plan-section` grows to fill the overlay.
- Verified live against two real `afm` runs (`auto_approve: true` and a normal `awaiting_approval` stage) with a deliberately long (40+ step) generated plan: the maximized overlay now fills the full viewport height (`overlay.clientHeight === window.innerHeight`) and `#plan-content` scrolls to its true end in both cases, reaching the Assumptions/Acceptance Criteria sections that were previously unreachable.

### New: dashboard stage list orders by dependency graph, not raw flow.yaml declaration order

- `GET /api/status` used to return `stages` in exactly the order they were declared in `flow.yaml` (`state.RunState.StageOrder`) — the same slice the dashboard's sidebar renders top-to-bottom. A stage declared before the dependency it actually waits on (e.g. `stage1: {depends_on: [stage2]}` written above `stage2` for narrative reasons) rendered above it too, even though it can only start once `stage2` is done — the list didn't reflect the real execution graph at all.
- **Fix:** `buildStageViews` (`pkg/server/stageview.go`) now reorders the returned `[]StageView` through a new `topoOrder` helper — a stable Kahn's-algorithm topological sort whose ready-queue is seeded and re-fed in original declaration order. Independent stages with no ordering constraint between them keep their original relative order (they don't get shuffled by map iteration); a stage renders immediately after all of its `depends_on` are satisfied in the sort, not spliced ahead of unrelated siblings just because it happened to be declared earlier. `state.RunState.StageOrder` itself — the source of truth `state`/`scheduling` actually run on — is untouched; this is a display-only reordering of the API response.
- Example: stages declared `stage1 (deps: [stage2]), stage2, stage3, stage4, stage5, stage6 (deps: [stage2,3,4,5])` now render as `stage2, stage3, stage4, stage5, stage1, stage6` — every dependent after its dependencies, unrelated siblings otherwise left alone.
- New `Server.stageDependsOn`/`Config.StageDependsOn` (`pkg/server/server.go`), populated from `flow.Stage.DependsOn` in `cmd/afm/run.go` alongside the existing `stageInteractive`/`stageAutoApprove` maps.
- Unit-tested (`pkg/server/stageview_test.go`): no-deps input is left unchanged, a stage declared before its own dependency gets moved after it, the exact 6-stage scenario above, and an unknown/dangling `depends_on` id (defensive only — `flow.ParseFile`'s `detectCycles` already rejects this at parse time) is ignored rather than blocking the sort.
- **Verified live** against a real built binary and a real Chrome tab: a 6-stage mock-agent flow reproducing the scenario above rendered the sidebar as `STAGE2, STAGE3, STAGE4, STAGE5, STAGE1, STAGE6` while stages 2–5 were running and 1/6 still pending — matching the unit-tested prediction exactly, not just in theory.

### Fix: dashboard's auto-selected stage could get stuck forever on fast, back-to-back script stages

- `App.tsx`'s auto-advance (moves the selected stage forward once it finishes) only ever checked in the exact poll tick the *selected* stage transitioned `!done → done`, then searched forward for a stage already in `ACTIVE_STAGE_STATUSES`. Script stages (`Stage.IsScript()`) can run so briefly (a plain shell command) that a whole extra stage finishes between two 3s `/api/status` polls — by the time the frontend finally saw stage1 as `done`, stage2 had *also* already raced through `running → done`, so nothing downstream was active in that snapshot. The old code gave up right there: it never rechecked, so the selection sat on the finished stage1 indefinitely even once stage3/4 were genuinely running — reported as the dashboard "залипает" (freezes) on the first script stage in a chain of 2–4.
- **Fix:** replaced the one-shot check with a `wasLive` ref that persists for as long as a given stage stays selected (reset only when `selectedStageId` itself changes, e.g. a manual click) — as long as the selected stage is `done` and was observed non-`done` at some point under this selection, the forward search for the next active stage re-runs on *every* poll instead of only the one tick it first turned `done`. This self-corrects within one poll interval instead of sticking forever. The existing "manually re-selecting an already-finished stage doesn't get yanked back to the active one" behavior is unchanged (a stage selected by click while already `done` never sets `wasLive`, so the forward search never fires for it).
- Regression test added (`App.test.tsx`) reproducing the exact race: stage1 finishes with nothing yet active downstream (old code would stick here forever), stage3 becomes active on the *next* poll — asserts the selection catches up. All existing auto-advance tests (single-hop advance, manual-selection-sticks) still pass unmodified.

### Internal: fixed a latent `tsc --noEmit` error in `stage.ts` invisible to `make build`/`make test`

- `export { type StageStatus } from './stage-status.generated'` (from the 2026-08-10 codegen change) re-exports the name for *consumers* of `stage.ts` but doesn't bring it into `stage.ts`'s own scope — its internal type annotations (`Stage.status`, `STAGE_STATUS_LABELS`, `ACTIVE_STAGE_STATUSES`) had been silently broken (`TS2304: Cannot find name 'StageStatus'`) since that commit. Neither `vite build` nor `vitest` type-check (both transpile via esbuild), and `npm run typecheck` isn't wired into `make lint`/the pre-commit hook, so this shipped unnoticed. Fixed with a plain `import type { StageStatus } from './stage-status.generated'` alongside the existing re-export. `typecheck` still isn't wired into CI — a follow-up worth doing separately if this class of bug should be caught automatically going forward.

## 2026-08-10

### New: non-interactive stages auto-answer file-based dialog questions instead of hanging

- A skill/agent uses the existing file-based dialog protocol (writing `question.json`, polling for `answer.json`) whenever it needs a decision — independently of whether the stage was ever marked `interactive: true`. Previously that only worked for interactive stages: a non-interactive stage's agent asking a question either hung forever (nobody was watching for `question.json`) or the stage was later killed with "missing artifact or incomplete" once the agent gave up waiting.
- **Fix:** any stage with `stage.Interactive != true` (the default, and `agents: [auto]` — the sole exception is an explicit `interactive: true`) now gets its open question answered by afm itself. `pollQuestions`' existing branch picks the option explicitly marked `(recommended)`/`(default)`/`(рекомендую)`/`(рекомендуется)`/`(по умолчанию)` (case-insensitive substring, checked in option order — the first option carrying *any* marker wins, not the highest-priority marker), falls back to the first option if none are marked, or to a fixed text ("Прими самое релевантное решение автономно или предложи варианты ответов") for an open-ended question with no options at all. The stage's FSM status is never touched — no `awaiting_user_input` detour, no extra approval step.
- `runner_factory.go` now sets `AFM_STAGE_DIR` for every non-interactive stage (previously only interactive/autonomous ones) — otherwise the agent had nowhere to write `question.json` in the first place.
- The atomic O_EXCL write of `answer.json` (+ best-effort append to `dialog.jsonl`) is now a single shared function (`mcp.WriteAnswer`), used by both the HTTP `POST /dialog/answer` handler and the new auto-answer path — removing ~40 lines of duplicated write logic from `pkg/server/handlers.go` and guaranteeing both paths honor the exact same durability invariant. Answer `dialog.jsonl` records now carry a new `auto_answered: true` marker distinguishing afm's own answers from a real user's.
- **Two dashboard bugs, found only by driving a real built binary in an actual browser — neither caught by the unit test suite:**
  1. The dialog-history panel simply never mounted for the stages this feature targets: `App.tsx`'s `showDialog` gate was `interactive || autonomous`, which is structurally impossible to satisfy on a stage that just got auto-answered (both flags false by definition). Fixed with a third signal, `stage_has_dialog` (`/api/status`, computed the same way `stage_autonomous` already is — a cheap file-presence check, here for any `<phase>.dialog.jsonl` in the stage's directory), OR'd into the mount gate on both the parent (`App.tsx`) and the panel's own internal "anything to show" check (`DialogChannel.tsx`).
  2. The `auto_answered` event was published only live, to the ephemeral WebSocket bus — a dashboard client that connected or reloaded even a moment after it fired never saw it in the event feed (the answer was still visible in the dialog history, just not the feed line announcing it). Root cause: unlike `agent_completed`/`context_warning`/`script_output`, the new event was never also written to `notices.jsonl`, the durable side-car `/api/events` replays for exactly this class of non-FSM UI event. Fixed with one call to the existing `stagefiles.AppendNotice` — the same mechanism, verified against a matching precedent test (`TestExecScript_PersistsOutputToNotices`) that documents the identical failure mode for a different event type.
- **Verified live, four times, against the real built binary and a real Chrome tab:** (1) a non-interactive stage's mock agent asks a question with a `(recommended)`-marked option, the stage runs straight through to `done` without ever touching `awaiting_user_input`, and `dialog.jsonl`/`answer.json` record the marker-stripped answer with `auto_answered: true`; (2) after fixing bug 1, the dialog panel visibly renders the Q&A pair with a `qa-auto` class and a `⚙ "Answered automatically by afm"` badge; (3) after fixing bug 2, a client connecting mid-run — deliberately delayed via a slowed-down mock agent — sees the `auto-answered q1: …` line in the event feed; (4) re-ran an old, unrelated interactive-dialog test flow (5 sequential questions, `interactive: true`) against the same binary to confirm zero regression — it still reaches `awaiting_user_input` exactly as before. (A stale, unrelated `/tmp` test script from an earlier session incidentally broke in that last check because it branched on `AFM_STAGE_DIR` being set at all — which is now also true for non-interactive planning calls; this actually *confirmed* the `AFM_STAGE_DIR` fix above is working, not a regression in `afm` itself.)
- Built via 10 planned TDD tasks (fresh subagent per task, spec/quality review after each) plus two unplanned fixup tasks for the two dashboard bugs above, both found and scoped during the mandatory manual-verification step rather than assumed away — and a final whole-branch review (no Critical/Important findings).
- Spec/plan: `docs/superpowers/specs/2026-08-07-non-interactive-auto-answer-design.md`, `docs/superpowers/plans/2026-08-07-non-interactive-auto-answer.md`.

## 2026-08-07

### Fix: plan/dialog line-comment form no longer closed itself on stray clicks
- `handleLineClick` treated any click on a different plan/question line, or a re-click on the same line, as "close the current comment form" — with no way to tell that apart from a user genuinely selecting a different line to comment on. In practice, selecting text inside the open textarea to copy it (mouse-up lands back on the row) or accidentally re-clicking the same line silently discarded whatever had been typed, with no undo.
- **Fix:** a non-empty draft now ignores clicks on other lines and on itself — it can only be closed via an explicit `×` button in a new shared comment-form header (`closeCommentForm()`, replacing the old "Cancel" button in `PlanPanel.tsx`). The same fix was ported to the dialog's question-line comment form (`DialogChannel.tsx`), and the header rendering was pulled into one shared helper across both call sites.
- **Fix:** `APPROVE`/`SEND REVISION` (plan panel) and `▸ SEND` (dialog) are now disabled while *any* comment is outstanding — either already saved (`commentCount > 0`, the prior check) or sitting in an open, non-empty, unsaved draft (`activeCommentLine !== null && draft.trim() !== ''`, the gap the prior check missed). Previously a comment typed but not yet explicitly added/removed could be silently lost by clicking Approve/Send before the draft was saved.
- Spec/plan: `docs/superpowers/specs/2026-08-07-dashboard-comment-scroll-fixes-design.md`, `docs/superpowers/plans/2026-08-07-dashboard-comment-scroll-fixes.md`.

### Fix: dialog/chat panel opened scrolled to the first message instead of the last
- `useStickToBottom` kept its scroll container in a `useRef<T>(null)` `RefObject`, populated by a plain `ref={ref}` JSX attribute — fine for a container that's mounted from the component's first render, but `DialogChannel`'s `#dialog-scroll` container only mounts once there's actual content (`hasContent`), i.e. *after* the hook's own `useEffect([])` already ran and found `ref.current === null`. The effect that wires up the `MutationObserver`/scroll listener never re-ran once the container showed up, so a session that opened with history already present never got its initial scroll-to-bottom.
- **Fix:** `ref` is now a callback (`(node: T | null) => void`, backed by `useState`) instead of a `RefObject` — the same pattern used elsewhere in the dashboard for conditionally-mounted nodes. The wiring effect now depends on `[node]`, so it reliably re-fires the moment the real DOM node attaches, and explicitly scrolls to `scrollHeight` on attach if `stick` is still true (previously the observer only reacted to *future* content growth, not content already present at mount).
- Spec/plan: `docs/superpowers/specs/2026-08-07-dashboard-comment-scroll-fixes-design.md`, `docs/superpowers/plans/2026-08-07-dashboard-comment-scroll-fixes.md`.

### New: auto-growing textarea for plan/dialog comments and the agent-note modal
- The line-comment textarea (plan panel and dialog), the dialog's free-text answer box, and the "send a note to a running agent" modal's textarea all had a fixed height with manual `resize: vertical` only — typing a longer comment meant scrolling inside a tiny box instead of seeing it grow.
- **New `useAutoGrowTextarea(value, maxHeightPx)`** (`pkg/web/dashboard/src/hooks/use-auto-grow-textarea/`): grows the textarea's height to fit its content (via `scrollHeight`) up to `maxHeightPx`, beyond which normal CSS scrolling takes over. A `ResizeObserver` watches for the browser's own inline `style.height` diverging from the height the hook itself last set (`lastAutoHeight`) — a divergence can only mean the user dragged the manual resize handle — and once detected, locks out further auto-sizing until the field is cleared back to empty. The manual resize grip (`resize: vertical`) is preserved throughout; auto-grow never fights it. Wired into all three textareas: the plan-line comment form, the dialog's line-comment and free-text-answer boxes, and the agent-note modal.
- **Three bugs, all found only by manual testing in an actual browser — neither the unit tests nor code review caught any of them:**
  1. **CSS `max-height: 400px` on the textarea itself silently capped manual resize too**, not just auto-grow — dragging the resize handle above 400px simply refused to go further, since the browser's own inline-`style.height` bump was clamped by that CSS rule regardless of intent. Fixed by deleting `max-height: 400px` from all three skin CSS files (`agent-note-modal.css`, `dialog-channel.css`, `plan-panel.css`, both `public/skins/base/` and `skins/base/` copies) — the hook already enforces the same cap in JS for auto-grow, so manual resize is now unbounded as intended.
  2. **The `ResizeObserver`-wiring `useEffect` ran once with an empty dependency array against a `useRef` that was still `null`** at first render, because these textareas mount conditionally (only while a comment form is "open" for a specific line) — the exact same bug shape as the `useStickToBottom` fix above. The effect never re-ran once the textarea actually appeared, so the manual-resize lock never engaged for any of these late-mounting fields. Fixed the same way: `ref` became a callback (`useState`-backed), with `lastAutoHeight`/`locked` explicitly reset on every new node (switching from one line's comment form to another's shouldn't carry over stale lock state).
  3. **`scrollIntoView` targeted the textarea itself, not the button below it** — as the field grew toward `maxHeight` inside a short scroll container (`#plan-content`, `#dialog-scroll`), the "Add"/"Send" action button sitting right after it got pushed below the visible area and hidden, even though the textarea's own top stayed in view. Fixed to scroll `node.nextElementSibling ?? node` into view instead — the action button takes priority when present, since the user is typically at the end of the text they're editing, not the top.
- Spec/plan: `docs/superpowers/specs/2026-08-07-autogrow-textarea-design.md`, `docs/superpowers/plans/2026-08-07-autogrow-textarea.md`.

### New: persistent IDLE/BACKOFF footer metrics — survive reload/restart, freeze offline
- The footer's `IDLE`/`BACKOFF` counters (added 2026-07-29) were computed entirely client-side by replaying `stage_status_changed` events held in the browser's capped 200-event cache (`useIdleTime`/`useStatusDuration`) — accurate within one open tab, but a page reload (or an `afm` process restart) reset both counters to zero, and on a long run even a live tab could lose older episodes once they aged out of the cache. `STARTED`/`ELAPSED` never had this problem, since they're just `now - StartedAt` against a server-persisted anchor.
- **Fix: moved accounting server-side, incrementally.** `RunState` (`pkg/state/state.go`) gained two accumulators, `IdleAccumulatedMs`/`BackoffAccumulatedMs`, persisted in the snapshot and restored by replaying `events.jsonl`. A single helper, `accountIdleAndBackoff(rs, stageID, to, t)`, updates both — using `rs.Stages` as it was *before* the transition is applied — and is called from **both** places that apply transitions to a `RunState`: the live path (`Store.Apply`) and the replay path (`parseEventLog`, used by `Store.Open`/`LoadRunState`). These are genuinely separate code paths (`parseEventLog` doesn't go through `Apply`), so calling the helper from only one of them would have silently diverged the live-run numbers from what a restart recomputes.
- **Idle is a single flow-wide condition** (`isIdle`), not a per-stage sum: idle whenever any stage is `awaiting_user_input`/`awaiting_approval`, OR a stage is `failed` while no stage is actively `running`/`planning`/`revising` (`retrying` deliberately doesn't count as "active" — it's passive backoff, tracked separately). **Backoff sums in parallel, not merged:** several stages simultaneously `retrying` accumulate independently, the same simplified model the original `useStatusDuration` used. `IdleSince()`/`BackoffOpenSince()` are computed on read from `Stages[].UpdatedAt` (idle: the max across all stages; backoff: each stage currently `StatusRetrying`) rather than persisted — the accumulators only need to capture *closed* episodes.
- **Two accuracy bugs fixed along the way, found while wiring replay to match the live path exactly:** (1) `Store.Apply` (via `SetStageStatus`) called `time.Now()` a second time after the fsync that already had a timestamp in hand, so the time recorded in the log and the time used for accounting could differ by the fsync's duration — fixed with `SetStageStatusAt(t.Time)`, using the one timestamp that actually went into the log. (2) `NewRunState` used to stamp untouched `pending` stages' `UpdatedAt` with `time.Now()` at construction time — harmless on a fresh run, but on every `Store.Open` during a resume, "now" is the moment the process restarted, not any real transition, and this fabricated timestamp would win `maxUpdatedAt()`'s max over genuine historical transitions, corrupting `IdleSince` and undercounting Idle after every restart. Fixed by leaving it as the zero value, which the max/accounting logic already treats as "no transition yet."
- **API:** `/api/status` now returns `idle_accumulated_ms`, `idle_since` (omitempty), `backoff_accumulated_ms`, `backoff_open_since` (`[]time.Time`, empty when nothing is currently open).
- **Frontend: anchor + tick, no more event replay.** New `useIdleMs`/`useBackoffMs` (`pkg/web/dashboard/src/hooks/`) compute `accumulated + (now - since)` the same way the already-working `useElapsed` does, and take a `connected: boolean` — while `false`, the displayed value just holds still instead of ticking off a stale `since` from before the WebSocket dropped; on reconnect, `useStatus`'s poll delivers an already-corrected server anchor, no client-side catch-up math needed. This replaces `useIdleTime`/`useStatusDuration` outright (both deleted, along with their now-dead imports in `App.tsx`/tests) — those hooks derived state from `useEventFeed`'s 200-event cache, which silently underreported both counters on long runs once old transitions aged out.
- `ELAPSED`/`STARTED` were untouched — they were already restart-safe and, by design, keep ticking through an offline WebSocket.
- Spec/plan: `docs/superpowers/specs/2026-08-07-persistent-idle-backoff-design.md`, `docs/superpowers/plans/2026-08-07-persistent-idle-backoff.md`.

## 2026-08-06

### Internal: `pkg/orchestrator` split into five sub-packages (`graph`, `supervisor`, `stagefiles`, `bus`, `concurrency`)
- `strictacode analyze` flagged `pkg/orchestrator` as the only package with status `critical` (`overengineering_pressure=91` vs. a project average of `15`) — too many types crammed into one package, too little reuse. (Side finding, unrelated to afm itself: the first `strictacode analyze` run at the repo root ignored the Go code entirely — its language auto-detect counted every file under untracked `pkg/web/dashboard/node_modules` because `strictacode`'s `.gitignore` matcher compares only the directory basename, not the full path, so `node_modules/` never got excluded, and it picked `javascript` over `golang`. Worked around by analyzing a clean `git archive HEAD` snapshot instead.)
- The tool's own suggested grouping (`bus.go`+`fsm.go`, `scheduling.go`+`recovery.go`+`retry.go`, `supervisor.go`+`supervisor_track.go`+`dialog_poller.go`) was based on filenames alone and didn't hold up: in Go a method must live in the same package as its receiver type, and `grep -c "^func (o \*Orchestrator)"` across the package showed 80 `Orchestrator` methods spread over 11 files, all calling back into the same core (`Trigger`, `spawnAgent`, `graph`, `currentStatus`, the event buses) — one connected stage state machine, not three independent subsystems. `scheduling.go`/`recovery.go`/`retry.go`/`supervisor_track.go`/`dialog_poller.go` needed real decomposition of the `Orchestrator` type, not a file move, and were **not** attempted.
- **What actually moved**, five sequential commits, each a `go build ./...` + full `go test ./pkg/orchestrator/... ./pkg/server/...` checkpoint:
  - `d4a450e` — `graph.go` → `pkg/orchestrator/graph` (already-independent `Graph` type, zero external callers besides two call sites in `orchestrator.go`; used as the trial run for the whole migration).
  - `eb45c30` — `supervisor.go` → `pkg/orchestrator/supervisor`. One deviation from plan (the one review fix-round the spec mentions): `AgentTypesToStrings` is now exported from `supervisor.go` and called from `supervisor_track.go`, instead of keeping a duplicate copy in the core package — safe because `supervisor` importing back into `orchestrator` is forbidden but the reverse isn't.
  - `afae4e2` — `session.go`+`notices.go`+`plan_adopt.go`+`context.go`+`completion.go` → `pkg/orchestrator/stagefiles` (dialog-file bookkeeping and stage-result reading, bundled into one package to avoid a proliferation of tiny packages). Several previously-private helpers (`loadOrCreateSession`, `appendNotice`, `adoptWrittenPlan`, `checkPlanCompletion`/`checkPlanCompletionFor`/`checkAutonomousCompletion`/`checkCompletion`, `runVerify`, `isIncompleteWorkError`) had to be exported since core files (`agents.go`, `recovery.go`, `retry.go`, `scheduling.go`, `hooks.go`, `runner_factory.go`) call them; `newUUID`, `phaseSession`, `noticeEntry`, `resolveArtifactPath` stayed private, used only inside the new package.
  - `81f323f` — `bus.go`+`fsm.go` → `pkg/orchestrator/bus`. `wakeEventLoop()` used to write directly into `CriticalBus`'s private `ch` field with a non-blocking `select`/`default`; once the type moved to another package that field became inaccessible, so `CriticalBus` gained `TryPublish` (non-blocking best-effort send, `false` if the buffer is full — built TDD-first, `bus_test.go` asserts drop-on-full and drain-then-succeed) plus `WakeEventLoop` on top of it. `StorageError` also moved into `bus` (constructed inside `FSM.Apply`) with a backward-compatible alias left in `errors.go`, mirroring the `stagefiles.IncompleteWorkError` pattern from the previous commit. Every `Ev*`/`Event*`/`GuardCtx`/`FSMEvent`/`IsTerminal` reference across `pkg/orchestrator` and `pkg/server` (`server.go`'s `UIBus` field, `websocket.go`'s `writePump` channel type) picked up a `bus.` prefix.
  - `8d0ede1` — `concurrency.go` → `pkg/orchestrator/concurrency`, the one Tier-2 case requiring a new type rather than a plain move: `concurrency.Manager` wraps the per-command semaphores, `sync.Map` of active stages, and `agentWG`, exposing `SpawnAgent`/`IsActive`/`WaitAgents`/`WakeEventLoop`. Safe to extract without a callback interface back into the core because its only external dependency, `*bus.CriticalBus`, was already independent after the previous commit.
- Deliberately **out of scope**: `retry.go`, `hooks.go`, `dialog_poller.go`, `errors.go` stay in the core. They drive the FSM through currently-private methods (`triggerWithSeq`, `hasOpenQuestion`, `currentStatus`, `failBlockedStages`); moving them would require exporting those methods so an external package could implement a `StageEngine`-style interface, which would let any code in the binary poke the stage FSM outside the event loop — rejected as an unsafe widening of the public API for a metrics win. The remaining core files (`orchestrator.go`, `agents.go`, `control_api.go`, `recovery.go`, `runner_factory.go`, `scheduling.go`, `supervisor_track.go`) are treated as one connected component with no natural split boundary.
- **Result** (`bb69a20`): `overengineering_pressure` of `pkg/orchestrator` went **91 → 32** (`critical` → `normal`), matching expectations — Tier 1 removed the bulk of the types, Tier 2 (`concurrency`) took the rest. The new `bus` package sits at OP=33 (`normal`); `graph`/`supervisor`/`stagefiles`/`concurrency` are too small to surface in the report's top-5 at all. No further splitting planned per the design doc's stated stopping rule (no more decomposition for the metric's sake once the effect plateaus).
- Spec/plan: `docs/superpowers/specs/2026-08-06-orchestrator-package-split-design.md`, `docs/superpowers/plans/2026-08-06-orchestrator-package-split.md`.

### Fix: Cobra printing `Error: exit: 0` on the docker re-exec path, plus a `.claude/skills/verify/` smoke-test skill
- Both bugs below were found doing post-hoc end-to-end verification of the orchestrator split (not caused by it) and are unrelated to each other.
- `SubprocessExitError` is an internal sentinel used to carry a Docker container's exit code back up to `os.Exit()` in `main()` — including a *successful* exit code `0`. Since it's returned like any other error from a command's `RunE`, Cobra's default error handling printed `Error: exit: 0` plus the full usage string even on success. Fixed by setting `SilenceErrors`/`SilenceUsage` on the root command and switching `main()` to `newRootCmd().ExecuteC()`, printing real errors explicitly itself — output for genuine errors is unchanged, only the spurious wrapper around the exit-code sentinel is gone.
- `pkg/web/dashboard/src/types/stage.ts`'s `ACTIVE_STAGE_STATUSES` didn't include `awaiting_approval`/`hook_failed`, so the dashboard's auto-select-a-stage logic in `App.tsx` never fired on a fresh page load if the only active stage was sitting in `awaiting_approval` — the user saw an empty Plan panel with no Approve button, even though the "Action needed" banner was already lit. Both statuses are semantically the same kind of "needs a human" state as the already-included `awaiting_user_input`, so they were added; `afm-event.test.ts` updated to assert the full set.
- Added `.claude/skills/verify/SKILL.md`, documenting how to build the afm Docker image and drive a real flow end-to-end through a bash mock agent (speaking claude's stream-json protocol) instead of a real API-backed `claude`, including phase-inference rules for the mock, a pre-existing (not a regression — reproduced on a pre-split commit too) dashboard quirk where `PlanPanel`'s plan fetch can silently no-op on a fresh load landing directly on an `awaiting_approval` stage, and the `/api/stages/<id>/dialog/answer` endpoint shape.

### Fix(dashboard): `public/skins/` was a stale copy silently overwriting `skins/` on every build
- `public/skins/` is a separate, frozen-in-time copy of `skins/` (last matched at commit `14da2d5`) that Vite's `publicDir` mechanism copies over the build output root (`outDir='.'`) on every build — so any drift between the two directories meant the build silently reverted `skins/` to stale content each time, discovered because `.status-hook_failed`'s color rule kept vanishing from the built `event-feed.css` during split verification.
- `public/skins/` can't simply be deleted: without a matching file there, Vite bundles the dev HTML's absolute `<link href="/skins/coffee/index.css">` into a hashed `assets/index-*.css`, but `pkg/server/server.go` does a runtime string-replace of `"skins/coffee/"` for the configured theme in the embedded `index.html` — after bundling there's nothing left to substitute, so theme switching (`goga`/`novacorps`/custom) breaks for everyone except the default `coffee` skin.
- Added `pkg/web/dashboard/scripts/sync-skins.js` (same pattern as the existing `restore-index.js`), wired into both `npm run dev` and `npm run build` ahead of the actual Vite step: it deletes and re-mirrors `public/skins/` from `skins/` before every build, making drift structurally impossible. Running it once also pulled in all the previously-accumulated drift across `event-feed.css`, `plan-panel.css`, `stages-list.css`, and the `coffee`/`goga`/`novacorps` `index.css` files, not just the one rule that surfaced the bug.

## 2026-08-05

### New: `afm init` rewritten as an archetype-driven wizard, plus `afm validate`

- The old `afm init` only asked for id/name/description/`depends_on`/`agents` per stage, one blind text field at a time — no exposure to `artifacts`/`inputs`, `verify`, `interactive`, `script`, or `plan:`, and no way to know if the result was even valid before a real `afm run` spun up actual agents.
- **New wizard flow:** pick one of four archetypes first — single change (`planning → implementation → review`), build + verify loop (`build` with a `verify:` gate → `check`, one auto-retry on failure), parallel tracks → integration (N independent stages merging into one), or fully custom stage-by-stage. Each stage then asks: stage mode (standard agent stage / `auto` / `script`), for standard mode whether it already has a plan file or needs a planning agent, which phases to run (`implementation`/`review`, multi-select), and one optional "advanced settings?" question gating artifacts/inputs/verify/interactive/custom-command instead of always asking all of them.
- **New: `afm validate <flow.yaml>`** — dry-run schema check (cycles, unknown `depends_on`/`inputs` references, etc.) via the existing `flow.ParseFile`, with no agents spun up. The wizard now runs this on its own output before declaring success, and offers edit-manually / restart / exit if it's invalid.
- `pkg/flow`'s `Flow`/`Stage`/`Artifact`/`Input` YAML tags gained `omitempty` (plus inline `flow`-style lists for `agents`/`skills`/`depends_on`) — needed because the project had only ever `Unmarshal`ed these types, never `Marshal`ed them; without this, the wizard's generated flow.yaml would have every zero-value field (`command: ""`, `verify: ""`, `supervisor: false`, …) printed out.
- **A real schema-validity bug caught during design review, before any code was written:** the natural first choice for the verify-loop archetype's `check` stage was `agents: [review]` with no planning agent — but `flow.Flow.validate()`'s "must have planning agent, a plan path, or script" rule rejects exactly that combination, so every verify-loop flow the wizard generated would have failed its own validation. Fixed by defaulting `check` to `script` mode instead (mechanical check, paired with `build`'s `verify:`) before implementation started; a dedicated test (`TestBuildVerifyLoopStages_CheckDefaultsToScriptAndIsValid`) round-trips the generated flow through the real `flow.ParseFile` as a permanent regression guard.
- **A second bug caught by the final whole-branch review, not any per-task review:** `buildParallelTracksStages` read the "how many tracks?" answer with no lower bound, so typing a negative number crashed the wizard outright (`runtime error: makeslice: cap out of range`). Fixed with a one-line clamp to at least 1 track, with its own regression test.
- Old `afm init` implementation (`stageInput` struct, line-by-line `prompt()` loop, manual YAML string-building) fully removed — no compatibility shim.
- Built via 8 TDD tasks (fresh subagent per task, spec/quality review after each) plus a whole-branch review; two cosmetic minors (a test-name scope nit, and restarting the wizard mid-repair-loop can orphan the previous invalid file on disk under a different flow name) were parked as deferred rather than fixed.
- Spec/plan: `docs/superpowers/specs/2026-08-05-init-wizard-design.md`, `docs/superpowers/plans/2026-08-05-init-wizard.md`.

### Fix: `afm init`'s custom archetype offers `depends_on` as a checklist, not free text
- The custom archetype's `depends_on` question was a raw comma-separated ID text field — a typo silently produced a dangling reference that only surfaced later, at `afm validate`/`afm run` time, and nothing stopped a stage from "depending on" one that hadn't been defined yet.
- **Fixed by replacing free text with a numbered checklist of only the already-built prior stages** (new `askDependsOn` in `cmd/afm/init_stage.go`, reusing the existing `parsePhaseSelection` multi-select parser): typing a comma-separated list of indices instead of IDs makes a typo impossible, and depending on a not-yet-created stage is excluded constructively — it simply isn't in the list, since only stages built earlier in the same wizard session are offered. When a stage is first (`priorStages` empty) the question is skipped entirely rather than asked with an empty list.

### Fix: goconst CI lint failure on the repeated `"implementation"` string literal
- `make lint-ci` (run without `--fix`) failed on `goconst` for the repeated literal `"implementation"` in `cmd/afm` — not reproducible locally even in a clean clone with a fresh `golangci-lint` cache and `GOCACHE`, pointing at nondeterminism in `goconst`'s occurrence counting between runs rather than an actual code issue.
- Rather than chase the flaky root cause, removed the trigger: extracted `"implementation"`/`"review"` into `phaseNameImplementation`/`phaseNameReview` constants (`cmd/afm/init_stage.go`) and replaced every literal use — `phaseOptions`, the phase-selection `switch` in `askStageDetails`, and `buildSingleChangeStages`'s `SuggestedID` in `cmd/afm/init_archetype.go` — with the constants. Purely mechanical, no behavior change.

## 2026-07-31

### New: `auto_recover` config flag — auto-retry failed stages on run start/resume

- Killing the process or Docker container mid-run used to leave the interrupted stage (and everything cascaded from it via `blocked_by_dep`) stuck in `failed` forever — `afm run` would resume the run dir, but `startPlanningForPending` deliberately left terminal `failed` stages untouched, so every one of them needed a manual `afm retry <id>` before the flow could continue.
- **New:** `auto_recover` (top-level config, default `true`) resets every stage currently `failed` back to `pending` as the very first thing a run does on start/resume (`autoRecoverFailedStages()`, called at the top of `startPlanningForPending`) — reusing the same `Failed → Pending` FSM transition the dashboard's manual retry button already used, and the same stale-interactive-session cleanup manual retry does. All failed stages are reset regardless of why they failed (no reason-based filtering — deliberately simple). No new ordering logic was needed: a reset stage just re-enters the same `depsDone()`-gated pending flow every never-yet-run stage already goes through, so `depends_on` order falls out for free. Set `auto_recover: false` to go back to requiring manual retries.
- Built via 4 TDD tasks (fresh subagent per task, spec/quality review after each), a whole-branch review, and one fix round (a stale doc comment plus a missing spec-listed test for the "only touches `failed`, never `done`/`awaiting_approval`" selectivity guard).
- **Verified live end-to-end, twice, against a locally built Docker image** (`akopichin/afm:auto-recover-test`, same `Dockerfile.runtime` the real release uses): a 5-stage sequential flow, letting 2-3 stages complete, then `docker kill`-ing the running container mid-stage and re-running `afm run`. The log line `auto_recover: stage "s4" failed -> pending` (and `s5`) appeared, `events.jsonl` recorded the `manual_retry`/`auto_recover` transitions, and the flow completed all 5 stages with zero manual intervention.
- **A real, pre-existing bug found only by that live Docker test, unrelated to `auto_recover` itself:** `docker kill`'s default SIGKILL gives the container's `afm` process no chance for graceful shutdown, so a script stage killed mid-execution is left in `running` (not `failed`) with no `.done` file. The `StatusRunning` resume branch of `startPlanningForPending` never checked `Stage.IsScript()` before falling through to `runImplementationAgent` — which unconditionally looks for `plan.md`, a file script stages never write — so the stage failed immediately on the very first resume attempt with a spurious `plan.md: no such file or directory` instead of just restarting the script. Fixed by mirroring the `IsScript()` check `retryStage` (manual retry from the dashboard) already had, checked before the `IsAuto()`/autonomous branch since a script stage is never autonomous. Regression-tested (`TestRecovery_ResumesScriptStageStuckRunning`) and re-verified live on a rebuilt image with the exact same kill-mid-stage scenario — the stage now just restarts the script and the flow completes normally, no `failed` transition at all.
- Spec/plan: `docs/superpowers/specs/2026-07-31-auto-recover-design.md`, `docs/superpowers/plans/2026-07-31-auto-recover.md`.

## 2026-07-30

### New: `auto_approve` stage flag — skip the human approval checkpoint for CI

- Set `auto_approve: true` on a stage to approve its plan automatically the instant it's ready — no dashboard click, no wait. Wins regardless of whether a dashboard is attached and regardless of `--require-approval` (which would otherwise fail a headless run with no dashboard) — built for CI flows where some stages need human review and others don't.
- Wired into all three places a stage's plan can become ready: the normal post-planning path, and both crash-recovery paths (a stage resuming mid-`Retrying`/mid-`planning` with `plan.md` already on disk) — previously headless auto-approve only existed on the first of these.
- Dashboard shows the plan with an "Auto-approved" badge in place of the Approve/Revise buttons, rather than the buttons flashing briefly before disappearing.
- **A real regression caught only by the final whole-branch review, not the per-task ones:** the frontend badge commit accidentally shipped a deletion of an unrelated CSS rule (the `hook_failed` status-badge color) — traced to a separate, pre-existing bug in `vite.config.ts` (its `publicDir` silently overwrites `skins/*.css` from a stale copy on every build) that had been reverting local CSS edits in the working tree unnoticed. Fixed in a follow-up commit; the underlying vite config bug itself is still open.
- Verified live: built the real binary, ran a real `afm run` with a dashboard, and drove it in an actual browser — one stage with `auto_approve: true` reached `done` with the badge and zero clicks, a sibling stage without the flag sat at `awaiting_approval` until manually approved, then completed normally too.
- Spec/plan: `docs/superpowers/specs/2026-07-30-auto-approve-and-agent-suggest-removal-design.md`, `docs/superpowers/plans/2026-07-30-auto-approve-and-agent-suggest-removal.md`.

### Fix: `agent_suggest` experimental flag removed — the feature it gated is unconditional now

- The `experimental.agent_suggest` config flag / `AFM_EXP_AGENT_SUGGEST` env var (added 2026-07-27) is gone. Redirecting an actively `running` stage via the dashboard's kebab (⋮) menu or `POST /api/stages/{id}/revise` is now always available — no config needed.
- `/api/status` no longer returns `agent_suggest_enabled`; the frontend's kebab menu render condition is now just the stage's own status (`running`/`awaiting_approval`).

### New: `script` stages and `script_before`/`script_after` hooks — shell steps without an LLM agent

- A stage can now run a plain shell script instead of an AI agent (`script: |`) — for glue steps like notifications, deploy commands, or a linter run that don't need an LLM. It skips planning/approval entirely: as soon as its dependencies are done, the script runs and the stage moves straight to `done`/`failed` on exit code.
- **`script_before` / `script_after`** are hooks that run immediately before/after *any* stage's own content (agent, autonomous track, interactive dialog, or another script) — orthogonal to stage type, so they combine freely with `agents`/`supervisor`/`interactive`/etc. Both hooks retry automatically on failure (3 attempts, 1s/2s/3s backoff). If `script_before` still fails, the stage blocks in a new `hook_failed` status until you hit **Retry** or **Skip** on the dashboard; if `script_after` still fails, the stage is **not** reverted from `done` — same Retry/Skip notice, but non-blocking. `script_timeout`/`script_before_timeout`/`script_after_timeout` (default `5m` each, added during final review — the first version left scripts unbounded when no explicit timeout was set) bound how long each is allowed to run.
- Output streams to the dashboard's event feed (`[hook] line`) and to the same Log panel an agent's output shows up in.
- **A genuine crash-recovery gap, found during the whole-branch review**: a stage that finished its real work right before `afm run` crashed used to skip `script_after` entirely on resume (the recovery path fired the completion transition directly, without the after-hook call the live path already had). Fixed by wiring the hook into every recovery completion site, with a dedicated regression test simulating exactly that crash window.
- **Two subtle concurrency bugs, caught by the implementers' own `-race` runs mid-build, not by review:** (1) a TOCTOU race where a `hook_failed` transition was published before the decision-wait channel was registered, so a fast resolver (dashboard button, automation) could lose the decision; fixed by registering the channel first. (2) A stage's shutdown could kill a freshly-spawned `script_after` goroutine before it ran, since after-hooks never touch the FSM status `shouldExit()` normally waits on; fixed with a small in-flight counter scoped only to after-hook goroutines (deliberately not touching the counter/timing of any other stage type, verified by re-running the full non-hook integration suite before/after).
- **Two more bugs found only by testing an actual Docker build in a real browser** (not caught by any unit/integration test): the Dockerfile's multi-source `COPY --from=web` step for `assets`/`skins` silently kept an old dashboard bundle instead of the freshly-built one whenever a differently-named file already existed at the destination — meaning **every Docker build had been serving a stale frontend** since before this feature, unrelated to it but only surfaced by testing it; and `RunScript` logged output with type `"stdout"`, while the dashboard's Log panel only recognizes `"text"`, so script/hook output never showed up there. Both fixed.
- **A third bug found only by watching the event feed live**: script/hook output was published only to the ephemeral live WebSocket (the same mechanism `agent_action` already used) — a dashboard that connected even a couple of seconds after a fast script finished would never see its output in the feed (only the Log panel, which reads the log file from disk). Fixed by also recording it durably (`appendNotice`, the same mechanism `agent_completed`/`context_warning` already use for `/api/events` replay) — verified live by deliberately connecting 10 seconds after a fast stage finished and confirming the feed caught up.
- Built end-to-end via 19 TDD tasks (fresh subagent per task, spec/quality review after each, adversarial review on the concurrency-sensitive ones), a whole-branch review that caught the crash-recovery and timeout-default gaps above, and a dedicated regression audit — comparing the modified `startReadyStages`/`retryStage`/`onAgentCompleted`/recovery/`/log`-endpoint/dashboard code line-by-line against the pre-feature baseline — confirming zero behavioral change for every pre-existing (non-script) stage type.
- Spec/plan: `docs/superpowers/specs/2026-07-29-script-stages-and-hooks-design.md`, `docs/superpowers/plans/2026-07-29-script-stages-and-hooks.md`.

## 2026-07-29

### Fix: event feed's sticky auto-scroll and "↓ latest" button lost their state on maximize/restore
- `Maximizable` (the component behind every panel's fullscreen toggle) used to switch between rendering `<>{children}</>` and `createPortal(...)` depending on maximize state — two structurally different element types at the same tree position, so React unmounted and remounted everything inside on every toggle. That silently reset the event feed's `useStickToBottom` state: scrolling up to read history, then maximizing/restoring the panel, snapped the feed back to the bottom and hid the "↓ latest" jump button — exactly backwards from what a user reviewing history would want.
- **First attempt was wrong, caught mid-implementation:** the original plan kept `createPortal` but only switched its `container` argument (an anchor div ↔ `document.body`), reasoning React would treat that as an in-place update. It doesn't — verified directly with a minimal repro that a portal's container is part of its identity for React's reconciler, so changing it between renders remounts the subtree just as much as switching Fragment↔Portal did.
- **Actual fix:** dropped portals from `Maximizable` entirely. A single stable `<div>` never leaves its position in the tree; only its `className` toggles between normal in-flow layout and a fullscreen `position: fixed` overlay (`maximize-overlay`, unchanged CSS). Since the div's type and position never change, React only ever diffs props — never unmounts. Safe in this codebase specifically because no ancestor between `Maximizable` and `document.body` sets `transform`/`filter`/`perspective`/`contain`/`will-change` or a `position` + non-`auto` `z-index` combination that would trap the fixed overlay (checked directly against `react-resizable-panels`' own styles and this project's CSS).
- Verified end-to-end in a real Chrome tab against a locally built Docker image (`local/afm:dev`, same `Dockerfile.runtime` the real release uses) driving a live `afm run`: scrolled the feed to the top, maximized the panel, restored it, and confirmed both the scroll position and the jump button survived the round-trip — the exact regression this fixes.
- Spec/plan: `docs/superpowers/specs/2026-07-29-dashboard-event-feed-ui-fixes-design.md`, `docs/superpowers/plans/2026-07-29-dashboard-event-feed-ui-fixes.md`.

### Fix: event feed timestamps ticked "N seconds ago" instead of showing how long each step took
- Each row used to recompute a live "N seconds/minutes ago" relative time every 5 seconds via a shared `setInterval` — noisy, and it couldn't answer "how long did that step actually take."
- **Fix:** each row now shows a static duration computed once at render — the gap between that event and the previous one in the feed (`5s`, `1m`, …), across all stages in display order. The first row (no predecessor) or an unparseable timestamp shows an em dash. No more ticking.
- Verified live: watched a specific row's printed duration stay frozen (e.g. `3m`) across 10+ real seconds, confirming the old live-ticking behavior is gone, while a fresh row correctly showed the real elapsed gap since the previous event.

### New: Idle and Backoff counters in the footer
- Previously there was no way to see, at a glance, how much of a run's wall-clock time was spent waiting on you vs. burned on automatic retry backoff.
- **New footer counters**, next to the existing `Elapsed`: **Idle** — time the flow was genuinely waiting on you; **Backoff** — cumulative time in automatic `retrying` backoff, no user involved (`useStatusDuration(events, BACKOFF_STATUSES)`, `pkg/web/dashboard/src/hooks/use-status-duration/` — a generic per-status-set duration accumulator, processing `stage_status_changed` incrementally so a closed episode survives the frontend's capped 200-event buffer).
- **Idle's real-world semantics, found and fixed same day:** the first version summed each stage's own time in `awaiting_user_input`/`awaiting_approval`/`failed` independently. In a real run this produced a wrong reading: retrying a stage (agent genuinely working) while *downstream* stages sat cascaded-`failed` (`blocked_by_dep`, waiting on the upstream stage — see the `runAutonomousAgent`/downstream-retry fix in the 2026-07-27 entry) kept Idle climbing the whole time, even though nothing was actually waiting on the user.
- **Fix:** Idle is now a single flow-wide condition, not a per-stage sum — `useIdleTime(events)` (`pkg/web/dashboard/src/hooks/use-idle-time/`): `idle(t) = a question is open on any stage (awaiting_user_input/awaiting_approval) OR (a stage is failed AND no agent is currently active — running/planning/revising)`. A pending question always counts, regardless of what else is running; a merely-`failed` stage stops counting the instant any agent becomes active elsewhere, and resumes the moment nothing is. (`retrying` counts as neither a question nor "active" — it's passive backoff, tracked separately.) Same incremental, truncation-surviving processing as `useStatusDuration`, now walking the whole stage timeline instead of one stage's own episodes.
- Verified live against a locally built Docker image, plus a dedicated regression test (`App.test.tsx`, "a cascaded-failed downstream stage does not count as Idle while another stage is actively running"): Idle stays at `0:00` while an upstream stage runs with a downstream stage failed, and only starts climbing once the upstream stage finishes and nothing is left active.

### Fix: "thinking" indicator kept showing while the dashboard was offline
- The badge next to a running stage's status only checked `selectedStage.status === 'running'` — it stayed on even when the WebSocket had dropped and the dashboard had no idea what the agent was actually doing.
- **Fix:** the condition now also requires `connected` (already computed by `useEventFeed` for the header's `LINK`/`OFFLINE` badge).
- Verified live: force-killed the dashboard's WebSocket while a stage was genuinely `running` (confirmed via a separate `/api/status` poll, independent of the browser) — the "thinking" badge disappeared immediately alongside the header flipping to `OFFLINE`, and reappeared the moment the connection came back, with the stage still `running` throughout — isolating the fix from a simple "stage finished" confound.

## 2026-07-28

### New: pulsing browser-tab favicon while a stage waits for you
- Previously the only signal that a stage needed your input while the dashboard tab was in the background was a flashing `document.title` (`useTitleFlash`) — easy to miss unless you were already scanning your browser's tab list.
- **New:** while at least one stage in the run is `awaiting_user_input`/`awaiting_approval` (the same global `anyAwaiting(stages)` signal already driving the header's attention dot) *and* the tab is backgrounded (`document.hidden`), the tab's favicon now pulses — an amber (`--amber`, so it matches whatever skin is active) badge circle blinks on/off over whatever the current favicon happens to be, every 700ms. Stops and restores immediately the moment the tab regains focus.
- **Mechanism:** `compositeAttentionBadge` (`pkg/web/dashboard/src/hooks/use-favicon-pulse/composite-attention-badge.ts`) draws the badge onto a 32×32 canvas over the current `<link rel="icon">`'s image and returns a `toDataURL()` data URL, cached per href. `useFaviconPulse` (same directory) mirrors `useTitleFlash`'s timer/visibility-listener shape, toggling the `<link>`'s `href` between the original and the composited badge. No per-skin assets needed — it composites over whatever icon is currently active.
- Verified end-to-end in a real Chrome tab (not just jsdom, which can't run canvas/`Image` here) via `chrome-devtools` MCP tooling: the badge renders correctly, the href genuinely toggles on the 700ms cadence while hidden, restores and stays restored once visible again, and repaints in a different color when `--amber` is changed live — confirming the color really comes from the active skin's CSS variable, not a hardcoded value.
- A final-review pass caught and fixed a real race: the pulse interval used to start asynchronously (inside the badge-compositing promise's `.then`), so a fast hidden→visible→hidden bounce during the first-ever activation (real image load in flight) could leave an orphaned interval running — pulsing the favicon even after the tab regained focus. Fixed with an idempotency guard (only one interval can ever be live) plus a regression test that reproduces the exact race.
- Spec/plan: `docs/superpowers/specs/2026-07-28-favicon-attention-pulse-design.md`, `docs/superpowers/plans/2026-07-28-favicon-attention-pulse.md`.

### Fix: agent-written `question.json` no longer silently dropped on invalid JSON
- `FindUnansweredQuestions` used to try one narrow repair heuristic (an unescaped `"` inside a string value) and, on any other kind of malformed JSON, silently `continue` — the question file vanished from the poller's view, the stage never reached `awaiting_user_input`, and the agent was left polling for an answer that could never arrive. Root-caused from a real incident: an agent dropped the opening quote before the `options` key (`...,options":[...]` instead of `...,"options":[...]`), and the stage hung in `running` for 12+ minutes with zero trace anywhere in the UI or logs.
- **Fix:** replaced the narrow heuristic with [`github.com/kaptinlin/jsonrepair`](https://github.com/kaptinlin/jsonrepair), which covers a much wider class of agent JSON mistakes (missing key quotes, missing commas, stray unescaped quotes, etc.) — verified against the actual incident's payload. If even that can't recover the file, the question now surfaces as a fallback stub (`Continue anyway` / `Cancel stage` options, raw file contents shown for inspection) instead of vanishing — the stage always reaches `awaiting_user_input`, never hangs silently again.
- `go.mod`: `go 1.26` → `go 1.26.4` (the new dependency's minimum; toolchain fetched automatically via `GOTOOLCHAIN=auto`, no manual Go upgrade needed).

## 2026-07-27

### Fix: kebab menu clipped by the scrollable stages panel
- The new `agent_suggest` kebab (⋮) dropdown was positioned `absolute` relative to its row, nested inside `#stages-panel`, which scrolls (`overflow-y: auto`) — a stage row near the bottom of the visible list opened a dropdown that got visibly cut off by the panel's edge (both axes: setting only `overflow-y` makes `overflow-x` compute to `auto` too, per the CSS overflow spec).
- **Fix:** the dropdown now renders through a `createPortal` into `document.body` (the same technique `Maximizable` already uses for full-screen panels), positioned from the button's `getBoundingClientRect()` — immune to any ancestor's scroll/clip. Closes on an outside click or on scroll (a fixed-position portal doesn't track its anchor while scrolling, so closing rather than repositioning keeps a one-item menu simple).

### Fix: dashboard occasionally failed to auto-advance to the next active stage
- `useStatus`'s polling (every 3s) and its WS-triggered `refresh()` both fire independent `fetch('/api/status')` calls — under a burst of near-simultaneous transitions (e.g. a planning-only stage completing and unblocking its dependent in the same instant), multiple requests can be in flight together, and their responses aren't guaranteed to resolve in the order they were sent. If an older request resolved *after* a newer one, it silently rolled the displayed state back to a stale snapshot — and since the sidebar's auto-advance-on-`done` is a one-shot edge trigger, a stale snapshot missing the newly-active downstream stage meant the UI was stuck showing the finished stage until the user clicked away manually.
- **Fix:** `useStatus.load()` now tags each request with a monotonic generation counter and discards any response that isn't the most recently *issued* request by the time it resolves — the freshest request always wins, regardless of network arrival order.

### New (experimental): `agent_suggest` — send a note to a running stage
- Previously `Revise` only worked at the `awaiting_approval` checkpoint. With the new `experimental.agent_suggest` config flag (or env `AFM_EXP_AGENT_SUGGEST=1`), a stage can also be redirected while it's actively `running`, via the dashboard's new kebab (⋮) menu or `POST /api/stages/{id}/revise`.
- **Mechanism:** the FSM's `EvRevise` now also accepts `running` (previously only `awaiting_approval`). `Revise` durably transitions the stage to `revising`, saves the note to `feedback.md`, and signals a fresh per-attempt interrupt channel (`Orchestrator.interruptChans`). The executor forwards a real `SIGINT` to the agent subprocess (`executor.Config.InterruptCh`, sentinel `executor.ErrUserInterrupted`) instead of the abrupt SIGKILL a context-cancel would give — the agent finishes its current step, then exits cleanly. `runWithRetry` detects the sentinel and restarts the same phase through one of three new `run<Phase>WithFeedback` functions (implementation/review/autonomous — planning already had one), folding the note into the phase's retry context.
- **Recovery, and a live-run race, closed:** crash-recovery (`recovery.go`) now detects which phase was actually interrupted (by `*.session.json` mtime, extended to the autonomous track) instead of always assuming planning. A subtler race — the agent completing naturally at almost the same instant a note was sent — used to strand the stage in `revising` forever until the next process restart; `onAgentCompleted` now reconciles that case the same way crash-recovery already did.
- Off by default. With the flag off, the dashboard doesn't show the kebab menu and the HTTP endpoint rejects `running` with 400 — behavior for `awaiting_approval` is unchanged either way. `/api/status` gained `agent_suggest_enabled` to drive the frontend gate.
- Verified live end-to-end with a real `afm` binary and a real subprocess (not just `go test`): a real `SIGINT` was delivered (not SIGKILL), `feedback.md` was persisted with the exact note, the restarted phase's agent actually saw the note, and a concurrent double-click on "send" was rejected cleanly (second call gets 400, no double-signal, no corrupted feedback file).
- Spec/plan: `docs/superpowers/specs/2026-07-27-agent-suggest-design.md`, `docs/superpowers/plans/2026-07-27-agent-suggest.md`.

### Fix: a stage further down a failed dependency chain couldn't be retried
- `runAutonomousAgent` never created its own stage directory or wrote `autonomous.flag` (unlike `runPlanningAgent`/`runReviewAgent`, which both do). When a stage failed and cascaded a `blocked_by_dep` failure to stages further down the chain, retrying those downstream stages hit `open .../plan.md: no such file or directory` for any that were on the autonomous track — the directory/flag it needed simply didn't exist yet.
- **Fix:** `runAutonomousAgent` now creates its `stageDir` and writes `autonomous.flag` up front, mirroring the other phase runners.

### Fix: misplaced `question.json` no longer hangs a stage forever
- `relocateMisplacedQuestions` used to find a misplaced dialog question by parsing `Write` tool-use events out of the agent's stream-json log — so a question wasn't found (and the stage hung forever in what looked like `running`) whenever the agent created the file via Bash (`echo`/heredoc) instead of the `Write` tool, or a wrapper's console-diagnostics happened to interleave badly with the parser.
- **Fix:** the poller now scans the filesystem directly (stage dir + the flow's `root_dir`, non-recursive, throttled) for both known ways an agent can hide a question file from it: writing outside `$AFM_STAGE_DIR` entirely, or naming it by the stage's own ID instead of the canonical phase prefix (`planning`/`implementation`/`review`/`autonomous_execution`). Either way, the file is normalized to the canonical name plus a dangling symlink at the path the agent is actually polling, so the bash wait-loop finds its answer. A follow-up fix (`ownAnswer` check) stops the poller from reopening a question from a *previous* phase that was already answered.

### Fix: dashboard event feed no longer empties on page refresh
- The event feed lived only in the browser's WebSocket session state — reloading the dashboard (or a flaky connection) lost all history, even though the run was still going.
- **Fix:** new `GET /api/events` replays history from `events.jsonl` (+ a new `notices.jsonl` sidecar for `agent_completed`/`context_warning`, which — like `supervisor.jsonl` — doesn't touch the durable `events.jsonl` source of truth) and the frontend now fetches it on mount, merging with whatever the live WebSocket already delivered (capped at 200 entries, deduplicated).
- **Live events now carry a real sequence number.** `Store.Apply`/`FSM.Apply` thread the transition's actual log-assigned `seq` all the way to the WebSocket-published event (previously only the REST replay had it), so the frontend's merge/dedup keys on the real `seq` when present — a firmer join than the earlier content-based fallback (still used for event types with no underlying transition, like `agent_action`).

### Fix: Docker mode no longer orphans the container on Ctrl-C
- When `afm` runs in Docker mode and the host process received `SIGINT`/`SIGTERM`, the signal wasn't forwarded into the container — the host process could exit while the container (and the agents inside it) kept running, orphaned.
- **Fix:** the Docker launcher now installs a signal handler before starting the container process and forwards `SIGINT`/`SIGTERM` to it, then waits for it to actually exit before returning.

## 2026-07-24

### Dashboard micro-animations (subtle, informative, cross-theme)
- Added a layer of small, one-shot-on-event animations that carry information (what changed / where to look / that work is progressing), not decoration. All live in the shared `base/*.css` via design tokens, so every theme (coffee/goga/novacorps) inherits them; all respect `prefers-reduced-motion` (motion off, functionality intact).
- **Flow clarity:** a stage's status dot animates when it finishes (fill + check + flash) with a pulse "travelling" down the connector to the next stage; new event-feed rows fade in; the newly-active stage fades in. (The progress bar's smooth fill + shimmer already existed.)
- **Feedback on your actions:** Approve/Send/Retry buttons show a ripple + "✓" success morph; a plan/dialog line's comment marker pops and its amber border slides in; the dialog frame glows once when the agent asks a new question.
- **Atmosphere:** the palette cross-fades when you toggle light/dark; a compact "thinking" indicator appears while the selected stage is running; the connection dot pulses while the WebSocket is reconnecting.

### New default dashboard theme: `coffee` (warm coffee / valve-glow)
- The dashboard's default skin is now **`coffee`** — a warm coffee palette with a "valve-glow" amber dark mode (glowing filament accents on active stages, progress, and running status) and a cream "latte" light mode; the user-dialog accent is a matcha green. Light/dark is toggled inside the dashboard, independent of the theme.
- All three built-in themes are selectable via `theme:` in `.afm/config.yaml`: `coffee` (default), `goga`, `novacorps`. Empty/unknown falls back to `coffee`. The previous default `novacorps` is still available with `theme: novacorps`.
- Implementation notes: a skin is a single token file (`skins/coffee/index.css`) that imports the shared `base/*.css` and supplies the palette plus a recolor of base's hardcoded accent fills. The server's skin selection (`pkg/server`, `pkg/config` `EffectiveTheme`) was updated so the baked-in default and the `theme:`-driven rewrite agree on `coffee`, and so `goga`/`novacorps`/custom `skin_dir` all keep working.

### Fix: dialog question and review plan no longer mangle code blocks / tables
- The pending dialog question and the review-mode plan render markdown **line by line** (so each line is clickable for comments). That path only handled inline markdown, so multi-line blocks broke: the dialog question had **no** fenced-code handling at all — an agent's ` ```diff `/YAML contract came out as stray literal `` ```diff ``/`-old`/`` ``` `` paragraphs, so it looked "cut" and no contract was readable; markdown tables (in both the plan and the question) rendered each `| … |` row as a separate paragraph with the `|---|` separator shown literally ("мешанина"). This regressed when per-line commenting replaced the old full-markdown rendering of the question.
- **Fix:** a shared block parser (`parseLineBlocks`/`nextLineBlock` in `plan-panel/markdown.ts`) now collapses fenced code **and** GFM tables into a single block (full `md.render`), anchored to their first source line — click-to-comment is preserved, and code/tables render intact in both the dialog question and the review plan. Added `.line-content table` styling.

### Fix: event feed no longer floods with duplicate status rows
- Consecutive identical stage-status changes (e.g. a stream of "TASK-REVIEW → ready") are now collapsed in the feed. The backend records each transition once; reconnect/debounce repeats no longer pile up as separate rows with drifting timestamps.

### Fix: a completed stage stays selected when you click it
- The auto-advance logic fired on every selection change and yanked you off any `done` stage, so clicking an earlier finished stage during a run bounced you straight back to the active one — you couldn't inspect its log/plan/dialog. It now advances only when the **currently selected** stage itself transitions to `done`; manually opening a finished stage sticks.

### Fix: finished flow no longer shows the last stage as "in progress"
- The animated amber selection indicator in the sidebar (pulsing bar + running scanline) played for any selected stage regardless of status, so after a flow finished its last (selected) stage looked perpetually in progress. The selection indicator is now static for `done`/`failed` stages (selection is still visible, just without the activity animation).

## 2026-07-23

### Dashboard: remove a line comment with an ✕
- A comment left on a plan line (or a dialog question line) now has an ✕ button in its header — click it to remove the comment in one click, without reopening the edit form. Previously the only way to drop a comment was: click the line → open the form → "Delete".
- In the dialog, removing the last remaining comment brings back the normal answer UI (option buttons + ▸ SEND) instead of "Send feedback" — the switch is driven by the comment count.

### Fix: retry context no longer clipped by `truncate_output`
- When a stage was retried (after a rate-limit / server error), the "previously completed actions" block in the retry prompt was built from the human-readable `<phase>.log`, whose per-action detail is truncated by `executor.truncate_output`. With a small `truncate_output`, a retried agent saw an abbreviated view of its own prior work.
- **Fix:** retry context is now built from the raw, untruncated `<phase>.jsonl` stream. `truncate_output` still applies to the log and dashboard event feed as designed — only the retry continuation prompt sees the full detail.

### New: explicit warning when a dependency's plan is missing
- `CollectDependencyPlans` used to silently substitute `(plan not available)` into a stage's prompt when a dependency's `plan.md` / `execution_summary.md` was missing or empty — the operator had no way to notice the downstream stage was running with degraded context.
- A `context_warning` event is now published to the dashboard event feed (distinct amber styling), naming the dependency whose plan was missing. The stage still runs; the loss of context is just no longer invisible.

### New config: `executor.truncate_output` (default: no truncation)
- Agent tool-action output (text blocks, Bash commands) logged to `<phase>.log` and the `agent_action` event feed was previously always truncated at hardcoded lengths (100 chars for text, 80 for Bash/other tool details) — permanently, not just a display convenience (the full-screen dashboard view and the API don't recover it; only the raw `<phase>.jsonl` stream kept the untruncated original).
- New `executor.truncate_output` config (default `0` = no truncation; set to `N` to cap logged text/Bash-command detail at `N` chars, matching the old hardcoded behavior when set to 100 or 80).

### Fix: empty stage badge in dashboard event feed
- For a stage without its own `command` (uses the default client), `agent_action` events (Bash/Read/Skill/text) went out with an empty `stageId` — the dashboard didn't render the stage badge, even though status-change rows had one. Cause: `runnerFor` returned a shared runner whose `OnAction` was bound to an empty stageID.
- **Fix:** each stage now gets a per-stage runner with the correct stageID (the injected runner stays test-only). This also fixes attribution for parallel stages.

### New flow field `root_dir` — project root for agents
- `flow.yaml` can now set `root_dir` — the working directory (CWD) agents run in. Needed when the `afm` process's CWD doesn't match the project root (e.g. Docker setup: sources in `/workspace`, `.afm/` elsewhere). Without it, relative project paths (`docs/arch/…`) resolved against different roots for different stages → one stage writes a file, another can't find it.
- A relative `root_dir` resolves from the afm root (`--dir`); empty keeps prior behavior. `AFM_STAGE_DIR` (dialog files) stays tied to the afm root regardless. See README, "The flow.yaml file" section.

## 2026-07-22

### GitHub CI + automatic release on push to main
- Tag `v0.5.6` synced with upstream; further development happens in this (public GitHub) repo.
- `.github/workflows/ci.yml`: `validate` job (build+test+lint) on every push/PR; on push to `main`, the `auto-release-tag` job automatically bumps the patch version and pushes a tag using `RELEASE_TOKEN` (not the default `GITHUB_TOKEN` — otherwise the tag wouldn't trigger another workflow, a GitHub safeguard against loops).
- `.github/workflows/release.yml`: triggered by any `v*.*.*` tag (auto or manual `make release-minor/major`) — builds a multi-arch (`linux/amd64`+`linux/arm64`, via `docker/setup-qemu-action`) docker image to Docker Hub, plus `goreleaser`: cross-platform binaries, GitHub Release, Homebrew cask.
- `scripts/release.sh` simplified — no longer builds docker itself, only bumps the version and pushes the tag; all building now lives in `release.yml` (a single release entry point regardless of tag source).
- New: `brew install --cask akopichin/afm` (tap `akopichin/homebrew-afm`, `.goreleaser.yml` → `homebrew_casks:`). The post-install hook strips `com.apple.quarantine` and ad-hoc signs the binary (`codesign -f -s -`) — without both steps macOS kills the downloaded binary (`SIGKILL`); codesign alone isn't enough.

## 2026-07-21

### Hard autonomous track: `agents: [auto]`
- A stage's YAML can now statically declare the autonomous track — `agents: [auto]`. The stage runs directly via the autonomous agent, **skipping the supervisor's LLM decision and the fallback** to normal phases (no `plan.md`, no approval, dialog still available, writes `execution_summary.md`). For cases where the supervisor doesn't always classify autonomy correctly.
- Validation: `auto` must be the stage's only agent; `auto` + `supervisor: true` → parse error (conflicting intents). See `docs/superpowers/specs/2026-07-21-auto-phase-design.md`.

### Dashboard: comments on questions (like on plans)
- The dialog channel now supports clicking question lines and leaving per-line comments — same as the plan panel. Once at least one comment exists, the options and free-text answer field are hidden and a single **"Send feedback"** button appears: clicking it sends the comments (line quote + text) to the agent as the answer.
- **Ctrl/Cmd+Enter** in the dialog answer field submits the answer.
- **Dark theme by default** (previously taken from the system; the manual toggle is kept).
- **Full-screen logs** — an expand button like dialog/plan have; lines are truncated less, and not truncated at all in expanded view.
- **Project description in the header** — `/api/status` returns `description` from the flow root; useful for telling multiple running pipelines apart.
- The "↓ to latest" button is now labeled "↓ latest"; the dialog window scrolls to the end when expanded.

### Reliability: `events.jsonl` integrity
- **A truncated last record missing the trailing `\n`** (newline lost on crash) is now safely truncated instead of extending the log with a null byte and then quarantining it.
- **Corruption in the middle of the log** is now handled consistently on the `afm run` and `afm check`/run-lookup paths (single parser): the read path no longer silently falls back to a stale prefix — it signals `ErrCorruptLog`; `FindLatestRunForStage` no longer silently falls back to an older run.

### Internal: orchestrator refactor + test harness
- `pkg/orchestrator/orchestrator.go` was split from a god-file (1625→~400 lines) into focused files (concurrency/dialog_poller/agents/scheduling/control_api/supervisor_track/runner_factory) — a pure move, no behavior change. The phase domain vocabulary moved into `pkg/flow` (single source of truth). Deduplicated the autonomous-track helper (`startWithSupervisor`) and phase lists (`dialogPhases`).
- Added a scenario-driven integration test harness with a "synthetic" model (`pkg/orchestrator/scenario_*_test.go`): declarative happy-path and failure scenarios (mis-prefixed/misplaced question, stuck dialog, corrupt log, wrong supervisor track) to catch regressions across versions. Also closed coverage gaps (`afm check`/`list`, ErrRunLocked CLI, resume-from-revising, MaxParallel).

## 2026-07-20

### Fix: `startReadyStages` could launch the implementation agent for an autonomous stage
- Retrying a failed autonomous stage (`retryStage`) transitions it `Pending → Ready` via `EvReady`, then itself takes `EvStartRun`. In the narrow window between these two transitions, a concurrent call to `startReadyStages` from another event-loop branch (e.g. `onAgentCompleted` for a sibling stage) could win the `EvStartRun` CAS first — and `startReadyStages` blindly launched `runImplementationAgent` for any Ready stage, without checking `autonomous.flag`. `runImplementationAgent` reads `plan.md`, which an autonomous stage doesn't have → the stage failed with `open .../plan.md: no such file or directory` instead of re-running autonomously.
- **Fix:** `startReadyStages` now checks `isAutonomousStage` before spawning and launches `runAutonomousAgent` for such stages — symmetric with the existing checks in `recovery.go` and in `retryStage`.
- The regression reproduced reliably (5/5) in `TestIntegration_RetryFailedAutonomousStaysAutonomous`; after the fix the test is green (5/5 in a row, `-race`).

### goga-accept: CODEMANIFEST sync (second pass)
- `assets.ReadPrompt`: the manifest didn't reflect the third return value `fromOverride bool` (prompt source, for logging).
- `pkg/docker.ScanCommands`: the manifest didn't reflect the third parameter `generated map[string]bool` (commands covered by the autoShim wrapper).
- `pkg/orchestrator.Orchestrator.Retry`: the annotation didn't describe the retry branch for autonomous stages or the session/jsonl cleanup for interactive ones.
- `cmd/afm`: the manifest documented a nonexistent local helper `findLatestRunDir(stageID)` — approve/retry/revise actually call `state.FindLatestRunForStage` (added to `pkg/state/CODEMANIFEST`).
- `pkg/web/dashboard/src/app`: `App()` didn't document the `status === 'failed'` exception for hiding `showPlan` on an autonomous stage — the Retry button in PlanPanel must stay available for a failed autonomous stage too.

### UI: theme toggle moved from footer to header
- The dark/light button (`useThemeMode`, ☾/☀ icon) moved from `Footer.tsx` to `FlowHeader.tsx` — now in the header's top-right corner, next to the WS connection indicator, instead of the footer at the bottom. Behavior and appearance unchanged (same `.icon-btn`, same `aria-label`, same `localStorage` persistence), only the render location changed.
- `skins/base/header.css` (source `public/skins/base/header.css`, copied to root by `vite build`): added a column to `#header { grid-template-columns }` and spacing `#header .icon-btn { margin-left: 4px }` for the new button.
- `Footer.test.tsx`/`FlowHeader.test.tsx`: the theme-toggle test moved along with the button.
- CODEMANIFEST `footer`/`flow-header` synced with the code (`goga lint`/`goga contract` confirm no drift).

### Data race on package-level globals (websocket keepalive + retry)
- **`pkg/server` (websocket):** `wsPongWait`/`wsPingPeriod`/`wsWriteWait` were package-level `var`s that tests mutated between connections. Server goroutines (`PongHandler` in `readPump`, the ticker in `writePump`) read them on every iteration → data race against test writes (goroutines from a previous connection were still alive). **Fix:** snapshot the values into locals at the start of `readPump`/`writePump` (keepalive is fixed for the connection's lifetime — no need to re-read globals). `TestWebSocket_ClosesSilentClient` is now green under `-race`.
- **`pkg/orchestrator` (retry):** `RetryBackoff`/`MaxRetries` had the same problem. Agent goroutines (`runWithRetry`) outlive `Run()`'s return (it doesn't wait for them), and tests restored the globals in `t.Cleanup` → a race in `TestIntegration_RetryExhausted` under `-race`. **Fix:** `RetryBackoff`/`MaxRetries` are snapshotted per-instance in `New()`/`NewSupervisor()` (`Orchestrator.maxRetries`/`retryBackoff`, `Supervisor.maxRetries`/`retryBackoff`); `runWithRetry` and `EvaluateStage` read the instance's immutable fields instead of the globals. The package-level `RetryBackoff`/`MaxRetries` remain as defaults, including for tests.

### Lint: goconst + identical-switch-branches
- `supervisor.go`: the literal `"autonomous_execution"` replaced with the constant `phaseAutonomous` (goconst).
- `orchestrator.go`: identical `case phaseImplementation` and `case phaseAutonomous` branches (both did running→done) merged (revive `identical-switch-branches`).
- `golangci-lint run ./...` = 0 issues; `setstatuslinter` clean.

### Test: stale `TestIntegration_DialogViolationDetected` → relocate
- The test checked **old** behavior (fail-fast via `detectDialogViolation` when `question.json` was written outside stageDir), replaced by auto-relocate in commit `2a759dd`. Because of that, the mock (emitting a Write event with no real file) made the stage hang → 15s timeout. **Fix:** rewritten as `TestIntegration_MisplacedQuestionRelocated` — the mock creates the file in the wrong directory, and the test checks that the poller relocates it into stageDir and the stage moves to `awaiting_user_input`. `CLAUDE.md` docs updated to match the current relocate behavior.

### goga-accept: CODEMANIFEST sync
- `pkg/state/CODEMANIFEST`: `SetApplyHook(h TransitionCallback)` → `SetApplyHook(h)` — the `TransitionCallback` type doesn't exist in the code (a dangling reference; the real signature is `func SetApplyHook(h func(Transition))`); aligned with the sibling convention `SetExecFunc(f)`.

## 2026-07-16

### Supervisor agent — auto-assessing stage autonomy
- A stage with `supervisor: true` is assessed at start by an LLM supervisor: can it run **autonomously** (a single step through the attached skill — writes `execution_summary.md`, skipping planning/approval/review) or does it need the standard multi-phase cycle. The decision is written to `<runDir>/supervisor.jsonl` (`events.jsonl` is untouched).
- **Fallback safety:** any LLM-call error (timeout, bad JSON) → safe fallback to base phases. 529/502/503/504 are survived via retry (see below). The supervisor can **only shorten** phases, never extend them. Inline artifacts → always the standard track.
- **Config:** `flow.supervisor_command` (e.g. `glm47`) > `config.supervisor.command` > `config.client.command`; `stage.supervisor: true` + optional `stage.supervisor_prompt`. Prompt template: `assets/prompts/autonomous.md`.
- **FSM:** new transition `EvSupervisorApproved` (planning→ready), bus event `EventSupervisorDecision`. Resuming autonomous stages (`autonomous.flag` + `execution_summary.md`) handled in `recovery.go`. `CollectDependencyPlans` reads `execution_summary.md` instead of `plan.md` for autonomous dependencies.
- **Robust parsing:** `Supervisor.parseDecision` extracts the decision JSON from: raw JSON / claude envelope `{"type":"result","result":"…"}` / claude event array `[…]` / ```json fences. Covers both `claude --output-format json` shapes (container — single envelope, host — array).
- Spec/plan: `docs/superpowers/specs/2026-07-16-supervisor-agent-design.md`, `docs/superpowers/plans/2026-07-16-supervisor-agent.md`.

### Fix: supervisor LLM call + claude wrappers for `--output-format json`
- **RunJSONQuery** (`pkg/executor`) inherited `e.cfg.ExtraArgs`, which `executor.New` defaults to `DefaultClaudeArgs` (`--print --output-format stream-json --verbose --dangerously-skip-permissions`). That `stream-json` conflicted with the supervisor's `--output-format json` → claude exited 1. **Fix:** a clean invocation `-p <prompt> --output-format json` without ExtraArgs, plus stderr captured into the error (diagnostics).
- **docker wrapper** (`pkg/docker/wrapper.go`): `--include-partial-messages` is now added **only when `output-format=stream-json`** (previously always — which gave `requires --output-format=stream-json` for the json call). The same fix applied to host wrappers `glm47/51/52` (ai-free): partial only with stream-json, not with `-p`.
- Live validation: `afm run` in docker mode with `feature.yaml` (`supervisor: true`, `supervisor_command: glm47`) — `supervisor.jsonl` now contains a real decision (`decision=standard`, reasoning); before the fix it silently fell back on every stage.

### Supervisor: UI visibility + retries + autonomous dialog
- **Supervisor now retries transient errors** (529/502/503/504) with the same `RetryBackoff`×`MaxRetries` as stage agents (`EvaluateStage`), instead of falling back immediately. On non-retryable errors it still fails straight to fallback.
- **`validateDecision` is strict only for autonomous** (`== ["autonomous_execution"]`); for the standard phase it's advisory (`DetermineStagePhases` returns base phases anyway). Removed a false fallback that triggered when the LLM wrote base phases as a single string `"planning implementation"` (an artifact of Go-slice rendering) — a valid decision no longer gets hidden from the log/UI. `BasePhases` now renders as JSON `["planning","implementation"]`.
- **Supervisor decision is now published to the UI for both tracks** (`EventSupervisorDecision` + `supervisor.jsonl`); previously the standard track wasn't published — the UI never saw the resolution. In the dashboard, `supervisor_decision` gets its own highlight (`.feed-entry.supervisor`) in the Event feed.
- **Autonomous-agent logs now visible in the middle "Log" panel**: `handleLog` (`/api/stages/<id>/log`) and `buildDialogEntries` now read `autonomous.log`/`autonomous.jsonl` (previously only planning/implementation/review → the panel was empty for autonomous stages).
- **The autonomous phase supports dialog**: `phaseAutonomous = "autonomous_execution"` — a single phase with no planning/impl/review (the skill does everything itself, writes `execution_summary.md`), BUT the skill can still ask the user via the same file-based dialog protocol (questions `autonomous_execution.q<N>.*`, a valid phase, resume via `onUserAnswered`). The runner gets `AFM_STAGE_DIR`, the prompt includes `<interactive_rules>`.
- **Persistent supervisor-decision badge** in the stage header in the dashboard (the decision stays visible even after the event scrolls out of the feed).
- **Fix for host-mode `supervisor_command`**: the wrapper is now generated even if no stage uses the command as an agent; the secret is resolved in the host branch too (`UsedRecipes`).

## 2026-07-15

### Retry on 529/502/503/504 + removal of proxy and accounting
- `orchestrator.Classify` now classifies `API Error: 529/502/503/504` (raw text from glm wrappers) as `ClassRetryable` (previously `ClassFatal` → the stage failed). 500 stays fatal.
- The built-in reverse proxy (`pkg/proxy`) is fully removed: the ZAI transform is redundant after adding retry, and routing isn't needed (autoShim wrappers bake in the direct upstream URL). Removed the associated threading infra in `run.go`/`orchestrator`/`executor`/`docker`.
- Token accounting (`pkg/accounting`) is fully removed: it lost its data source without the proxy. Removed `/api/usage`, the dashboard `ConsumptionPanel`, and config `proxy`/`pricing`/`accounting`.
- **Backward compat:** `yaml.Unmarshal` is lenient → old configs with `proxy`/`pricing`/`accounting` still parse (the sections are silently ignored). `autoShim:false` is neutral (glm wrappers already went direct). Usage accounting is deferred.

### claude wrappers: bounded retry + stream-json + `--bare` (config `claude_bare`)
- **Bounded retry loop** (`pkg/orchestrator/retry.go`): fixed `RetryBackoff=5s` × `MaxRetries=15` (as in ralphex), replacing the previous exponential `[5s,10s,30s]` (4 attempts). z.ai 529 is transient; this survives the overload window. Confirmed: claude sends `stream:true` itself (via `--output-format stream-json`), so force-streaming isn't needed.
- **`--output-format stream-json` + `--include-partial-messages`** added to generated claude wrappers (`pkg/docker/wrapper.go`): covers non-interactive stages (which the executor doesn't pass ExtraArgs to) and gives partial deltas. `--output-format` is deduplicated (interactive stages already get it via the executor).
- **`--bare` + config `client.claude_bare`**: `--bare` = claude Code minimal mode (skips CLAUDE.md/hooks/skills/memory), body ~4 KB instead of ~127 KB (lower load on z.ai). **BUT `--bare` breaks the Skill tool** — goga-* skills stop resolving (the agent has to imitate them itself). So **default is `claude_bare: false`** (skills matter more). `claude_bare: true` is for flows WITHOUT skills.

### `type: cursor` — Cursor Cloud Agents API
- The Cursor Cloud API (`api.cursor.com`) **has no** synchronous OpenAI `/v1/chat/completions` (returns 404) — it's a **Cloud Agents API**: an async, run-based API where "chat" means starting a cloud code agent. So `type: openai` (which hits `${BASE_URL}/chat/completions`) **never worked and cannot work** with Cursor. The historical note about "Cursor via `api2.cursor.sh`" under `type: openai` was wrong — removed.
- New recipe type `type: cursor` → a wrapper with `CURSOR_*` env (`CURSOR_API_KEY`/`CURSOR_BASE_URL`/`CURSOR_MODEL`) and `exec /usr/local/bin/cursor-as-claude`. The adapter: reads the prompt from stdin → `POST /v1/agents` (no-repo, `mode:"agent"`) → polls `GET /agents/{id}/runs/{runId}` until a terminal status (`FINISHED`/`ERROR`/`CANCELLED`/`EXPIRED`) → emits claude stream-json (an `assistant` envelope with the `result` text + a `result` event) → archives the agent (best-effort, to avoid leaving clutter). `model: auto` (or empty) → the `model` field is omitted, Cursor uses its default.
- `auth.to` for cursor is any `env:VAR` (conventionally `CURSOR_API_KEY`); `url` is required (`https://api.cursor.com/v1`). Doesn't require `claude` in PATH (unlike openai). Requires `jq`+`curl` in the image. Tests: `TestAgentRecipe_CursorType`, `TestCreateWrappers_CursorTemplate`/`_CursorNoClaudeRequired`.
- **Note:** the first response takes ~30–90s (cloud-VM startup when the agent is created); the run itself is fast afterward (`durationMs` in seconds). Tolerable for interactive dialog, but not instant.

## 2026-07-14

### Docker `autoShim` — generated wrappers without mounting
- With the flag `docker.autoShim: true` afm **generates claude-compatible wrappers** for recipe agents (`docker.agents.<cmd>`) directly in the container — without `-v` mounting the host binary and without `extra_mounts` for tokens. The real wrappers (`glm47`/`glm51`/`glm52`/`deepseek-v4`) are "model+url+auth+sysprompt → `exec claude`", so they're described as a recipe and regenerated.
- **Recipe:** `model` (required → `ANTHROPIC_DEFAULT_{HAIKU,SONNET,OPUS}_MODEL`, one for all 3 tiers), `url` (gateway), `system_prompt` (`file:<path>` → `--append-system-prompt-file`), `auth.from` (`env:VAR` | `file:<path>` — where afm reads the secret on the host) + `auth.to` (`env:<VAR>` ∈ {`CLAUDE_CODE_OAUTH_TOKEN`,`ANTHROPIC_API_KEY`,`ANTHROPIC_AUTH_TOKEN`}).
- **Data flow:** the host reads the secret and sysprompt content from host-only files → transient env `AFM_SECRET_<CMD>`/`AFM_SYSPROMPT_<CMD>` (bare-form `-e`, value doesn't end up in the `docker run` argv); the container gets `url`/`model`/`auth.to` from the mounted `config.yaml`. The wrapper bakes in `ANTHROPIC_BASE_URL` (by host-match against `proxy.upstream` — z.ai routes through the proxy for 529-protection, deepseek goes direct), substitutes the secret from the transient env, `unset`s it, and `exec`s the absolute `claude`.
- **Unified wrapper-dir** (`docker.CreateWrappers`) = claude proxy-shim + generated wrappers; `proxy.CreateShim` removed. `orchestrator.proxyForCmd` is now generated-aware (`generated` → self-route via the baked `BASE_URL`, wrapper-dir on PATH). `docker.ScanCommands` skips generated (not mounted); `docker.UsedRecipes` — secrets are resolved only for recipes actually used in the flow (no false fail-fast / no leaking secrets of unused agents). Missing secret → fail-fast with the agent's name. `afm-init` adds `.afm/secrets.env` to `.gitignore`.
- **Bonus:** a recipe can describe a docker-only agent whose binary doesn't exist on the host (e.g. `deepseek-v4`) — `autoShim` generates it in the container.
- Spec: `docs/superpowers/specs/2026-07-14-docker-autoshim-design.md`.

### `type: openai` — OpenAI-compatible providers
- A recipe with `type: openai` → a wrapper with `OPENAI_*` env (`OPENAI_API_KEY`/`OPENAI_BASE_URL`/`OPENAI_MODEL`) and `exec /usr/local/bin/openai-as-claude` — a bash translator: reads the prompt from stdin, calls `${OPENAI_BASE_URL}/chat/completions` (stream=true), translates SSE into claude stream-json. Supports Cursor (`api2.cursor.sh`), DeepSeek, local LLMs, and any OpenAI-compatible endpoints.
- `auth.to` for openai is any `env:VAR` (NOT limited to ClaudeAuthEnvVars); `url` is required. Requires `jq`+`curl` in the image (added to `Dockerfile.runtime`).
- Backward compat: empty `type` (or `"claude"`) = previous claude behavior; unknown `type` value → validation error.

### Fix: generated wrapper wasn't found (executor LookPath)
- `exec.Command` resolved the bare command (`glm47`) via `LookPath` against the parent process's (afm's) PATH, while the wrapper-dir (`ProxyShimDir`) was only added to the child's env → `start glm47: executable file not found`. The executor now resolves the command to `ProxyShimDir/<cmd>` (absolute path); for mounted binaries it falls back to the bare name. Regression test `TestRunAgentResolvesWrapperCommand`. Without this fix autoShim didn't work end-to-end.

## 2026-07-13

### Dashboard on React
- The web dashboard rewritten from vanilla JS (`app.js` + `markdown-it.min.js`) to **React 18 + Vite + TypeScript** (`pkg/web/dashboard/src`); markdown-it is bundled in, no more separate file.
- **`go:embed` restricted** to only the served static assets (`index.html`, `assets/`, styles, icons). Previously `dashboard/*` pulled `node_modules` (~96 MB) into the binary — the binary was 163 MB; now **14 MB**.
- **Frontend build wired into `make`**: the `web` target (`npm run build`) is now a prerequisite of `build`/`install`/`docker-build` — the web is always rebuilt and compiled into the binary.
- **`Dockerfile.runtime` multi-stage**: a node stage builds React, a go stage embeds it. `make release-*` now also builds the web (the release image always ships the current dashboard from source).
- `.dockerignore`: `**/node_modules/` excluded from the docker context.

### WebSocket keepalive
- The server pings connections (gorilla `PingMessage` + `SetReadDeadline` 60s + `PongHandler`) and drops "dead" clients; app-level `{"type":"heartbeat"}` every 30s (`pkg/server/websocket.go`, single-writer via `select`).
- Client (`use-event-feed`): auto-reconnect with backoff (existing) + **watchdog** (silence >75s → forced reconnect); heartbeat refreshes liveness but doesn't show up in the event feed.

### Resizable layout and maximize
- Panels built on **`react-resizable-panels`**: 3 columns (`stages | central | feed`) and vertical splits `plan/dialog/log` within central; sizes persisted to `localStorage`. Default 15/60/25 (columns), 30/45/25 (rows).
- **Maximize** (⛶ icon) for plan/dialog/feed panels to full screen via a React portal; internal state (scroll, input) is preserved, `Esc`/✕ collapses.

### "Waiting for user" signal
- For statuses `awaiting_user_input`/`awaiting_approval`: a pulsing stage element in the sidebar + a dot in the header + panel glow + `document.title` blinking in a background tab + auto-scroll of the central column to the waiting panel.

### Auto-scroll for dialog and feed
- Dialog and event feed stay pinned to the bottom as content arrives, until the user scrolls up themselves (a "↓ to latest" button); if a question is awaiting an answer, the dialog scrolls to it (both on load and on a new question).

### Dialog: only Q/A, no agent "thoughts"
- The dialog section no longer includes agent `text` blocks from the stream-json log (for GLM these are thinking-aloud that duplicated the log panel) — only questions/answers. Reasoning context stays in `LogPanel`. Answer-option buttons highlight the selection (`selected`).

### goga theme after the React migration
- `style-goga.css` rebuilt as `@import "style.css"` + goga design-tokens (previously a separate 1100-line file for vanilla-DOM — broke after the React migration). Both themes now share the structure from `style.css`, goga differs only by palette + overrides; the themes no longer diverge.
- goga overrides: "goga" logo (teal), plain background with no novacorps grid or `.ray`, panels on `--bg-elev`.
- `pkg/server/server.go`: CSS swap for `href="./style.css"` (Vite `base: './'`) — fixes style switching for goga.

### Server tests under React
- `TestServerServesMarkdownIt` → `TestServerServesReactBundle` (markdown-it is in the bundle); `TestServer_IndexDefaultTheme`/`_IndexGogaTheme` updated for the built React `index.html` (`./style.css`, `#root`, theme-class).

## 2026-07-09

### Dashboard theme `goga`
- A second web-dashboard theme, enabled via the `theme: goga` flag in `~/.afm/config.yaml` (top-level). Visually inspired by qarium.ru/goga: dark-blue background `#0A0E1A`, teal accent `#20D4BF`, sans-serif font, rounded corners, no neon decoration. Default theme is `novacorps` (the previous hi-tech mint one). Unknown value → warning + `novacorps`.
- Self-contained `pkg/web/dashboard/style-goga.css` (styled from scratch; `style.css`/`index.html` for the default untouched). Theme delivery — server-side replace of `style.css`→`style-goga.css` and a `<body>` class when serving `/` (no FOUC, no `/api/config`).
- Quarium logo + "Goga" title in the goga theme (CSS: Nova hexagon hidden, `background quarium-logo.png`, `h1`→"Goga" teal via `::before`).
- Consumption-chart palette (`app.js USAGE_COLORS`) read from CSS tokens with a mint fallback — chart is teal in goga, unchanged in novacorps.
- UI translated to English for both themes (`index.html`, `app.js`, CSS `content`).

### `open_browser` defaults to `false`
- `server.open_browser` (in `~/.afm/config.yaml`) now defaults to `false`: the browser is NOT opened automatically on dashboard startup — the URL is printed to the log with a `→ open this URL in your browser to follow the run` hint. `server.open_browser: true` restores the previous auto-open. Works for local runs and Docker (host-side opener).
- Note: macOS 26 "binary-signing issues" (SIGKILL of an unsigned binary) are NOT related to browser opening — fixed by `make install` (ad-hoc codesign), not this flag.

## 2026-07-08

### Global `prompt` (root-level)
- **Root-level field `prompt:`** in `flow.yaml` — a shared instruction injected into the system prompt of **every stage and every phase** (planning/implementation/review): rendered as a `<global_prompt>…</global_prompt>` block right after `</system_rules>`.
- Not to be confused with `stage.prompt` (2026-07-02) — that one addresses a specific stage after `</stage>`; the root one is shared across the whole run.
- Optional: empty/absent → the block isn't written, output is byte-identical to before (backward compatible). Content is escaped (`escapeTags`) — XML tags can't be injected.
- Threading: `flow.Flow.Prompt` → `orchestrator.Options.GlobalPrompt` → `prompts.Inputs.GlobalPrompt` → `Build` (5 call sites in orchestrator).

### Reverse-proxy: silent usage for non-200
- `captureUsage` no longer logs a warning for responses without a usage field — non-200 (errors, 429/529 rate-limit) are silently skipped (`pkg/proxy/proxy.go`). Previously every failed proxy response cluttered the log with an invalid-usage warning.

### Docker image versioning (SemVer + auto-bump)
- `make release-{patch,minor,major}` — versioned release: pushes the immutable `akopichin/afm:vX.Y.Z` and a rolling `:latest`. The tag auto-bumps from the last git tag (`scripts/release.sh`); the git tag is created locally after a successful push.
- Version baked into the binary: `afm --version` (including `docker run … afm --version`).
- `make docker-push` stays dev-only `:latest`. The `dockers` section removed from `.goreleaser.yml` (docker is now the Makefile's job).

## 2026-07-07

### Per-stage consumption accounting (Consumption / Accounting)
- afm tracks agent consumption (tokens / cost / KB) and attributes it to run stages. New package `pkg/accounting`: stage execution windows (`StageWindow`/`LoadStageWindows`), reading `usage.jsonl` and terminal result events, aggregation by metric and time bucket, deriving cost from tokens (`DeriveCost`), a query facade `Accountant.Query`.
- Data source — the reverse-proxy: uniformly captures usage from proxied responses (`UsageRecord`/`ParseUsage` → `usage.jsonl`), `proxy.New` accepts `usageLogPath`. No-double-counting rule: a stage with a proxy record doesn't get a result-usage fallback.
- **Config**: `pricing.models.<model>` (`input_per_mtok`/`output_per_mtok`/`cache_per_mtok`, USD per million tokens; nil/empty → cost hidden, exact model-name match, no fuzzy matching); `accounting.bucket_minutes` (aggregation bucket width, default 5).
- **HTTP**: `GET /api/usage?metric=tokens|cost|kb&stage=<id>` (`UsageHandler` from `Config.Accountant`).
- **Dashboard**: a consumption panel in `pkg/web/dashboard`.

## 2026-07-05

### fix(dialog): interactive stage while awaiting an answer
- An interactive stage no longer fails while waiting for a user answer: the agent may exit before the answer arrives, but the stage stays in `awaiting_user_input` (not `failed`) — `NotifyAnswer` restarts the agent after the answer.

## 2026-07-02

### Stage field `prompt`
- **`stage.prompt`** — an optional field: an explicit instruction to the agent, placed in a separate `<prompt>…</prompt>` block right after the stage context (`</stage>`).
- Unlike `description` (task background/context), this is a direct instruction on what to do. Content is escaped (`escapeTags`) — XML tags (`</stage>`, `</prompt>`, `<plan>`) can't be injected.
- The builder reads `Stage.Prompt` directly (like `description`/`skills`) — no separate `prompts.Inputs.Prompt` field or threading through `Build()` calls in orchestrator.

### Stage `name` in the dashboard
- **`RunState.stage_names`** (id→name, `omitempty`) threaded through the existing `/api/status`; populated from the flow file in `run.go` (works for both new and resumed runs). `SetStageNames`/`Snapshot()` copy the map (`maps.Clone`) — later mutations by caller code don't corrupt store state.
- **UI**: the left panel shows `id` (large, uppercase) + `name` below it in small text; the central panel's title is `name`, else `id`. Stages without `name` look as before.
- **README**: the `name` field corrected to optional (validation doesn't require it); added descriptions of `prompt` and `name` display in the dashboard.

## 2026-07-01

### Embedded skills in the binary
- **`afm install-skills`** — Claude skills (`/afm`, `/afm-check`, `/afm-init`, `/afm-retry`, `/afm-review`) embedded in the binary via `assets.SkillsFS`.
- One-command install: `afm install-skills [--skills-dir <path>] [--force]`. Idempotent — without `--force` existing files are skipped, with `--force` they're overwritten.
- `install.sh` delegates skill installation to the binary with an interactive `[Y/n]` prompt (default is to install).
- `install.sh` UX: explicit error + a `make build` hint if `bin/afm` isn't built; a "Done!" block only shown when skills are installed.

### Docker mode: stabilizing interactive flows
- Runs under **host-uid** (gosu entrypoint): no root-owned writes, volume files belong to the host user; claude allows `--dangerously-skip-permissions`.
- `isatty` check (`golang.org/x/term`) — `-it` only added on a real TTY.
- Dashboard port forwarding; browser opens on the host (host-side opener); `IS_SANDBOX=1`; `extra_mounts` for custom-agent tokens; HOME set after gosu.
- Security: secrets not in argv (`-e KEY` with no value); absolute `--dir` in the container; `.dockerignore`.

## 2026-06-30

### Docker mode
- **afm automatically re-execs itself inside Docker** (`docker.enabled` in config or `AFM_USE_DOCKER=1`).
- `Dockerfile.runtime` (ubuntu 24.04 + node 22 + python 3.12 + go 1.26 + gosu); `make docker-build/push/run`; goreleaser docker.
- Auto-mounting: project + `.afm/`, `~/.claude/`, `~/.afm/`, non-standard agents (`command: glm51` → binary mounted `:ro`); `extra_mounts` for configs/tokens.
- Dashboard reachable from the host (port forwarding `-p`).

### `--dir` and the rename to afm
- Flag **`--dir`** (`AFM_DIR`) — custom directory for `.afm` (runs, flows, config); priority flag > env > current directory.
- Rename **flowmanager → afm**: binary, command, env `AFM_*`, skills `/afm*`. (Repo directory and git name unchanged; module path stays the same.)

## 2026-06-29

### Built-in reverse-proxy
- **The built-in proxy** intercepts agents' HTTP traffic to Anthropic-compatible gateways and applies transforms.
- **`ZAITransform`** — a workaround for `api.z.ai` 529: rewrites a non-streaming request into streaming, collects the SSE, and reassembles it into a single Anthropic JSON response.
- **`CreateShim`** — support for wrapper commands (`glm51` and others): the shim wraps `claude`, the proxy address still reaches the real client even if the wrapper overwrites `ANTHROPIC_BASE_URL`.
- `ProxyConfig` in config: `proxy.enabled/upstream/port/transforms.zai` (nil/absent → enabled, auto-detects `api.z.ai` by host).

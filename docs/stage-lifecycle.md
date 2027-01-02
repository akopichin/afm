# Stage lifecycle

```
pending → planning → awaiting_approval → ready → running → done
                                                  ↓
                                          awaiting_assistants → done
                ↓                                     ↓        ↘ failed
                └────→ awaiting_user_input ←──────────┘
         ↑                                         ↓
         └───────── revising ←────────────────────┘

# autonomous track (agents: [auto]):
pending → running(autonomous_execution) → done

# agent-to-agent wait:
running → awaiting_peer → running

# provider usage limit (also applies during planning and verify):
running → awaiting_quota → running
                         ↘ paused → running (Continue)
```

- `pending` — not started yet; planning starts once all `depends_on` are complete
  (unless `eager_planning: true`)
- `planning` — the AI builds a plan
- `awaiting_approval` — the plan is ready, awaiting approval (web or CLI)
- `ready` — the plan is approved, waiting its turn
- `running` — the AI implements the plan (or runs the [autonomous track](autonomous-track.md))
- `awaiting_assistants` — the stage's own work is finished, but a
  [required helper](collaboration.md) has not passed or been waived; the stage
  completes when the required helper gate closes
- `awaiting_pre_completion` — the stage agent's result passed its completion check and
  the helpers of a [pre-completion review](collaboration.md#pre-completion-review) are
  reviewing it, before verify. A decision `needs_decision` waits for a person; other
  decisions are machine work. Pause and Continue keep the round, Revise drops it and
  resets the correction count
- `awaiting_peer` — the stage agent yielded while waiting for an Agent Mesh reply;
  it resumes when that wait resolves (see [Team conversations](collaboration.md#team-conversations))
- `awaiting_quota` — an agent hit a provider usage limit. afm records the wait in
  the event log and releases the agent's execution slot. With a known reset time,
  it resumes after the reset plus the configured margin; without one, it probes
  again after the configured interval. The same wait can occur during planning,
  execution, or an AI verify step. A parked verify step resumes at that step
  without rerunning the author. Other work using the same provider waits for the
  existing hold instead of making another request. See [Usage limits](config-reference.md#usage-limits).
- `awaiting_user_input` — an [interactive stage](interactive-stages.md) is waiting for
  a user answer; once answered, it returns to the phase where the question was asked
- `revising` — feedback was sent and the AI is reworking: either the plan (from
  `awaiting_approval`), or a `running` stage that just got a note and a graceful
  interrupt (see [Dashboard → Restart with note](dashboard.md#restart-with-note))
- `retrying` — an agent process failed and an automatic retry is scheduled. Known
  rate-limit, server, and network errors get up to 15 retries; an unrecognized
  process failure or idle timeout gets up to 3. A process that could not start
  fails immediately. Delays start at 5 seconds, double up to a 60-second cap,
  and are reduced by up to 20% of jitter. The retry notice shows the actual delay.
  Completion-check corrections and `verify` retries have separate rules.
  For an autonomous stage, a missing or empty `execution_summary.md` can receive
  one Stop hook reminder in the live session and up to two post-exit author
  continuations. Those continuations have their own durable budget; an unreadable
  file fails with its file error. See [Autonomous track](autonomous-track.md).
  A recognized provider usage limit uses `awaiting_quota` instead: waiting does
  not consume the ordinary retry or verify correction budget.
- `hook_failed` — a [`script_before` hook](script-stages.md) exhausted its retries;
  the stage is blocked until you hit **Retry** or **Skip** on the dashboard (a
  `script_after` failure never uses this status — the stage stays `done`)
- `paused` — waiting for you to hit **Continue** on the dashboard: either gated by
  `auto_run: false` on first activation, or manually paused mid-run with **Pause** in the
  stage header. A usage limit also pauses the stage when the provider reports quota
  exhaustion with no reset, its reset exceeds `usage_limit.max_wait`, or
  consecutive refusals without progress exceed `usage_limit.max_waits`.
  Continue makes one immediate attempt;
  another limit can park or pause it again. See
  [Dashboard → Pausing a stage](dashboard.md#pausing-a-stage-before-it-starts).
- `done` / `failed` — complete

## Waiting for a failed dependency

When a stage fails, downstream stages that have not started stay `pending`. Retry the stage that failed.
After it succeeds, each dependent starts once all its dependencies are done and its usual activation gates
allow it. Independent branches can continue. A run without human control finishes with a failed outcome
after independent work drains if only dependency-blocked stages remain. When reopening an older run,
AFM restores stages previously marked failed solely by a dependency failure to pending.

## Exit on stage failure

With [`afm run --exit-on-fail`](config-reference.md#exit-on-stage-failure), the
first stage committed as `failed` stops the run and makes the command exit 1.
Automatic retries do not stop it while the stage is still `retrying`. A failed
required helper that has not been waived also fails its stage after the main
agent finishes; advisory helpers do not. The error names the stage and reason,
and includes the run directory. The event log remains available for resume.

afm cancels active work and waits for its agents to stop, without waiting for
other stages to finish normally or for the dashboard's 5-second hold after the result.
An active neighboring stage interrupted in its agent turn, retry backoff or verification keeps its status
(`running`, `planning` or `retrying`) and continues on the next run.
A `script_before` failure in `hook_failed` and a `script_after` failure on an
already `done` stage do not trigger this option, because neither moves the
stage to `failed`.

On the next `afm run`, `auto_recover: true` (the default) resets failed stages
for another attempt in the same run. With `auto_recover: false`, a resumed
`--exit-on-fail` run returns 1 for an already failed stage before starting
agents. A manual stage **Retry** after a failed required-helper gate starts a
new generation of its required helper tasks. Without this option, the existing
run completion and exit behavior remains in effect.

## Resume on restart

When you invoke `afm run` again, the tool automatically:

- Skips completed stages (`done`)
- Preserves stages awaiting approval (`awaiting_approval`)
- Rechecks the required-helper gate for stages in `awaiting_assistants`, without
  rerunning their completed main agent
- Keeps the round of a stage in `awaiting_pre_completion` with its decision and
  correction count, without rerunning the author
- Restores pending Agent Mesh waits for stages in `awaiting_peer` and resumes the
  stage when its wait resolves; a `running` stage whose turn had already
  yielded on waits (`afm agent wait` answered `yield`) is parked on them
  instead of restarted
- Restores `awaiting_quota` with its recorded wake time; a stage whose wait
  expired while afm was stopped resumes on restart
- Restarts interrupted stages (`planning`, `running`, `revising`, `retrying`)
- Restores autonomous stages (from `execution_summary.md` / `autonomous.flag`)
- Preserves spent autonomous summary reminders and post-exit continuations; an
  interrupted continuation does not gain an extra attempt
- Preserves stages in `awaiting_user_input`: question/answer files survive the
  restart, an unanswered question is shown again in the dashboard, and once answered
  the stage continues
- **Auto-retries `failed` stages** (`auto_recover`, default `true`): if a run was
  interrupted hard enough that a stage landed in `failed` (e.g. the process or Docker
  container was killed), the next `afm run` resets every failed stage back to
  `pending` before doing anything else — no manual `afm retry <id>` needed. All
  failed stages are reset regardless of why they failed; dependency order
  (`depends_on`) is preserved automatically, since a reset stage just re-enters the
  normal pending flow. Set `auto_recover: false` in `.afm/config.yaml` to go back to
  requiring manual `afm retry` for each failed stage.

Approve/revise/retry are durably recorded in the log (fsync) before control
returns — a crash right after approval doesn't lose the intent; recovery continues
from the correct state. See [the event log](internals/event-log.md).

## Budget holds

A stage whose [budget](budgets.md) is reached with `hard` (or, for new work,
`medium`) is held: a started stage is paused with a budget reason, while a stage that has
not started stays pending or ready and is not admitted (`auto_run: false` still
applies); no retry is spent and
it does not become `failed`. It continues when you raise the limit and press
**Continue**, or when a restarted run reads a higher declared limit. Manual pauses
and approvals are not released by a budget resume.

## Repeating a flow

With [flow-level `repeat`](flow-reference.md#repeat-run-successful-flows-again), a
successful pass finishes its run, then afm starts the flow again in a new run
directory. Stages begin from `pending` in the new run; their previous `done`
states are not reset in place. A failed stage, interruption, or storage failure
stops repetition, as does a run held by a `hard` or `medium` budget. A finite `max_cycles` counts passes including the first;
restarting the `afm run` process starts that count over.

Between runs, the dashboard shows the completed run for about five seconds,
then restarts on the same port without waiting for an open tab to disconnect.
There is no configured pause between cycles. Each cycle [stops](#stopping-afm-run)
before the next one starts, so the port is free again by then (a listening socket handed to afm by
[`afm serve`](serve.md) stays bound for the whole process and serves every cycle). On final exit, the usual
5-second dashboard hold applies. An open tab follows the new run automatically; see
[Web dashboard](dashboard.md#following-a-repeated-flow).

## Stopping afm run

When a pass ends — by itself, on `Ctrl+C`, or on a failure — afm keeps the dashboard
and the HTTP API up until the run is drained: the workflow, accepted stage commands,
stage agents, budget pauses, the question poller and the Assistant have all
finished. Only then does it stop the server and close the run.

- **No stop requested** (the run reached its end by itself): afm waits up to
  **5 minutes**. Meanwhile the Assistant works through its accepted queue; a turn
  still running when the time is up is interrupted, and messages that have not
  started stay for the next resume.
- **`Ctrl+C` or `SIGTERM`** (for example from `docker stop`, a process supervisor
  or a CI cancellation) is the same clean stop. If it comes before the stop or
  during the 5-minute wait, that wait ends at once: afm does not wait in the first
  period, and the only pause is the few seconds the engine gives an interrupted
  Assistant turn before it reports the turn still running. If work is still
  running then, afm waits **once, for 30 seconds**, with the server still up. So
  after `Ctrl+C` the wait is about 30 seconds, not two waits of 30 seconds.
  A stage whose agent turn, retry backoff or verification the stop interrupts is
  not marked `failed`: it keeps its status (`running`, `planning`, `retrying`, or
  `awaiting_user_input` for the check of an abandoned question), the feed shows
  "Verify interrupted" for a stopped verify step, and the next `afm run` continues it.
- If something is still running when the first wait ends, afm names it and waits
  once more with the server still up. After `Ctrl+C` that is the 30 seconds above:
  `afm: shutdown: assistant still running; waiting up to 30s more`. Without a stop
  request it is another 5 minutes, and a `Ctrl+C` then ends that wait at once and
  stops without a drain. Work that finishes at any point within the wait ends the
  stop normally.
- The first wait can run a few seconds past its time: the engine gives an
  interrupted Assistant turn a few seconds before it reports the turn still
  running. The second wait ends on time.
- If the second wait is not enough either, afm stops the server at once,
  dropping open connections (dashboard tabs included). It then names the work
  the engine reported last as still running, which for an interrupted Assistant
  turn can take a few more seconds, and closes the run:
  `afm: shutdown: assistant did not finish; stopping without a drain`. Work that
  ends only after the second wait still counts as not finished.
- After a drain that finished, afm stops the server and waits up to **15
  seconds** for the requests still in flight; a client stuck in the middle of a
  request cannot hold the process. Past that the remaining connections are
  dropped, afm prints `afm: server shutdown: requests still open after 15s, their
  connections dropped: …`, closes the run, and the command does not exit with `0`.
- The command then exits with code `1`, unless the run already set its own code
  (`130` for an interrupt, also between repeat cycles; `1` for
  [exit on failure](#exit-on-stage-failure); `75` for a
  [budget hold](#budget-holds)). A repeated flow starts no further cycle and
  removes no old runs. The next `afm run` resumes the run as after an
  interruption.
- A signal that arrives while afm is still preparing the run ends the preparation, runs
  the usual cleanup and exits with code `130` and `afm: interrupted before the run
  started`. No run or container is started. Waiting steps end at once: loading `--task`
  (including waiting for `--task @-` on stdin and for `--task @file`, even a named pipe
  nobody writes to), preparing a `--pipeline` package, creating the worktree and, in
  [Docker mode](docker.md), the browser image probe and the pause between `docker run`
  retries. The credential check, the skill mounts, the file browser manifest and the
  creation of the managed browser are short synchronous steps that do not watch for the
  stop, so they may still run after it; afm checks for the stop before it opens the
  dashboard tab and before each `docker run` attempt. Once the container is running, afm forwards the signal to
  it once and waits for its exit.
- A host that interrupts `afm run` (the [`afm serve`](serve.md#cancel-and-release) cancel)
  waits for all these periods, 110 seconds in total, before it kills the process.
  `docker stop` on a running container must wait as long: afm starts the container with
  `--stop-timeout=120`, so a plain `docker stop <container>` does (a container started by
  an earlier afm needs `-t 120`).

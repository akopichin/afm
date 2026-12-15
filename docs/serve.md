# Serve: one MCP host for every run

`afm serve` is a persistent process on `127.0.0.1` that serves the
[Model Context Protocol](mcp.md) for **all** afm runs on this machine. An AI client
connects once and can list runs, start new ones, attach runs started elsewhere and
control any of them by `run_id`.

```bash
afm serve                      # MCP on http://127.0.0.1:8100/mcp, all groups
afm serve --port 0             # pick a free port; it is written to ~/.afm/serve/host.json
afm serve --mcp-allow read     # list and read only
```

```json
{
  "mcpServers": {
    "afm": {"type": "http", "url": "http://127.0.0.1:8100/mcp"}
  }
}
```

Clients that only speak stdio use `afm mcp serve --connect http://127.0.0.1:8100`
(the [bridge](mcp.md#stdio-bridge-afm-mcp-serve) accepts the host as well as a single run).

## Flags

| Flag | Meaning |
|---|---|
| `--port` | Loopback port of the MCP endpoint. Default `8100`; `0` picks a free one. |
| `--mcp-allow` | Permissions of the host: `reply`, `stages`, `approve`, `budget`, `runs`, or `read` for read-only. Default: all groups. |
| `--config` | Serve config file. Default `~/.afm/serve.yaml`. |

Only one host runs per user. A second `afm serve` exits with code 1 and names the pid and
endpoint of the first.

## How the host finds runs

Every `afm run` that serves an API registers itself in `~/.afm/active-runs/<instance_id>.json`
(directory `0700`, file `0600`) when it starts and removes the file when it exits. The record
holds the pid, process start marker, mode, project, API URL, current `run_id` and the ids of earlier
repeat cycles. It never holds secrets or workflow state. The host reads these records, then asks
each endpoint's `/api/runtime` and accepts a run only when `instance_id` and `run_id` match.

`afm_runs_list` reports, per run:

| Field | Values |
|---|---|
| `ownership` | `managed`: started by the host. `attached`: attached explicitly, or a manually started run found in the registry. `discovered`: not verified. |
| `liveness` | `active`, `active_orphaned` (Docker container outlived its process), `unreachable`, `stale`, `exited`, `identity_mismatch` (the record does not match what the process reports). |
| launch `state` | `accepted`, `starting`, `ready`, `failed`, `uncertain`, `lost`, `exited`. |

A run with a forged or reused-port record is shown as `identity_mismatch` and is never
controlled. Runs of a restarted host are found again from the registry and the host's own state.

- A call that names a `run_id` picks the live process that serves that run. If a dead record
  and a live process (one that continued the same run directory) both name it, the live one
  wins; `run_unavailable` comes only when no live candidate is left. Such a call probes only
  the processes of that run, so a hung unrelated process does not slow it down, with one exception:
  an explicitly attached endpoint without a registry record is always asked, because only its answer
  shows a repeat cycle the host has not seen yet. `afm_runs_list` probes them all.
- The host removes the registry record of a process that is proven gone, in `afm_runs_list` and
  in any call by `run_id`, not only at startup. Afterwards a managed launch shows only
  `launch.state: exited`, an explicitly attached run shows `unreachable` instead of `exited`,
  and a run found only through the registry disappears from the list. A call that the client
  cancelled while probing never removes a record. At startup the host also removes the
  temporary files of an interrupted rewrite (`<name>.tmp-*`) from every directory of
  `~/.afm/serve` (the root, `launches/`, `logs/` and `tasks/`).
- `afm_runs_list`, and the calls that look a run up, ask the runs side by side, at most 8 at a
  time, and keep the order of the rows. Within each phase a hung run delays the call by one check
  of one record for each queue of 8, not for each run. One request to an endpoint takes up to 3 seconds. A check of a record whose lease has expired, whose
  endpoint did not answer and whose process state is unknown takes up to 7 seconds: it asks again after
  a 1-second pause, 3 seconds each. Before the host removes the record of an exited process it classifies
  the record once more, without a pause. `afm_runs_list` has a second phase, the run statuses, with
  its own timeout, so the whole call is not bounded by these numbers. `afm_run_report` asks only the processes that can serve the
  requested `run_id`; an attached endpoint without a registry record is asked only if its saved
  runs name that `run_id`, and a `run_id` that cannot be a run directory name is answered
  `no such run` without any probe. For an attached process without a registry record, the saved binding must already name the requested
  `run_id`; `afm_runs_list`, a call by `run_id` or attaching the URL again updates the binding.
- A run whose MCP `initialize` hangs delays only the calls to that run; a second call to it
  gives up on its own timeout (`connect to the run: the request timed out`).

### Connect a run in AFM Desktop

On Home, choose **Connect run** next to **Active runs**, or press **Command+Shift+C**
on macOS (**Ctrl+Shift+C** on Linux). Enter the run's local HTTP URL, such as
`http://localhost:63439/`, and select **Connect**. This also works for AFM in
Docker when its port is published on the host. When the dialog says **Connected**,
choose **Done** and select the run under **Active runs** to open its dashboard.
Runs without a local project folder open under **External runs**. Core runs have
an API and appear in the list with an API-only status.

## Tools

The tools of a single run's [MCP endpoint](mcp.md#tools) are available on the host with an
extra required `run_id` argument from `afm_runs_list`. The host adds:

| Tool | Group | Purpose |
|---|---|---|
| `afm_runs_list` | always | Runs with identity, liveness, project, endpoint, launch state, run status and open actions. |
| `afm_run_report` | always | [Report](accounting.md) of a managed or attached run, read from its files even after the process exits. Pass `instance_id` from the run listing to select a specific instance. AFM Desktop uses this report for finished run tabs whose dashboard has closed. |
| `afm_run_start` | `runs` | Start a run from an allowlisted project and flow or pipeline. Returns at once with a launch in state `starting`; follow it with `afm_runs_list`. |
| `afm_run_attach` | `runs` | Attach a run started elsewhere by its loopback API URL. The host controls it through MCP but never signals it. |
| `afm_run_cancel` | `runs` | Stop a managed run whose workflow is active. |
| `afm_run_release` | `runs` | End a managed run whose workflow finished but whose process still holds the API. Its files stay. |

Forwarded control tools follow the same groups as in [MCP](mcp.md#permission-groups); a
group the host does not allow is not listed. A forwarded call takes the `run_id` it was
made for: when the run served by that process changed (a [repeat](flow-reference.md#repeat-run-successful-flows-again)
cycle, restart) it fails with `run_changed` and changes nothing.

The list can include an `outcome` for the current run cycle. A recorded workflow result is `finished`, `failed`, or `interrupted`. For a launch whose process has exited, `run_status` comes from this saved outcome (`finished`, `failed` and `interrupted` give the same status, `process_exited` gives `running`, `launch_failed` and `unknown` give none), so the row does not change when another process later continues the run directory. For a managed launch, `process_exited` means the process ended while the journal still said `running`, `launch_failed` identifies a startup failure, and `unknown` means the host could not establish the result. The host saves its observation when it detects exit. The field can be absent during execution and on older records. Use the list after a live wait returns `run_unavailable`. A failed stage can still be waiting for retry in a running workflow.

For example, after a forced process exit the list can contain this row fragment:

```json
{
  "launch": { "state": "exited" },
  "run_status": "running",
  "outcome": "process_exited"
}
```

Here the host observed the process exit before the workflow recorded a final result. An external client waiting for completion can stop polling that process and report the interruption.

`cancel_requested: true` means the host recorded a cancel request for this run cycle before attempting to signal it. Check the outcome and liveness for completion. A Docker stop can return `stop_pending` while the container is still active.

### Starting a run

`afm_run_start` takes `request_id` (your idempotency key), `project`, `mode` (`core` or
`dashboard`) and either `flow` (a file in the project's `.afm/flows`) or `pipeline`. Optional:
`worktree`, `no_worktree` (run in the project checkout even if the flow or config enables worktrees; not with `worktree`), `mcp_allow` (permissions of the run's own MCP, default what the host allows) and
`task` (see [`--task`](core-mode.md#initial-task)).

- Repeating a `request_id` with the same parameters returns the same launch and never starts a
  second run; with other parameters it fails with `request_conflict`. A failed start also spends
  its `request_id`. The key stays taken for as long as the host keeps the launch's receipt: a launch
  that qualifies for [cleanup](#lifetime) is forgotten no earlier than 7 days after it ended, and
  one that never qualifies (for example `failed` before its process started, or `lost`) keeps its
  `request_id` until you delete its receipt. Only then does a repeated `request_id` start a new launch.
- Every acceptance gets its own `instance_id`, saved in the receipt and shown in the `afm_run_start`
  answer and the run listing before the process reports anything. A `request_id` accepted again
  after its launch was forgotten is a new process with a new `instance_id`, so `afm_run_report`
  with the old `instance_id` never returns the new launch. A launch accepted by an older host
  keeps the `instance_id` it was started with (the start of its launch id).
- The host starts `afm run` as its own child in a new session, with stdin closed, a filtered
  environment and the task passed as a file, never in argv.
- A second launch of the same flow in the same checkout is refused with `conflict` until the
  first ends; give the second its own `worktree`.
- A launch whose fate is unknown is `uncertain`, later `lost`. The host never restarts a child blindly.

### Cancel and release

- `afm_run_cancel` interrupts a managed run and kills it after a grace period of 110 seconds, the
  longest stop `afm run` allows itself (the wait for agents, hook flushes, the drain, the server stop and the run's
  own close; see [Stopping afm run](stage-lifecycle.md#stopping-afm-run)); the call can wait that
  long. A Docker run is only interrupted and may report `stop_pending` after the same period.
- A run with liveness `active_orphaned` (a Docker container whose afm process on the host is gone)
  offers neither `cancel` nor `release`: both calls fail with `orphaned_container` (kind `conflict`),
  record no cancel request, and the retention sweep leaves the run alone. Stop the container
  yourself (`docker ps`, then `docker stop <container>`: afm starts the container with
  `--stop-timeout=120`, since afm inside may need up to 110 seconds to stop).
- `afm_run_release` ends a finished run that [core mode](core-mode.md#lifetime) keeps alive. It also
  ends the whole [repeat](flow-reference.md#repeat-run-successful-flows-again) series.
- Neither works on an attached run: a failed call says `not_managed`.

## `serve.yaml`

The host starts only what `~/.afm/serve.yaml` lists, so a request is never an arbitrary command.
The file is described by [`schema/serve.schema.json`](https://github.com/akopichin/afm/blob/main/schema/serve.schema.json).

```yaml
projects:
  - id: app
    path: /home/me/work/app          # absolute path of an existing directory
pipelines:
  - id: dev
    source: /home/me/pipelines/dev   # anything `afm run --pipeline` accepts
    options: /home/me/dev-options.yaml
limits:
  max_running: 4                     # runs the host keeps running (default 4)
  max_starting: 2                    # runs allowed to start at once (default 2)
retention:
  release_after: 24h                 # release a finished run after this time; off by default
```

A missing file is an empty config: nothing can be started, but listing and attaching work.
Ids are lowercase letters, digits and dashes. Over a limit the call fails with `limit_running`
or `limit_starting`.

## Lifetime

Stopping the host (`SIGINT`, `SIGTERM`) leaves every run running. A restarted host finds them again,
including the runs it started. Host state lives in `~/.afm/serve`; the host never deletes your
projects or run directories.

The host removes the receipt (`launches/<launch_id>.json`) and the log (`logs/<launch_id>.log`)
of a launch at startup and every 30 seconds, whether or not `retention.release_after` is set, but
only when all of this holds: the launch is `exited` or `failed`, the host itself saw its process
exit, the process ID is known, and the exit was more than **7 days** ago. The 7 days are counted
from the `ended_at` field of the receipt (from `updated_at` for a receipt written by an older host).
Never removed:

- `lost` and `uncertain` launches, a launch that failed before its process started, and a launch
  whose process ID was not recorded: they stay in `~/.afm/serve` until you delete them.
- A Docker run whose container still answered when the host afm process exited: it keeps its slot
  until the host sees the container gone. A host that stops while probing such a run does not count
  the probe as an end either; the next host looks at the container again. A container that did not
  answer at that moment counts as ended, and its launch is removed like any other after the 7 days.

If any receipt cannot be read, or the run registry `~/.afm/active-runs` cannot be read, that pass
removes nothing and writes the reason to the host log. A removed launch disappears from
`afm_runs_list` and the host loses the binding that the receipt held; `afm_run_report` still finds
the run if the host has another matching binding (an attachment, or a process that continued the same
run directory), and a repeated `request_id` starts a new launch. Run directories are never touched. `retention.release_after`
still only controls the release of finished runs.

## MCP keep-alive

An MCP session closes after 30 minutes without a POST (the notification stream does not count), so the
host pings every 5 minutes:

- the sessions of its clients, on the host's `/mcp`: a client that keeps a notification stream open and
  answers the ping keeps its session for longer than 30 minutes. A client without a notification stream
  cannot receive the ping, so its session still expires after 30 minutes without a POST; a failed ping
  never closes a client's session by itself;
- its own sessions to the runs, so a subscription that only listens still receives updates after 30
  minutes. A run that does not answer a ping within 2.5 minutes loses the session, and subscribers get
  one "may have changed" notification.

The [stdio bridge](mcp.md#stdio-bridge-afm-mcp-serve) pings every 5 minutes too, with the same interval.
Stopping the host does not wait for an unanswered ping.

## Limits

- No authentication: the host answers only loopback `Host` and `Origin`, like [MCP](mcp.md#local-access).
  Anyone who can reach the port can use every enabled group, including `runs`. Remote access is a
  later stage; use an SSH tunnel.
- Docker runs are stopped gracefully only (`SIGINT`), never killed by the host. A Docker run whose
  container outlived its process (`active_orphaned`) is not stopped by the host at all.
- Native macOS integration tests also cover cancel, release and forced process exit. The Docker `stop_pending` case has controller-test coverage.
- Budgets cannot be set at start; use `afm_budget_adjust` afterwards.
- A run whose process exited keeps its files; read it with `afm_run_report` if it was started by the host or explicitly attached with `afm_run_attach`. A manual run that was only discovered is forgotten when its record disappears, so attach it before it ends.

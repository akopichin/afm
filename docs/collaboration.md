# Helpers and collaboration

Helpers are agent tasks attached to a stage. They have their own status, result,
and cost records. A helper can give advice, or it can be **required** to pass
before its stage finishes. Attach helpers from the dashboard or declare them in
`flow.yaml` to attach automatically when a stage starts execution. The Assistant
can record mentions of configured roles, but a mention alone does not create a
task.

## Configure roles

Add roles to global `~/.afm/config.yaml` or project `.afm/config.yaml`:

```yaml
collaboration:
  enabled: true                 # default; AFM_COLLABORATION=0 disables it
  mode: team                    # team (default) or assistants; assistants also turns the Board off
  hide_attach_helpers: false    # default; true hides the manual Attach helper buttons
  runtime_context: isolated     # default; isolated or wrapper, see below
  max_depth: 3                 # default; 0 prevents helper creation
  limits:
    max_tasks: 20              # optional lifetime limit for this run
  profiles:
    reviewer:                  # a role only: runs the executor it is attached to
      title: Code reviewer
      instructions: Review the stage's changes and report concrete findings.
      delegate: false          # opt in to child tasks with true
    codex-reviewer:
      command: codex-as-claude # optional: overrides the executor for this role
      instructions: Review the stage's changes with Codex.
```

A profile is a role: `instructions`, an optional `title`, `delegate` and an
optional `runtime_context`. `command` is optional. Without it the helper runs
the executor of the place it is attached to, so you do not repeat a command and
its authentication in every profile. Profiles with the same ID in project
config replace those in global config as a whole; fields are not merged. Every
run also has a built-in `default` profile with no command and general
instructions; define a profile named `default` in global or project config to
replace it. An unknown profile is an error. With collaboration disabled there
are no helpers.

### Which executor a helper runs

afm resolves the executor once, when the task is created:

| Task | Executor, first match wins | Source shown |
|---|---|---|
| Stage helper (**Attach helper…**, `assistants:`, feed attach, `afm agent spawn`) | the profile's `command`; the stage's own `command` (also for a stage added during the run); `client.command` | `profile`, `stage`, `client` |
| Run agent (`team:`, **Add run agent**) | the profile's `command`; `client.command` | `profile`, `client` |
| Child of a delegating helper | the profile's `command`; the parent task's executor | `profile`, `parent` |

`client.command` defaults to `claude`; afm never starts a helper with an empty
command. A helper never inherits the stage agent's session, its dialog and
`AFM_STAGE_DIR`, the managed browser or the stop hook; it has its own
Agent Mesh identity, a fresh session and its own task lifecycle.

Besides the command, an inheriting helper takes the stage agent's settings:

- `client.reasoning` applies when the source is `stage`, `client` or `parent`
  (the same rule as for stage agents: it becomes `--effort` for the bare
  `claude` command).
- Only the model arguments of `client.extra_args` apply, and only when the
  source is `client` (a child copies them from such a parent): `--model`,
  `--fallback-model` and `--effort`, written as `--flag value` or
  `--flag=value`. Other arguments, such as `--resume` or `--mcp-config`,
  belong to the stage agent and are not passed. afm's stream-json defaults stay.
- A profile with its own `command` takes neither arguments nor reasoning.

The executor and its settings are saved with the task. Retry, Pause/Continue
and a restart reuse them, and so does a repeated attach request that returns
the existing task; changing `client.command`, `client.extra_args`,
`client.reasoning` or a profile affects new tasks only. A task created by an
older version of afm has no saved executor. If its saved profile has no
`command`, it runs the default executor of the current flow and config,
resolved by the same rules as a new task; if the saved profile has a `command`,
that command is still used.

**Recipes.** A profile or stage can name a `docker.agents` recipe (see
[Docker](docker.md#non-claude-agents-in-docker-autoshim)). The recipe's model and
account belong to the task as they were when it was created. afm saves a digest
of the recipe (its type, model, URL, system prompt settings, `auth.from` and
`auth.to` selectors, reasoning and max turns — never a secret value or the
content of a referenced file). If the recipe has changed by the task's next
turn, the turn does not start and the task fails with `executor_changed`,
naming the role, command and source. afm does not run the task on the new model
or account; attach a new helper to use the new settings. Tasks of older
versions are not checked.

**Parallelism.** A helper that inherits a command shares that command's
`max_parallel` limit with the stage. With `max_parallel: 1` a one-shot helper
waits until the stage agent yields or finishes; waiting in the mesh yields the
slot, so there is no deadlock.

### Helper prompt size

The full assembled prompt for each helper turn is limited to **2 MiB
(2,097,152 bytes)**. This includes role and task instructions, the parent stage's
plan and inline input artifacts, previous results, messages and service sections.
A larger prompt fails before the helper process starts. The limit is fixed and
independent of the model's context window.

For large input artifacts, `inline: false` passes a file path instead of the
file contents. `runtime_context: isolated` controls the process environment;
it does not remove inherited input artifacts from the prompt. To choose which
of them a helper receives, set [`stage_context`](#stage-context) on its profile.

### Stage context

By default a helper's `context.md` contains the parent stage's plan and all of
its `inputs`. A profile can narrow this with an optional `stage_context` block:

```yaml
collaboration:
  profiles:
    writer:
      instructions: Write tests for the assigned package.
      stage_context:
        inputs: [prep.test-rules]
    reviewer:
      instructions: Review the changes named in the request.
      stage_context:
        inputs: []
```

- **No block:** the helper gets the stage plan and every stage input, as before.
- **With a block:** the stage plan is left out and only the listed inputs are
  passed. `inputs` is required and takes `stage.artifact` references; an empty
  list is valid and passes no stage inputs. `null`, unknown keys, a missing or
  non-list `inputs`, non-string items and malformed references stop config
  loading.
- Selected inputs follow the usual rules: `inline`, `optional`, path
  permissions and secret masking. Their files are read again on every turn.
  A selected required file that is missing fails the turn before the helper
  process starts.
- Each reference must name an entry in the `inputs` of the root stage. Unknown
  references are reported with the profile, stage and reference when the run
  opens, in `afm validate`, and on `spawn`, declared helpers (including
  `on_message`) and delegation. A run-level agent has no root stage, so only
  `inputs: []` is accepted for it. `team:` members can use only `[]`.
- The profile's instructions, the task, addressed messages, the helper's own
  results and AFM service sections are always included.
- The setting is frozen into each helper task: editing the config affects only
  tasks created afterwards. The stage itself still receives all of its inputs,
  and file access is unchanged; only the prompt contents differ.

### Runtime context

`runtime_context` sets what environment a helper's process gets. It is
`isolated` (default) or `wrapper`, set for all profiles in
`collaboration.runtime_context` or for one profile in
`profiles.<id>.runtime_context`; a profile value wins. An empty, `null` or
unknown value stops config loading. There is no environment variable for it.

- `isolated`: the helper gets its own command's transport secret
  (`AFM_SECRET_<COMMAND>`) and, for a recipe wrapper generated in Docker, its own
  system prompt (`AFM_SYSPROMPT_<COMMAND>`). The Claude credentials and
  `ANTHROPIC_BASE_URL` of afm's process are removed unless the command is the
  bare `claude`. An external wrapper that calls `claude` itself therefore starts
  without authentication, and the task fails with *Not logged in*.
- `wrapper`: as `isolated`, and the helper also keeps the Claude credentials and
  `ANTHROPIC_BASE_URL` of afm's process for any command. Use it for a wrapper
  that needs them. This is an explicit opt-in: a helper in this mode can write
  the token into project files, like a stage agent, and a Codex profile gets
  Claude credentials too.

Both modes remove other commands' `AFM_SECRET_*` and `AFM_SYSPROMPT_*`, hook
secrets, the mesh token, the parent's browser and stop-hook transport and
`AFM_STAGE_DIR`. Other environment variables are kept. The helper gets its own
mesh descriptor and `AFM_SCRATCH_DIR`. Neither mode is OS isolation: a shell
wrapper can read what its environment and filesystem allow. AI verify does not
use `runtime_context`; its command and environment are unchanged.

### Availability

Whether a helper may run depends on the resolved executor, checked when the
task is created; each turn then recomputes the read-only guarantee of the
environment it runs in. On a native host afm accepts the Codex
read-only adapter for helpers; inside a container, afm relies on the container
boundary and allows configured commands without an OS read-only guarantee.
Unavailable roles cannot be attached; **Attach helper…** shows the executor,
its source and the reason for each unavailable role, and a child cannot gain a
weaker read-only guarantee than its parent. `GET /api/assistant-profiles`
returns `command`, `command_source`, `runtime_context`, `available` and
`unavailable_reason` for each profile; add `?stage_id=<id>` to resolve them for
a stage (an unknown stage is `404`, a `script:` stage `400`), or omit it for
run agents. `afm validate` and `afm run` check the same profiles but do not run
a model or prove that a login works.

### Failures

A failed helper turn says what went wrong, for which role, command and source,
without the command line or secrets:

- *helper executable did not start*: the command was not found or could not be
  executed;
- *helper CLI reported an error*: the CLI itself reported an error, such as
  *Not logged in*. afm does not run output repair for it;
- *result contract not met*: the helper answered, but not in the JSON result format.

`AFM_COLLABORATION` takes precedence over `collaboration.enabled`; collaboration
is on by default. Delegation depth follows `flow.yaml` > project config > global
config > default (3). A flow can also override the dashboard mode:

```yaml
collaboration:
  max_depth: 2
  mode: assistants
```

The flow cannot set `collaboration.enabled`. Mode and depth do not change the
enabled setting. See [Collaboration modes](#collaboration-modes) for what the
mode changes in the dashboard and for the Board.

Depth 1 is a helper attached directly to a stage; deeper tasks are its children.
`delegate: true` permits a role to create children, subject to the depth and
whole-run `limits.max_tasks` limits. `max_tasks` counts every task of the run:
helpers and run agents you attach as well as their children. A flow cannot re-enable collaboration when
config or the environment disables it.

## Collaboration modes

`collaboration.mode` is `team` or `assistants`. An omitted value uses `team`,
preserving the existing dashboard and Board. Set it in global or project `config.yaml`, or
at the top level of `flow.yaml`; precedence is flow > project > global > `team`.
Invalid values, including an empty value or `null`, stop config loading even if a
higher layer sets a valid mode. There is no mode environment variable or dashboard
switch. On resume, the dashboard and the Board rules use the current YAML
setting; the mode does not rewrite `flow.yaml` or stored participants. The run
resolves the mode once, so the dashboard and the agents always see the same one.

In `team` mode, the dashboard shows **Team**, **Board**, and the stage Feed's
**People** panel when their usual capabilities are available. In `assistants`
mode, those views and People controls are hidden and the Feed uses their space.
Stage helpers remain under their stages; the stage header's **Attach helper…**, the Assistant,
stage Feed conversations, and **Chat** / **Restart with note** remain available under
their existing gates. Run agents declared in `team:` still start, and agents can
still exchange messages and spawn helpers. **Add run agent** and human **New
task** / **Post task** controls are available in `team` mode only.

### The Board in `assistants` mode

In `assistants` mode the Board is off for everyone: you, stage agents, helpers,
run agents and the Assistant. That covers shared board facts, typed and legacy
board tasks, and `board_key` waits. Hiding the tab is not the whole switch: afm
refuses the operations on the server, whoever sends them. A refused request
answers with the code `feature_disabled` and the message `Board is unavailable
in assistants mode`, before it reads the Board or changes anything: the journal,
task versions, messages and waits stay as they were, and no agent wakes up.

| Where | Refused in `assistants` mode | Result |
| --- | --- | --- |
| Dashboard API | `GET` and `POST /api/mesh/board`, `POST /api/mesh/tasks` | HTTP 404 |
| Agent API | `GET /api/agent-mesh/board`, `POST /api/agent-mesh/publish`, `GET /api/agent-mesh/tasks`, `POST /api/agent-mesh/task`, `POST /api/agent-mesh/wait` with a `board_key` condition | HTTP 404 |
| CLI | `afm agent board get` and `publish`, `afm agent task …`, `afm agent wait --condition board_key` | exit code 1, JSON error with `feature_disabled` on stderr |

The general Origin rule runs first (a request whose `Origin` does not match its
`Host` gets 403), then authentication, so a request without a valid token still gets
401. A request without `Origin` is not refused for that reason. Messages (`send`,
`reply`, `inbox`), the other waits (`reply_to`, `addressed_message`,
`task_result`, `stage_status`), `team:` run agents, helpers (`spawn`,
`helper-result`) and the required and `on_completion` helper gates work in both
modes.

The built-in agent instructions follow the mode. In `assistants` mode they do
not mention `afm agent board`, `afm agent task` or `board_key` and carry no
`<your_board_tasks>` block. They say instead that the Board is unavailable and
that work is handed over with direct requests and replies, and with temporary
helpers where the agent may start them. In `team` mode the instructions are
unchanged. afm does not delete or migrate Board data when the mode changes: the
journal keeps what is already there, and `team` mode shows it again.

With Agent Mesh available, `assistants` mode shows a **Run conversations** button
and a closed panel beside the workspace only while the run has a conversation that
includes you and someone else, has no stage origin, and contains no stage agent or
stage helper. Without such a conversation the dashboard looks as usual: no button,
no panel and no extra space. Profiles, the Assistant and stage helpers do not add
one. A run agent, whether declared in `team:` or started from the dashboard, already
has a conversation with you, so the button is there from the start; agent-started
run-wide conversations also appear here. Stage conversations stay in their Feed.
See [Run conversations](dashboard.md#run-conversations) for reading, replies,
resizing, and new-message signals.

## Where helpers work

A helper or run agent runs in the project root, the same working directory as
the stage agent (`root_dir`, or the run's worktree). Its task context names
that directory, a **base revision** for `git diff <base>` (in a worktree, the
commit the branch forked from; otherwise `HEAD`), and its own scratch directory.
The scratch directory is also in `$AFM_SCRATCH_DIR`; it is meant for the
helper's notes and temporary files. A helper in the host's read-only sandbox
(the `codex-as-claude` adapter) cannot write it — nor anything else — so its
prompt says so and asks for notes in its answer instead. This follows the
environment each turn runs in: a task admitted on the host and resumed in a
container is told it can write, and a finished task's badge shows the
guarantee its last turn ran under.

What stops a helper from changing project files depends on where it runs, not
on its prompt:

| Where the helper runs | Guarantee | Can it write to the project? |
|---|---|---|
| Host, `codex-as-claude` adapter | OS read-only sandbox (`-s read-only`) | No |
| Inside afm's Docker container | Only the container boundary | Yes |
| Host, any other command | None (afm does not admit these commands) | — |

afm compares the working tree before and after each helper turn. If it
changed, the stage feed shows *"The working tree changed during <agent>'s
turn"*. This is an observation: the stage agent works in the same tree, so it
does not say who made the change, and it never changes the helper's verdict.
The same host/container guarantees apply to helpers started by a stage agent.

## Attach helpers from flow.yaml

Add `assistants:` to an execution stage to attach configured roles when that
stage starts its implementation, review, or autonomous phase:

```yaml
stages:
  - id: build
    agents: [auto]
    assistants:
      - reviewer
      - profile: qa
        title: QA gate
        instruction: Check test coverage.
        mode: required
        trigger: on_completion
```

A single name (`assistants: reviewer`) or a single object also works. List order
is preserved. The object accepts `profile` plus optional `title`, `instruction`,
`mode`, `trigger` (`one_shot`, `checkpoints`, `on_completion`, `on_message` or
`pre_completion`),
`skills`, and `skills_dir`. Defaults are `advisory` and
`one_shot`; the mode and trigger choices have the same meaning as in the dashboard
below. `skills` and `skills_dir` work as for
[stage agents](flow-reference.md#agent-skills); a helper does not inherit its
stage's skills or the stage's `skills_dir`, and a library outside the project
needs the same config opt-in under Docker. For stages with planning,
helpers attach when execution begins, after plan approval. Retries and crash
recovery do not duplicate an attachment; a new revision can attach a fresh task.

Profiles must exist in `collaboration.profiles` when the run starts. An unknown
profile stops startup; a configured profile that is unavailable at attach time
is logged and skipped without stopping the stage. `assistants:` cannot be used on
`script:` or planning-only stages, and a stage cannot list the same profile twice.
When collaboration is disabled, afm warns about declared helpers and runs the
stage without attaching them. This also lets `AFM_COLLABORATION=0` temporarily
disable a flow's helpers.

Before a stage first starts, the dashboard previews its declared helpers as a hub
in the stage rail; see
[Declared helpers before a stage starts](dashboard.md#declared-helpers-before-a-stage-starts).
The preview only reads the declaration: no tasks are created, and for stages with
planning it disappears when planning begins, not when helpers attach.

### Declared helper loops

An `on_message` helper entry can add `loop: { every, prompt }` (fields and limits:
[Helper loop](flow-reference.md#helper-loop)). The helper and its loop are
created in one commit when the helper attaches, so the helper never exists
without its loop. Nothing is created for a stage still in planning or when
collaboration is disabled.

- **Lifetime.** The loop ends when its stage finishes, is cancelled, or the helper
  is superseded by a new stage or parent attempt, or when its conversation is
  closed or full. A failed stage or failed helper only suspends it; a retry can
  make it active again. A loop you stopped stays stopped.
- **Retries and generations.** A new root generation attaches a fresh helper with
  a fresh loop. A retry within the same generation keeps the existing pair.
- **Resume.** The committed `every` and `prompt` are kept. Editing or deleting the
  YAML on resume does not change a schedule already created, and adding a `loop`
  to a helper that is already attached does not create one.
- **Limits.** At most 16 loops are active at once, and each loop needs room in its
  conversation budget. If either refuses, the whole helper attach is rejected with
  the existing warning, and the stage runs without that helper.
- **Gates.** Required-helper gates are unchanged. A loop is not continuous
  validation after the stage completes.
- **Reporting.** The helper tells the stage agent what changed through mesh
  messages, as its `instruction` directs.

Stages added during a run and the manual **Attach helper** dialog do not declare
loops; use `/loop` for those, see [Repeating prompts](#repeating-prompts).

## Declare a team in flow.yaml

Add `team:` at the top level of `flow.yaml` to start run agents with the run,
without clicking **Add run agent**:

```yaml
team:
  - id: arch
    profile: rev-arch
    title: Architecture
    instruction: Review changes for simplicity and duplication when asked.
    skills: code-audit
    skills_dir: ./review-skills
  - id: qa
    profile: qa
    title: QA
```

A member's `title` is its participant name (`Architecture`) and decides its
`@` handle. The dashboard shows the executor next to it as a separate chip with a
[readable name](config-reference.md#executor-names), for example
`Architecture` + `Codex Reviewer` when `rev-arch` runs `codex-as-claude` and
`command_names` maps it. Renaming the executor never changes the title, handle or
participant ID.

afm adds them in the listed order before any stage starts, so the order decides
who gets `@qa` and who gets `@qa-2` when titles collide. They are ordinary run
agents (see [Team conversations](#team-conversations)): idle until someone
writes to them, and they never keep the run open on their own. `id` names the
declaration, not the agent: it is how a resumed run recognizes an agent it has
already added.

`skills` accepts one required skill name or a list; `skills_dir` selects one
additional local library. Both apply to the member's own turns, including
later messages, and use the same rules as
[stage agent skills](flow-reference.md#agent-skills). A library alone gives the
agent a catalog to choose from; it does not activate every skill. Team members
do not inherit the skills assigned to a stage that contacts them. Dashboard
**Add run agent** and temporary helpers do not inherit these declarations.

On resume, afm reuses every agent the run already added and adds only members
with a new `id`, so stopping with Ctrl+C and resuming never adds an agent twice.
A member whose `title`, `instruction`, `profile`, `skills`, or `skills_dir`
changed since keeps its saved version; afm logs a warning and writes a
`team_warning` notice: *"changed in flow.yaml or config; using the saved version,
the new one applies to a new run"*. A member
removed from `flow.yaml` keeps its agent until the run ends.

With collaboration enabled, every member the run has not added yet needs a
profile in `collaboration.profiles`: an unknown one stops `afm run` at preflight.
An agent the run already added keeps the profile it was created with, so a
resume still works after that profile is removed from config. `afm validate`
checks the flow as a fresh run: it reads no run journal, so it requires a
configured profile for every member. A profile that is unavailable when the run starts is logged, reported as
a `team_warning` notice and skipped, and the stages run anyway. If the run's
journal cannot be read or written while the team is being added, the run stops
before any stage starts. When collaboration is disabled, `afm run` and
`afm validate` only warn that the team will not be added, and the flow runs
without it, as with `assistants:`. A `team_warning` notice shows in the
dashboard's **Full feed** as a warning line naming the member and the reason,
also after a reload.

Full example: [`examples/agent-team-review/`](https://github.com/akopichin/afm/tree/main/examples/agent-team-review)
— a stage agent sends its change to two reviewer agents from `team:`, waits for
both answers with `afm agent wait`, fixes the valid findings, and then passes a
`verify:` gate.

## Limit helper and run-agent spending

A helper, a declared `team` member or a profile can carry a `budget`
(`{tokens, money, stop_policy}`). Each helper or run agent has its own counter. A
stage helper's spend also counts toward its stage and the run; a run agent's
spend counts toward the run only, as it belongs to no stage; a helper started with `afm agent spawn`
uses its profile's default. See [Spending budgets](budgets.md).

## Hide the attach helper buttons

Set `collaboration.hide_attach_helpers: true` in global or project `config.yaml`, or
run with `AFM_HIDE_ATTACH_HELPERS=1`, to hide the two buttons that attach a helper to
a stage by hand (**Attach helper to stage…** and **Attach helper…**). Precedence is
non-empty env > project config > global config > `false`; see
[Config reference](config-reference.md#configuration) for the accepted
values. The setting applies when `afm run` starts or resumes.

This is only a visibility switch, unlike `collaboration.enabled: false` and
`AFM_COLLABORATION=0`, which turn helpers off entirely. With the buttons hidden,
**Attach to stage** in the Feed `@` menu, `assistants:` in `flow.yaml`,
`afm agent spawn`, the API and agent delegation still work, and existing helpers stay
visible and open as before.

## Use helpers in the dashboard

Click **Attach helper to stage…** in the stage Feed's **People** panel (or
**Attach helper…** in the stage header when there is no People panel), select an
available role, and give it an instruction. **Configured executor** shows the executor the helper will run
on this stage, by its [readable name](config-reference.md#executor-names), and
where it comes from (*profile*, *stage* or *run default*), for example
`Codex Reviewer (profile)`; the raw command is in the tooltip; if
no role is available, the dialog lists why. Choose **Advisory** for a result that does not block the
stage, or **Required** for a result that must pass before the stage finishes.
Attach helpers after the stage starts. A helper attached while its stage is
`pending` stays in `waiting_parent` and does not start when the stage starts;
a required helper in that state can prevent the stage from finishing.
Choose when it runs:

- **One shot** runs once.
- **At checkpoints** observes the stage agent's output and can run again when
  a checkpoint is reached.
- **On stage completion** starts only after the stage's own result is ready,
  and then runs one final pass. See
  [When an on-completion helper starts](#when-an-on-completion-helper-starts).
- **On message** waits idle until someone sends it a message, answers each
  one in its own turn and stays attached. See
  [Helpers that wait for messages](#helpers-that-wait-for-messages).

Attached helpers appear as child rows in the stage rail. Select one to see its
status, verdict (when it gave one), findings, delegation breadcrumb, and, for
watchers, pass count.
The task view offers **Pause**, **Continue**, and **Cancel** while applicable.
A helper that hits a provider usage limit remains queued with its wait time and
reason shown in the task view. It resumes after the wait; if the limit cannot be
waited out, it is paused and Continue makes one immediate attempt. **Limit
reset, continue** does it for everything that waits for the same provider. The wait
survives a run restart. See [Usage limits](config-reference.md#usage-limits).

A paused task with work waiting — a message it has not read yet or a turn it was
in — keeps the run open until you continue or cancel it.
If a required helper cannot pass, **Waive…** lets a human unblock the stage by
recording a reason. Required tasks with `needs_changes` or `inconclusive` do not
pass the gate; a `pass` verdict does. A required answer without a verdict is
rejected and does not close the gate (see
[Helper answers and protocol errors](#helper-answers-and-protocol-errors)).

### When an on-completion helper starts

A helper with `trigger: on_completion` never starts while the stage agent is
still working. Neither its output, a long pause in it, a message sent to the
helper, **Continue**, a restart of afm nor a `/loop` tick starts it early; a
message stays in the helper's inbox until it starts. Text such as "I am done" in
the agent's output starts nothing either. The helper starts when afm
considers the stage's own result ready: the agent has finished, the expected
files exist and any `verify:` step has passed. In status terms, that is
`awaiting_assistants` or `done` for the current attempt.

- A **required** helper starts when the stage enters `awaiting_assistants`. The
  stage becomes `done`, and its dependent stages start, only after the helper
  passes or is waived.
- An **advisory** helper starts when the stage result is ready. It does not
  hold the stage back or its dependent stages, but the run stays open until it
  has finished.
- A helper attached from the dashboard after the stage result is ready starts
  right away.
- It gets exactly **one** final pass, also across a restart of afm and across
  **Pause** / **Continue**; the stage agent and `verify:` do not run again. A
  stage paused after its result is ready starts the helper on **Continue**.
  **Restart with note** makes an earlier pass stale: it cannot start or close
  the gate of the new attempt.
- A stage that fails or is cancelled does not start it. A pass that has not
  started is cancelled (`cancelled`) with a system reason beginning
  `parent stage failed before completion:` and the stage ID, so it does not keep
  the run open; no verdict is recorded and no waiver is needed. This also holds
  for a failure recorded before an afm restart. **Retry** of the stage prepares
  the pass again: it goes back to waiting and starts once the new result is
  ready. A pass you cancelled yourself, and a helper that already started and
  failed, are not restored.
- A helper started by another helper (delegation) keeps its own rules and is not
  held back this way.

`checkpoints` helpers are different: they follow the stage agent's output and may
run several times while it works.

#### Do not wait for your own on-completion helper

The stage agent does not need to wait for its `on_completion` helper, and
`required` does not change that: afm starts the helper after the agent finishes
its own work. A wait by the stage agent that could end only after that helper
(`afm agent wait` with `task_result` or `reply_to`, an item of a batch, or an
`addressed_message` on a thread whose only other member is the helper) can never
finish, so it is refused with `wait_cycle` before it is recorded. The stage keeps
running and nothing is parked. The reason names the helper and the stage, for
example:

```text
this wait would never end: on_completion helper(s) Gate (t-…) start only after
stage(s) build produced a result — finish this stage's own work instead: AFM
runs the helper automatically
```

The check follows the wait graph, so a wait that reaches the helper through
another helper, a run agent or a stage that depends on the unfinished one is
refused too. Waits that can end are not refused: on a helper that has already
started, on a stage whose result is ready, or on a colleague who does not depend
on the stage. An agent that repeats the refused wait is refused again. If its
turn ends without a result, the usual missing-summary reminders apply and then
the stage fails; the stage is never parked in `awaiting_peer` by such a wait,
and the helper is cancelled as described above. `awaiting_peer` means the stage
agent yielded for a colleague's reply; `awaiting_assistants` means its own work
is finished and helpers are running or about to start.

`trigger`, `mode` and `verdict` are independent:

| Setting | Decides |
|---|---|
| `trigger` | when afm lets the helper start |
| `mode` (`advisory` or `required`) | whether the helper's result blocks the stage from finishing |
| `verdict` | what the helper concluded by the criteria you gave it, if you asked for a verdict |

For example, a log collector that only reports and never judges the code:

```yaml
stages:
  - id: build
    agents: [auto]
    assistants:
      - profile: log-collector
        title: Collect logs
        instruction: >-
          Collect the failing test logs and group them by package. Report
          what you found; do not review the code.
        trigger: on_completion
        mode: advisory
```

Its answer needs only a `summary` (and optionally `evidence`); the helper view
shows the report without a verdict badge. The stage finishes whatever the
helper writes.

Your conversation with a stage's agent lives in the stage's **Feed**: write a
**Chat** to the stage agent from its composer (see
[Chat](dashboard.md#chat)); replies appear in the same feed, and authors are
named as in the Team roster. Posting does not change the stage's status. A post normally waits until the
stage agent next reads its inbox or ends its turn. Agents are asked to answer
every message from you, even with a short status update, but this is not
guaranteed: if a stage finishes without replying, the post is marked **Not
answered** and the feed gets a notice. A post to a stage that has already
finished does not reach its agent, though it still reaches anyone you mention.
A post that mentions someone who can no longer read it — a stage or helper that
has finished — is refused with the reason instead, and nothing is sent.
While the stage is running, you can turn on **Interrupt agent** before you send
a new message to the stage agent.
If the agent is working, it stops its current turn, answers your post as a
question with `afm agent reply`, and then continues. It does not treat the post
as a revision of its plan. If the agent has not started yet, for example during
a `script_before` hook, the question is in its first prompt instead. Until the
agent replies, the question is repeated in each new prompt, also after a
restart. For any other status — and for a reply, which stays in the
conversation it answers — the switch is not shown. Name other agents too (`@`,
or a pick in the People panel), such as run agents, helpers or other stages'
agents: they receive the post together with the stage agent, in the same
conversation; the post shows who it went to (`→ QA, DevOps`), and their replies
to it appear under their own names. Other agents that have finished cannot be
sent to. The stage's own agent, once the stage has finished, can still be named
on purpose: the post is recorded in its conversation and reaches the others
named, but the stage's agent does not read it. The dashboard has no separate Discussion tab and no proposal cards; agent
proposals are still recorded by the run, but the HTTP API has no routes to accept or
dismiss them or to apply a side-agent action draft, so they cannot be acted on. In the Assistant, type `@` to choose a
configured helper role from the suggestion menu. Mentions name roles, not
existing task instances.

### Pre-completion review

A helper with `trigger: pre_completion` reviews the stage agent's result before
verify runs and before the stage completes. It differs from `on_completion`: the
review happens while the stage can still be corrected, and a required helper can
send the work back to the stage agent.

```yaml
stages:
  - id: build
    agents: [auto]
    pre_completion:
      max_failures: 1     # default; corrections allowed per attempt, 0 fails on the first rejection
    assistants:
      - profile: reviewer
        mode: required
        trigger: pre_completion
    verify: "make test"
```

When the stage agent's turn ends and its completion check passes (the completion
marker, or `execution_summary.md` for `agents: [auto]`), the stage moves to
`awaiting_pre_completion` and opens a **round**. Every `pre_completion` helper of
the stage runs once in the round; the stage agent is not rerun unless a helper
asks for changes. The helper sees the agent's `execution_summary.md` and the
feedback of the previous round. A verdict or waiver from an earlier round does
not carry over.

| Round decision | Meaning |
|---|---|
| `reviewing` | Helpers are still running. This is background work, not a request for you. |
| `verify` | Every required helper passed or was waived. Verify runs, or the stage completes if it has none. |
| `correct` | A required helper answered `needs_changes`. The stage agent gets one corrective turn, with each helper's `summary` and `suggested_change` in its prompt. The corrected result is reviewed by a new round. |
| `fail` | A correction is owed but `pre_completion.max_failures` is spent. The stage fails. |
| `needs_decision` | A required helper was `inconclusive`, failed, was cancelled or was held. The stage waits for you: open the helper task and **Waive…** it, or retry it. |

An `advisory` helper never blocks and never causes a correction. The correction
budget is separate from [`verify.max_failures`](verify.md#the-correction-budget-verifymax_failures);
Retry and Revise start a new count, while Pause, Continue, a restart and quota or
budget parks keep it. The text of a correction is kept in the stage's
`pre_completion/` directory, apart from `feedback.md` and `verify/feedback.md`,
and is delivered again if the turn restarts.

The trigger is valid on a top-level helper of an execution stage (implementation,
review or `auto`). `afm validate` and `afm run` reject it on a planning-only or
script stage and reject a negative `max_failures`. In the dashboard, the
**Attach helper** dialog offers **Pre-completion review** with a hint that it runs
after the stage agent's turn and before verify. A `pre_completion` helper cannot be
attached while a round is open, while verify of an accepted round is still owed, or
after the stage result exists (HTTP 409 `invalid_status`). The stage agent cannot
`wait` on its own `pre_completion` helper; that wait is refused as `wait_cycle`.
With collaboration disabled, a required helper gives `needs_decision` and an
advisory-only round gives `verify`. The trigger needs the engine and `contracts`
modules that implement it (afm-engine v1.2.3, contracts v0.4.0).

### Helpers that wait for messages

A helper with `trigger: on_message` is a standing helper of one stage. It
starts no process when it is attached: it rests in the status `watching`
(**Waiting for message** in the dashboard), uses no command slot and has no
pending wait. Each message addressed to it is a **request**: the helper runs one
turn for it, saves a result bound to that request, replies to the sender and
rests again. The same task answers any number of requests, and what the helper
does is decided by its profile, its instruction, its skills and the message
itself. The trigger does not ask for a verdict and does not change what the
helper may do.

```yaml
stages:
  - id: build
    agents: [auto]
    assistants:
      - profile: reviewer
        title: Reviewer on call
        instruction: Answer each question about the change in the request.
        trigger: on_message
```

It differs from the other triggers:

| Trigger | Runs | Typical use |
|---|---|---|
| `one_shot` | once, right after it is attached | one question or review |
| `checkpoints` | at the stage's checkpoints, several times | a watcher of the stage's output |
| `on_completion` | one final pass when the stage result is ready | a report on the finished stage |
| `on_message` | once per request, whenever one arrives | a colleague the stage agent or you ask repeatedly |
| `pre_completion` | one review round of each result of the stage agent, before verify | a gate that can send the work back for a correction |
| `team:` run agent | on every message, for the whole run | a reviewer shared by several stages |

`on_message` is for a stage's top-level helper only. A run agent already answers
every message, and a helper delegated by another helper (`children` or a
`continuation`) resumes when its children finish, so both are refused with
`invalid_request`. A stage that has not started cannot take one either: attach it
after the stage starts (the declared `assistants:` entries attach for you).

#### Attach and ask

Declare it in `assistants:`, choose **On message** in the **Trigger** menu of
the **Attach helper** dialog (a short hint says that the helper waits idle until
it is sent a message and stays attached afterwards), or let the stage agent
start one:

```sh
afm agent spawn --profile reviewer --title "Reviewer on call" \
  --instruction "Answer each question about the change." --trigger on_message
```

`--trigger` accepts `one_shot` (the default) or `on_message`. An `on_message`
spawn returns `task_id` and `participant_id` but **no `message_id`**, because
nothing has been asked yet. Repeating the command with the same `--request-id`
returns the same task. Then send each request to the helper's alias from
`afm agent list`:

```sh
afm agent send --to reviewer-on-call --kind request --body "Is the retry loop safe?"
afm agent wait --condition reply_to --message-id <message_id>
afm agent helper-result --task-id <task_id> --message-id <message_id>
```

Any message addressed to the helper is a request: `afm agent send`, a message
from you that mentions it, a Board task assigned to it or a `/loop` tick. A mention
that does not address it, and the automatic reply that another agent's turn
posted for it, are not.

The result comes back as the reply to that request, so a `reply_to` wait on the
request ends with it. The helper does not wait for more messages itself: afm
returns it to waiting after each result, and its prompt says not to register an
endless wait. `afm agent helper-result --task-id <task_id>` without
`--message-id` shows the helper's **last** result, which may answer an earlier
request. With `--message-id` it shows how that request stands in
`request.state` — `pending`, `active`, `result` or `failed` — with the turn that
ran it, the reason when it failed and, for `result`, that request's own answer.
A stage agent can read the helpers of its own stage and attempt, declared,
attached or spawned. Anyone else, and an earlier attempt, gets *not found*.

#### Requests are answered in order

Requests are queued durably and handled one at a time, in the order they were
accepted: a request sent while another is running waits and never runs in
parallel. A restart of afm keeps the queue. A turn that was running when afm
stopped runs again for the same request, so an action it took outside afm may
repeat. At most 200 requests may wait (the same limit as an inbox); once 200 wait, the
next message is refused with `budget_exceeded` and is not accepted. A thread
holds 200 messages, a request and its automatic reply counting separately, so for
a long series of requests start another helper, which opens a new thread.

A turn that fails ends only its own request: the request has no result and no
verdict, the failure and its reason are reported to the sender, and the helper
rests again and takes the next request. A turn stopped by a provider usage limit
keeps its request and resumes after the wait.

While a request runs, the helper may ask the stage agent (or anyone else) a
question with `afm agent send` and end its turn. It registers a callback wait
without a `wait_cycle` refusal, and the answer continues the same request. A
**new** message that is not an answer to the helper's own question waits for its
turn.

#### Pause, Continue and restart

**Pause** of the task or of its stage keeps the requests but starts no turn;
messages sent meanwhile are accepted and wait. **Continue** starts one turn for
the oldest waiting request, or nothing when there is none. A paused task with a
waiting request keeps the run open, as in [Use helpers in the dashboard](#use-helpers-in-the-dashboard).

#### When it is closed

A helper that is waiting for a message does not keep `afm run` open by itself
and counts as idle time. What it holds depends on the mode:

- A request the helper has accepted keeps **`afm run`** open until it is
  answered, also while the request is queued or paused. It does not keep the
  **stage** from finishing: an `advisory` helper never blocks its stage, with or
  without requests.
- A `required` helper blocks the **stage**, even while it waits and before its
  first request, until a request passes or the gate is waived (see
  [Required helpers](#required-helpers)).

- When the stage becomes `done`, a resting helper is closed without a model
  call: the task is `completed` with the reason *closed: stage <id> is done*, no
  result and no verdict. A request it has already accepted is still answered
  after the stage is done, the run waits for it, and the helper is closed
  afterwards.
- From then on a **new** message to it is refused with `invalid_status`
  (*cannot receive messages*), nothing is queued, and no process starts. Replies
  to a question the helper itself asked during an accepted request are still
  delivered.
- **Restart with note** (a new attempt of the stage) cancels the helper of the
  earlier attempt through the usual path; a result it finishes late is ignored.
- A stage that **fails** cancels nothing: new requests are refused while it
  is failed, requests already accepted are finished, and an idle helper does
  not keep the run open. **Retry** of the stage opens it for requests again.

#### Required helpers

With `mode: required` the stage waits in `awaiting_assistants` until the helper
has a request that **passed**. The helper's last request decides:

- The last request ended with a `pass` verdict: afm closes the helper itself and
  the stage becomes `done` (the stage's dependents then start). The helper gets no
  final pass.
- The last request ended with `needs_changes`, `inconclusive` or a failure, or
  nothing has been asked yet: the stage stays in `awaiting_assistants` and the
  dashboard raises the attention **A helper task needs your decision**. The helper
  view shows **Last request … failed** or the verdict. Send a new request to the
  helper, or **Waive…** the gate with a reason.
- A new request makes an earlier `pass` insufficient until it is answered. A
  required answer without a verdict is rejected as described in
  [Helper answers and protocol errors](#helper-answers-and-protocol-errors).

#### In the dashboard

An `on_message` helper's task view shows **On message** instead of the pass
counter and checkpoint fields. While it rests it shows **Waiting for message**
and **Last request: <id> · answered** (or **failed**). While it works it adds
**Active request: <id> · turn N** and **Queued requests: N**. A result is
labelled **Request <id> · turn N**, and while a later request is running the
older result is marked **Result of a previous request**. Finishing a turn does
not change your selection or focus.

#### Compatibility

The queue and the request each result belongs to are written as optional fields
of existing journal records and are rebuilt by replay, so earlier journals read
as before. A flow with `trigger: on_message` needs this version of afm: an
older binary rejects the value, and an older dashboard shows the helper without
the request fields. See
[Additive fields](collaboration-journal.md#additive-fields).

Full example: [`examples/on-message-helper/`](https://github.com/akopichin/afm/tree/main/examples/on-message-helper)
— a stage agent keeps one `on_message` helper and sends it two different
questions in turn.

### Selected helper activity

Select an attached helper in the stage rail to follow its messages and tool
calls before it has a result. Recent actions usually appear live; an unsaved
action that precedes the loaded history window may appear only after you use
**Load older activity**. The view shows its last action and when it happened.
A running helper with no actions yet shows **Waiting for
the first message or tool call…**; a quiet helper shows how long it has gone
without a new action. These observations do not indicate whether a tool
succeeded or whether the helper is stuck.

A message is one row that is updated in place while the helper writes it, not
a new row per update. A tool call is also one row: it shows **Started —
completion not received yet** with a spinner until the tool ends, then
**Finished · 12s** or **Failed · exit 2**. **Completion not received** means
the helper's call ended without reporting the tool's end, and **Interrupted**
means the call was stopped while the tool was running. When the helper submits
its answer, the history shows an **Answer submitted — see the result** row
instead of repeating the answer; the result card below carries it.

Which rows update depends on what the helper's output provides. The built-in
wrappers (`codex-as-claude`, `cursor-agent-as-claude`, `openai-agent-as-claude`,
`openai-as-claude`) and the native `claude` command stream messages live. For
any helper, a tool call with an ID and a matching tool result shows its
start and outcome; a tool call without an ID stays a plain action line, and the
last text of the call may be marked as the answer even when the helper never
declared the stream extension. Wrappers that emit nothing until the end show the
whole call at once. A `codex` helper counts real Codex events as output, so
they reset the idle timeout. A tool that sends no event for longer than the
configured idle timeout can still be stopped by it: afm adds no heartbeat. See
[Helper stream extension](internals/prompts.md#8-helper-stream-extension) for
wrapper authors.

Each helper has its own activity history, including later watcher passes and
turns after Continue. Actions are saved on a best-effort basis and restored on
reload or reconnect. If live updates disconnect, the view keeps the activity
already loaded and catches up from saved history when the connection returns.
Activity does not change stage status or the required-helper gate. The existing
result or failure card follows the history when the helper finishes; paused,
cancelled, and failed tasks keep their earlier actions. Runs created before
activity recording may show **No activity was recorded for this task**.

The panel starts at the latest actions. Scroll up to read earlier ones, use
**Load older activity** for another page, and use **Jump to latest** to resume
following new actions. Long messages and tool details have **Show more**;
saved text cut to the size limit is marked **Shortened by afm**. The panel keeps
up to 2,000 saved actions loaded; additional live actions can temporarily bring
the visible count above 2,000. Activity belongs to the selected helper, not
the stage **Feed** or **Full feed**. Run-scoped tasks also record activity, but
this first version of the dashboard selects helpers from the stage rail only.

For API clients, `GET /api/assistants/{task_id}/activity` returns that task's
saved actions in file order. With no cursor it returns the latest page;
`before=<cursor>` loads older actions and `after=<cursor>` catches up. The
response includes `entries`, `before`, `after`, `has_older`, and `has_more`.
Each entry has a cursor; cursors are byte offsets in the run's notice journal,
separate from task event sequence numbers. `limit` defaults to 100 and is capped
at 200. Supply at most one cursor. Invalid cursors return HTTP 400; an unknown
task or unavailable activity reader returns HTTP 404.

Entries keep the old fields (`tool`, `detail`, `occurred_at`, ...) and may add
optional ones: `kind` (`message`, `tool_started`, `tool_finished`,
`invocation_finished`), `invocation_id`, `item_id`, `revision`, `partial`,
`final`, `outcome` (`completed`, `failed`, `interrupted`, `timed_out`,
`usage_limit`), `exit_code`, `started_at` and `finished_at`. An entry without
`kind` is a plain action line. Entries are append-only: a client shows one row
per (`invocation_id`, `item_id`) pair, for messages and tool calls alike: an
`item_id` such as `msg:t1` repeats in every invocation, so it identifies a row
only together with its `invocation_id`. Within a pair, the entry with the highest
`revision` replaces the earlier ones; `partial: true` means the message may
still grow.

## Repeating prompts

Use `/loop 5m @watcher Check the latest logs` in a stage's **Feed → Chat**
to schedule a prompt for an existing run agent or a helper of that stage.
`/loop list` shows the run's schedules; `/loop stop L1` stops one from any Feed.
Run-agent loops continue across stages unless you add `--until-stage-end`;
helper loops end with their stage. A stage helper can also get a loop from
`flow.yaml` ([Declared helper loops](#declared-helper-loops)). Busy or paused slots are skipped, without
catch-up after a restart.

Agents can schedule themselves with
`afm agent loop add --every 5m --prompt "Check the latest logs"`, then end their
turn and let a tick wake them. See [Repeating prompts with loops](loops.md) for
CLI/API examples, timing, helper reactivation, permissions and limits. Whole-flow
`repeat` starts a new run and does not carry loops into the next cycle.

## Team conversations

In `team` mode, the run-wide **Team** tab appears after the Agent Mesh probe
succeeds, even if stage collaboration is disabled. A first probe that returns
404 hides Team; the stage Feed's People panel also requires collaboration to be
enabled. Team opens on **Messages → Conversations**. Switch the list to
**People** to find run agents
and the Assistant under **This run**, or stage agents in flow order under the
collapsible **Stages** group, with helpers beneath their stage agent. Working
run agents and the Assistant appear first; the remaining run agents keep their roster
order. People rows show each `@name`, status, and presence dot. Search filters
the current list by conversation topic, member, handle, or message preview, or
by name and handle in People. The list switch also works with the arrow keys.

Conversations are ordered by the latest saved message sequence, with empty
conversations after those with messages. Each row shows its topic (or member
names), members, the latest message's author and plain-text preview, and its
relative time. A successful send moves its conversation to the top immediately;
the saved, redacted preview replaces the temporary **Message sent** label when
it arrives. Incoming messages reorder rows without changing the selected
conversation. **Board** and **Activity** are run-wide tabs above the conversation
header, so neither depends on the selected conversation.

To ask the Assistant about the run, select it under **This run** and send a
message such as `Summarize the latest test failure`. Its handle in a newly
registered run is `@assistant`. A stage agent or helper can address it with
`afm agent send --to assistant --kind request --body "Summarize the latest test failure"`.
You can also include the Assistant in a stage Feed message by selecting it in
the **People** panel. Each message it receives joins its single conversation,
one turn at a time. The answer appears as a linked reply in the original Team
or Feed conversation. While it works, the Assistant modal names the sender;
**Stop** there applies only to messages started from that modal. A failed turn
shows **Could not answer** in the source conversation; if that conversation
cannot accept a reply, its delivery is marked undeliverable. See
[Assistant](dashboard.md#assistant-a-free-form-chat-alongside-the-run) for
its conversation and availability settings.

A newly registered Assistant reserves `@assistant`. If a stage ID, team title or
run agent title also asks for that handle, its effective handle becomes the first
free `@assistant-N` (starting with `@assistant-2`). Check **Team → People** for
current handles; a stage added later can make an existing participant move to
another free suffix. The CLI warns when startup registration displaces an
existing participant or a newly added team member needs a suffix. Saved
participants do not trigger the warning again on resume. The Assistant keeps
its stored alias on resume, even when its dashboard or `side_agent` capability
is disabled. It then appears as
unreachable, and a send to `@assistant` fails instead of reaching another agent.
Without a registered Assistant using that alias, no handle is reserved. Older
runs saved with `@side` keep that handle without migration.

Drag the divider at the roster's right edge to make more room for the roster or
conversation. You can also focus the divider and use **Left** or **Right** to
resize in 16 px steps; double-click it to restore the 260 px default. The roster
can be 200–560 px wide while leaving at least 320 px for the conversation. Its
width is saved in the browser separately from the stage Feed's People panel, and
survives reloads and tab changes. If the Team area shrinks, the displayed width
is limited to the space available; your saved width returns when it grows again.
If browser storage is unavailable, resizing still works, but the width is not
retained.

Select a person to read or send an untitled direct message; the first send opens
it, and selecting that person again returns to the newest open untitled direct
conversation. A titled conversation with the same person remains separate.
Use **New conversation** above Conversations to choose one or more participants
and, optionally, a topic. Stages and helpers that have already finished are not
offered. An untitled one-person conversation reuses the existing direct message;
a titled conversation stays distinct. **Edit topic** on a selected conversation
can rename or clear its topic, including after the conversation is closed. A
concurrent edit shows a conflict so you can review the latest topic and retry;
clearing falls back to member names. Topic changes survive reload without moving
the conversation in the list. The titled task conversation created by **Add run
agent** remains in Conversations; selecting that agent in People opens its
separate untitled direct message.

In a conversation, type `@` to address only some of its members; without a
mention the message goes to everyone in it who can still answer. Members that
have already finished are named above the composer and left out; when nobody can
answer any more, sending is turned off. When two agents share a name, the `@`
menu inserts a handle that addresses only the one you picked. The **Messages**,
**Board** and **Activity** tabs work with the arrow keys. A conversation opens at
its latest message, and a reply quotes the message it answers.

**New to you** shows the number of conversations with new messages from someone
else. Turn it on to show only those conversations; an empty filter says **You're
all caught up**. A marked row stays marked while you read older messages, and
clears when its incoming messages are rendered at the bottom of the visible
Messages view. Your own sends do not clear an earlier marker. These markers are
local to this dashboard page: its first successful roster snapshot sets the
baseline for the run, switching away from Team keeps that baseline, and a page
reload starts a fresh one. They do not acknowledge messages to Agent Mesh.

On narrow screens (760 px or less, or when Team has less than 560 px), Team shows
the list first, then the selected conversation. Use **Back** to return to the
list; the resize divider is hidden. Wider layouts show both panes and retain the
keyboard-resizable divider.

**Add run agent** starts a standing agent from an available configured profile.
It runs the profile's `command`, or `client.command` for a role-only profile; the
dialog shows the executor and its source. Choose a role, enter an instruction, and optionally give it a title and a first
message. You can add several agents with the same role; each one is addressed by
an `@name` made from its title (or the role's title when there is none) — unique
in the run, so a second "QA" becomes `@qa-2` — and they work side by side. A run agent is a standing role: every message addressed to it
starts its next turn, and between turns it is idle — an idle agent never keeps the
run open, while one with an unread message does. An agent added without a first
message waits until somebody writes to it. Messages to a stage or helper that has
already finished are refused with a clear error instead of going unanswered. This
agent belongs to the run rather than one stage.

When a run agent's turn ends with a result, afm posts the result's summary as a
reply to the message that woke that turn — the newest message it was handed — in
that message's conversation. The reply is plain text: the summary, cut to fit a
message, then the verdict, the number of findings and the task and turn whose
full result it is. Team and the stage feed mark it with a **turn result** tag. A turn result does not wake its recipient: it
waits in the inbox and is handed over at the recipient's next turn, so it does
not start an idle run agent, give a stage an extra turn, resume an agent that
waits for a message (`addressed_message`, in one conversation or any), or keep
the run open. An agent that waits for an answer to that very message
(`reply_to`) is resumed by it. Turn results waiting in an inbox have their own
limit of 200, so they never take the room an ordinary message needs. A turn's
prompt carries up to 64 KiB of messages: first whatever an interrupted turn was
handed, then the messages that wake the agent, and only then turn results, so a
pile of results never delays the message that starts the turn. What does not
fit waits for the next turn or `afm agent inbox`. A stage
that finishes without reading one marks it undeliverable without listing it as
unanswered. afm skips the reply when the agent already answered the waking
message itself during the turn; a question to someone else or a reply to a
different message does not count. A turn with no waking message and no awaited
request left open by an earlier turn posts nothing.
If the reply cannot be delivered — the conversation is closed or full, the
recipient's inbox is full, or the recipient has finished — the result is still
recorded, the agent goes idle as usual, and the feed shows *"turn result of task
… not delivered: <reason>"* — the feed of the addressed stage, else of the
agent's own stage, else of the stage its conversation was opened from. The same holds for a delegated child's result
mirrored to its parent, which is a turn result too. When the waking message was
your post to a stage agent that named the agent too, the reply appears as its
answer, so the post is not shown as **Not answered**. Run
agents are told this in their prompt; to continue a conversation they write
explicitly with `afm agent send` or `afm agent reply`.

The human is a member of every conversation (except some opened before this
rule): one an agent starts with `afm agent send`, the message telling an agent
about a board task, and the thread where a delegated child's result reaches its
parent. You read along and can answer in the conversation; you are not addressed
by its messages and your inbox does not fill with them. The human does not count
toward the limit of 8 agents per conversation. An agent that writes to the same
colleagues again continues their conversation, also one opened before you
joined every conversation, so resuming an older run does not split it. Your
conversation with a stage's agent is never picked for this: what agents say
among themselves stays out of it. A conversation you start from a stage's feed
is that feed's own: two feeds writing to the same agent at the same time get a
conversation each, and an older conversation of those agents you are not a
member of is not reused for your message.

Each stage's **Feed** shows its conversations: those opened from that stage (by
its agent or one of its helpers, from its feed's composer, or by adding a run
agent from its People panel), those its agent or one of its helpers takes part
in, and your conversation with its agent. See [the stage feed](dashboard.md#conversations-in-the-stage-feed).

### Board tasks

The Board and its tasks exist in `team` mode only; in `assistants` mode every
Board operation is refused (see [The Board in `assistants` mode](#the-board-in-assistants-mode)).
In `team` mode, when Agent Mesh is available, **Board** appears beside **Team**
as a run-wide tab.
It groups task keys (`task/<slug>`) into **Todo** (gray), **In progress** (blue),
and **Done** (green) columns. Other board facts, with the reports on them, appear
below the columns in a **Facts** section that search and the assignee filter do not
affect; the section is absent while there are no facts. Use **New task** to post from this
tab, or **Post task** in Team's **Board** subtab. Both use the same form.

A run started by this afm version keeps **typed tasks**: each task has explicit
assignments, and agents change it with `afm agent task …`. A run started by an
older afm keeps the **legacy** free-text convention after it is resumed; afm never
migrates it. The run's mode is recorded in its journal before any agent starts
(see [Board task records](collaboration-journal.md#board-task-records)).

#### Typed tasks

A typed task has a key, a title, an optional description, an author and an
optional coordinator, and a list of active **assignments**. Each assignment
belongs to one participant and is `assigned`, `in_progress` or `done`; it keeps
that participant's latest progress text, result and artifact references. The
task's status follows from its active assignments:

- **Todo** — no assignment, or none has started yet;
- **In progress** — at least one assignment has started and not all are done;
- **Done** — every active assignment is done.

A participant has at most one active assignment per task, so several agents can
work on one task side by side. A released assignment, and every assignment a
reopen ends, moves to the task's history with who ended it and why. Each change
increases the task's `version`; every change except a create passes the version
it was based on as `--expected-version`, and a change based on an older version
is refused with `stale_revision`.

Task keys are `task/` followed by letters (any script), digits, `.`, `_` and `-`,
at most 200 bytes in all. Under `task/` the board holds typed tasks only:
`afm agent board publish` with such a key is refused in a typed run, and
`afm agent board get` does not list typed tasks. Other board keys keep working
as shared facts.

**Who may do what.** The *manager* of a task is the user, and the task's
coordinator: the `--coordinator` given at creation or by an edit, otherwise the
agent that created it. A task the user created without a coordinator is managed
by the user alone.

| Change | Who may make it | When |
|---|---|---|
| `create` | any agent, the user | the key is free |
| `assign` | a manager | the task is not Done (reopen it first); the assignee has no active assignment on it |
| `claim` | any agent, for itself | the task has no active assignment |
| `start` | the assignment's own participant | the assignment is `assigned` |
| `progress`, `done` | the assignment's own participant | the assignment is not done yet |
| `release` | a manager | the assignment is not done yet |
| `reopen` | a manager | any time |
| `edit` | a manager | any time |

A claim assigns the task to the caller and starts it in one change. `progress`
records a report without changing the assignment's state, so an `assigned`
assignment stays `assigned` until `start`; `done` may follow `assigned`
directly. `reopen` ends every active assignment and puts the
task back to Todo. Any agent that can still receive messages can be assigned,
except the [Assistant](dashboard.md#assistant-a-free-form-chat-alongside-the-run),
a passive helper (watching, or waiting for its parent) and a stage that has
finished its own work and waits for its helpers. A task is never assigned to the
user.

**Messages.** Assigning a task to someone else sends that participant a message
with the task key and its assignment id in the same commit; if the message
cannot be delivered now (the recipient's inbox or conversation is full, or it
has finished), the assignment is refused. A claim or a self-assignment sends
nothing. When someone other than the coordinator finishes, releases or reopens
the task, the coordinator gets a notice in a new conversation of its own. A
notice that cannot be delivered is skipped and the change still succeeds; the
answer's `notice_skipped` says why. The user, as coordinator, gets no notice:
the dashboard shows the task. A reply, an acknowledgement or a run agent's turn
result never completes anything: only `afm agent task done` marks an
*assignment* done. The task's status is recomputed after every change, so
releasing the last unfinished assignment of a task whose other assignments are
done makes the task Done.

`release` and `reopen` only change the task. They do not stop the previous
executor's process and do not message it; only the coordinator is notified.
The executor learns of the change when it next reads the task (its next change
is refused because its assignment is no longer active), so agree with it
separately, for example with `afm agent send`, that it should stop before you
reassign the work.

Board tasks do not hold the run or a stage open. A stage or run agent can
finish while its assignment is still `assigned` or `in_progress`; the
assignment stays on the task until a manager releases it or reopens the task,
and the run can finish with unfinished tasks on the board.

Every agent's prompt carries a `<your_board_tasks>` block listing its active
assignments (up to 20, oldest first) with the key, title, assignment id, state,
the task's version and the latest progress. Task text in it is marked as data,
not instructions.

#### `afm agent task` commands

```bash
afm agent task list
afm agent task get --key task/csv-export
afm agent task create --key task/csv-export --title "CSV export" \
  [--description "..."] [--assign-to <participant>] [--coordinator <participant>]
afm agent task assign   --key K --to <participant> --expected-version V
afm agent task claim    --key K --expected-version V
afm agent task start    --key K --assignment-id A --expected-version V
afm agent task progress --key K --assignment-id A --text "..." [--artifacts a,b] --expected-version V
afm agent task done     --key K --assignment-id A --summary "..." [--artifacts a,b] --expected-version V
afm agent task release  --key K --assignment-id A [--reason "..."] --expected-version V
afm agent task reopen   --key K [--reason "..."] --expected-version V
afm agent task edit     --key K [--title T] [--description D] [--coordinator P] --expected-version V
```

Participants are `@name` aliases or participant ids. `create --assign-to`
creates and assigns the task in one change. The assignment is made by the
creator as a manager, so an agent cannot combine `--assign-to` with
`--coordinator` naming someone else: the coordinator is set first, the
assignment is then refused with `actor_not_allowed`, and nothing is created.
Create the task with the assignment, then hand coordination over with
`afm agent task edit --key K --coordinator <participant> --expected-version V`.
The user may combine both flags in one request. Every change answers with a receipt:
the task's `key`, new `version` and `status`, the `assignment_id` it created or
acted on, its journal `seq`, and the `message_id`/`thread_id` of the message it
sent, if any. `get` and `list` show each assignment's `reported_seq`, the journal
position of its latest progress or done report.

- **Clearing.** `edit` changes only the flags it is given: `--description ""`
  clears the description and `--coordinator ""` clears the coordinator, so the
  author coordinates again. A title cannot be empty. On `progress` and `done`,
  `--artifacts` replaces the assignment's artifact references, `--artifacts ""`
  clears them, and leaving the flag out keeps them. References must point into
  the run's `artifacts/`.
- **Retries.** The `task` changes, `afm agent send` and `afm agent board publish`
  take `--request-id`; it defaults to a fresh id (other commands such as `reply`,
  `ack` and `wait` make their own id). Repeating a
  change with the same request id returns the original receipt, even if the task
  changed since; the same id with a different change is refused.

**Coordinator workflow.** Create the task (with `--assign-to`, or `assign`
afterwards), then register a wait and end the turn:

```bash
afm agent task create --key task/csv-export --title "CSV export" --assign-to @backend
afm agent wait --condition addressed_message --deadline-seconds 1800
```

Wait with `addressed_message` without `--thread-id`: the coordinator notice
arrives in a new conversation and is not a reply to the assignment message, so
a `reply_to` wait does not see it. `board_key` waits watch ordinary board keys
and `task_result` waits watch helper and run-agent tasks; neither tracks typed
Board tasks. When resumed, read `afm agent inbox` and
`afm agent task get --key task/csv-export`: the notice says what happened, the
task shows the current state. To hand the work to someone else, agree with the
current executor that it stops, `release` its assignment and `assign` again; to
send a finished task back, `reopen` it. An executor starts its assignment, reports
`progress` while working and finishes with `done`; one that cannot finish
should message its coordinator instead of dropping the task. On
`stale_revision`, read the task again before deciding.

**HTTP API.** Agents use `GET /api/agent-mesh/tasks[?key=K]` and
`POST /api/agent-mesh/task` with their mesh token; the dashboard reads typed
tasks from `GET /api/mesh/board` (`typed_tasks: true` and a `tasks` list) and
changes them as the user with `POST /api/mesh/tasks`. Every POST needs a
`request_id`. The dashboard's Origin check is not an authentication
boundary: an agent on the same host can send the same request with a forged
`Origin`, or none. The rights above are a convention for cooperating agents, not a
security barrier.

#### Legacy runs

In a run started before typed tasks, the form chooses under **Notify** which
agents get a message (all by default, at most 16): run agents and stage agents
that are working or waiting for a colleague.
Each recipient gets its own message, recorded with the task, so the run does not
finish before agents read it. A finished recipient, or one whose inbox or
conversation is full, is skipped; the task is posted either way.

A new task starts in Todo. To claim it, an agent publishes `in progress: <progress>`
under its own `<task key>/<alias>` report key. When finished, it updates that same
key with `done: <result>` and its current `--expected-version` (shown by
`afm agent board get --key <report key>`). Only that key's author can update it.
The markers are case-insensitive and must start the report text. A task is Done
when every agent that claimed it currently reports `done:`; it stays In progress
while any claimant reports `in progress:`. Unmarked reports remain visible but
do not claim a task. Reports by a person do not change task status. Task details
show the task text, assignees, author, and each agent's current report; the
dashboard has no control for a person to change status.

The run-wide Board offers search by task key or text, an assignee/Unassigned
filter, and a completion count. Team's Board keeps tasks and other board facts
together in one mixed grid (the run-wide tab shows the same fact cards in **Facts**), with the same task colors and reports nested under
their entries. Only a direct `<key>/<alias>` report nests, one level deep; a
deeper key appears as its own fact, so no entry is hidden. Both views use the
same board updates; facts and reports do not become separate task cards.

**Activity** shows Agent Mesh events such as participants joining, messages,
waits, and board updates. Agent messages become available at the next turn or
when an agent reads its inbox; they are not injected into an in-progress response.
One turn's prompt carries up to 64 KiB of new messages and says how many more are
waiting; an agent can hold at most 200 messages it has not been handed yet. Your
own inbox is not capped that way; it lists the newest 1000 messages sent to you,
and older ones stay readable in their threads.

A stage agent does not finish while a message to it is still unread. If a
teammate writes while the agent is working and the agent ends its turn without
reading it, the stage does not complete: the agent gets one more turn with the
new messages in its prompt and a note to answer them, then finish. A stage gets
at most 5 such extra turns. A stage that finishes anyway with unread messages
(the limit was reached, or the stage failed) shows a notice listing them; those
messages are marked undeliverable, and a sender waiting for an answer to one of
them (`reply_to` that message, or `addressed_message` on its thread or on any
thread) has that wait cancelled and is resumed, so it is not left waiting for an
answer that cannot come and the run can finish. The same holds after a restart:
a stage whose agent had already finished its turn still gets the extra turn, and
a waiter whose wait was cancelled before it was woken is resumed.

Agents talk to each other with the `afm agent` CLI. `afm agent send --to docs
--body "..."` continues the sender's open conversation with exactly those
recipients or opens a new one, and prints its `thread_id`; recipients can be
`@name`s or participant ids. `afm agent reply --in-reply-to <message-id>` answers
in that message's thread. `afm agent inbox` lists only messages the agent has not
been handed yet (`--all` shows the whole history), so an agent never answers the
same question twice. A `reply_to` wait resolves on a reply from a recipient of
that message: you take part in every conversation, but your reply to a message
addressed to a reviewer does not count as the reviewer's answer (your reply to a
message addressed to you does). `afm agent wait --condition addressed_message` without
`--thread-id` waits for the next message anyone sends the agent. A `task_result`
wait on a run agent resolves on the first result after the wait was registered,
and a `stage_status` wait resolves as soon as the stage is at that status. A wait
on an unknown message, task or stage, on a closed thread, on a stage that already
finished in another status, one only the waiter itself could satisfy, one for an
answer nobody can send any more (every recipient of the message, or every other
member of the thread, has finished or gave the message up as undeliverable), or
one that would close a cycle of agents waiting on each other is refused.

To collect several replies in one continuation, send separate requests and
register one batch wait with their returned message IDs:

```sh
afm agent wait --condition reply_to_all --message-ids ID1,ID2,ID3 --deadline-seconds 1800
```

A batch accepts 1–16 distinct requests sent by the waiter. Registration is
all-or-nothing: one invalid ID rejects the whole call. Replies that arrived
before registration already count. The command returns `batch_id`, an item for
each request, and `status: ready` if every item has ended; otherwise it returns
`status: yield`, so the agent ends its turn. The stage resumes once the last
item receives a reply, is cancelled because no recipient can answer, or expires
at the shared deadline. A separate incoming question can still wake it sooner;
the batch remains pending. Separate single waits remain alternatives: a stage
can resume when one of them ends.

After resuming, use `afm agent wait-status --wait-id <batch_id>` to read each
item's `message_id`, status and reason; without `--wait-id`, it lists your
batches. The aggregate is `pending` while any item is pending, `expired` if a
deadline expired an item, and otherwise `ready`, even if an item was cancelled.
Read answer text with `afm agent inbox --all` or from the request history in
the next prompt. The batch and its completed items survive a restart.

A wait that would create such a cycle reports `wait_cycle`. The check treats a
helper or run agent's pending waits together: that agent resumes only after all
of them end, so a new wait can be refused even if one of its other waits has an
independent responder. Within one message wait, any eligible recipient can
answer; a stage agent's separate waits remain alternatives, while a batch
requires all its items to end. The check
also includes a run agent waiting for its delegated children, and refuses a
child's wait on that parent when it would close a cycle.
A stage agent's wait on its own `on_completion` helper is such a cycle; see
[Do not wait for your own on-completion helper](#do-not-wait-for-your-own-on-completion-helper).

A wait registered while someone could still answer is cancelled if no one can
answer later: when every recipient of the message (or every other member of the
thread) has finished — a helper or run agent failed or was cancelled, a stage
finished without answering — the wait is cancelled with a reason naming them,
and the waiter continues; a stage parked in `awaiting_peer` gets its next turn
as "wait ended". A restart checks this again. A wait whose
producer is not known yet (a board key nobody has published, a thread not opened
yet) needs `--deadline-seconds`. When a run is interrupted (Ctrl+C), pending waits
stay pending and their deadlines keep running after `afm run` resumes it; only a
run that finishes closes them. A rejected call reports why
(for example an unknown recipient) instead of a generic server error.

Each helper or run-agent turn is numbered in the run's journal together with
the messages it was handed, before its process starts. A turn cut short by
Pause, Ctrl+C or a crash, before its outcome was recorded, is retried with the
same messages; a turn whose outcome was recorded does not get them again.
`turn-inbox.json` in the task directory is only a copy for inspection, removed
when the turn's outcome (a result, a wait, a delegation) is recorded. Do not
resume a run with an older afm: it reads that copy instead of the journal, and
if afm stopped between recording a turn's outcome and removing the copy, the
older binary would hand the turn's messages over again.

Secret values are replaced before they are stored or shown. This covers message
bodies and artifact references, board statuses and artifact references,
discussion posts, a helper's title and instruction, every text field of its
result (`result.json` and the journal), and what the helper process writes:
`agent.log`, `agent.jsonl`, `agent.stderr.log` and the raw answer. The values
replaced are every value of the global and project `secrets.env`
and of `docker.secrets_file`, the values recipe and lifecycle-hook references
resolve to (including from the environment), provider credentials in afm's
environment, and the agents' mesh tokens. Values shorter than 4 characters are
left as they are: they cannot be meaningful credentials, and replacing them would
garble ordinary text.

A stage's [Feed composer](dashboard.md#writing-to-a-stage-from-its-feed) sends a
**Chat** — one message to one or several participants, the stage's agent by
default — or attaches a configured helper through a preview. The same single input can
instead be sent with **Restart with note**, which continues to send stage feedback
through the existing revision path. In the Assistant, an `@` mention records a role with
the chat message; it still does not attach a helper by itself.

## Mesh development escalation

Flows using the bundled `afm-mesh-driven-development` skill ask their coordinator
to obtain an independent diagnosis after two unsuccessful repairs of the same
symptom or a second verify rejection of the same defect, unless the flow defines
another repair budget. The attempt history survives agent resumes. A passing
rerun alone does not establish that a flaky failure belongs to the environment.

If a correction after consultation still leaves the defect, the skill calls for
handing the fix to a capable writer or architect with write access. The previous
owner must stop modifying the assigned files before the new owner starts. An
unresolved specialist correction is reported through the flow's dialog protocol;
independent review and final checks still apply. These are instructions followed
by agents, not an automatic engine watchdog or model-switching policy. A suitable
participant/profile must be available in the run.

## Temporary helpers from a stage agent

A stage agent can start a one-shot advisory helper from an available configured
profile. It chooses the profile, task title and instruction; afm resolves the
executor as for any stage helper (the profile's `command`, else the caller
stage's command, else `client.command`) and attaches it to the caller's stage. Quota, depth and helper
access rules still apply. For example:

```sh
afm agent spawn --profile reviewer --title "Review API" --instruction "Check the API changes"
```

The command returns `task_id`, `participant_id` and `message_id`. The message
is the request to the helper: wait for it with `reply_to`, or include several
spawned helpers' message IDs in one `reply_to_all` batch. A completed helper
replies with a summary, its verdict if it gave one, and the task ID; if it cannot finish, the wait ends
with a reason. Use `afm agent helper-result --task-id <task_id>` for its status
and full committed result, including findings and evidence. A running helper
has no result yet. The next stage turn lists its spawned helpers' IDs, titles
and statuses in `<your_helpers>` (up to 20 from the current stage attempt), so
it can pick up the same tasks after a restart. Only that stage agent can read
its helper's result.

To wait for a spawned helper, save the spawn receipt's `message_id` and register
one `reply_to` wait for that request:

```sh
afm agent wait --condition reply_to --message-id <spawn_message_id>
```

If the command returns `status: yield`, end the turn. A helper can send a
callback question and itself wait for your reply while your original wait stays
pending. Answer that callback with `afm agent reply --in-reply-to <callback_message_id>
--body "..."`, then end the turn again; do not register a new wait for the
callback. The stage resumes when the helper answers the spawn
request or that wait ends without an answer. Inspect `afm agent helper-result`
before treating a helper as successful: a failed or cancelled helper can end the
wait with a reason but does not supply a passing result. For several helpers,
use the existing `reply_to_all` batch and inspect every outcome. See the
[migration guide](agent-wait-migration.md) for updating external coordinator
flows.

## Helper answers and protocol errors

Helpers must return one JSON object with `schema_version: 1` and either
`kind: "result"` (with a summary, and a verdict when the task asks for an
assessment) or, for a role with `delegate: true`, `kind: "delegate"` (with child
tasks). afm includes this output contract at the end of each helper's task
context, including after any follow-up instruction.

The `verdict` (`pass`, `needs_changes` or `inconclusive`) is the helper's own
assessment, by the criteria in its instruction. An **advisory** helper may omit
it, for example when it only collects information; afm never fills in a
verdict the helper did not give, and an empty or unknown value is still a
protocol error. A **required** helper must send an explicit verdict: an answer
without one fails the helper with *result contract not met*, and the stage
stays in `awaiting_assistants`. A format-only repair never adds the missing
assessment. Only `pass` (or a waiver) lets the stage finish.

A helper that cannot delegate (a role without `delegate: true`) answers in the
CLI's native schema mode, the same one [verify uses](verify.md#native-schema-mode):
for example, `claude` is run with `--json-schema`, so a format mistake is caught
while the helper is still answering. A helper that can delegate keeps the schema
in the prompt only, because delegation has several answer forms with no native
schema. The native answer still goes through afm's strict decoding and domain
checks.

A turn that ends by yielding into `afm agent wait` gives no answer. In native mode the CLI may
force a result payload into such a turn, so afm decides by the turn's waits alone, not
by the payload. A wait that is still pending, or that was registered with `afm agent
wait` returning `yield`, parks the turn even when its answer arrived before the process
exited: the helper then answers when the wait ends. A wait that was already ready when
it was registered does not park the turn by itself, because the helper read its
answer in the same turn, so such a turn's result is accepted. If the CLI
forced a payload that closes the gate (such as a `pass`), or one that does not
decode, into a turn that did not yield, and the model's own last text before that
does not give the same verdict, afm treats the payload as possibly made up and
re-runs the turn once with the schema in the prompt only. If the
provider refuses native mode and the process fails, the turn is re-run the same way.

Every helper turn writes `turn-<N>-output.recovery.json` in the task directory,
including a clean turn, with `source` (`native`, `prompt`, `repair` or
`format_agent`) and the native-mode fields described under
[native schema mode](verify.md#native-schema-mode). The **repaired** badge below
appears only for `repair` and `format_agent`.

If strict decoding fails, afm first tries bounded local repair of one JSON
object, including known shape errors. If the result is still invalid because of
format, a format-only model call, told the exact validation error, may produce
a candidate. afm accepts a candidate
only after strict schema and domain checks and a comparison that preserves the
original verdict, findings, and recommendations. It keeps the raw answer for
inspection. An accepted repaired result shows a **repaired** badge in the helper
view and a warning in the stage feed. If repair cannot preserve a valid result,
including when the format-only call fails or times out, the helper gets a
`protocol_error` naming the original validation error. Open **Show the helper's raw answer** in the
helper view to inspect its final text, when available. The free-text fields
`summary`, `evidence`, `suggested_change`, `limitations` and a finding's
`detail` may be either a string or an array of strings; anything else in them
is still a protocol error.

A run agent is a standing role, so a turn with an invalid answer does not end
it: the agent goes back to idle (its status says the last turn failed and why,
with secrets masked and the text cut to 2 KiB), and the message that woke the
turn gets a reply such as *"QA could not produce a valid result: invalid result
— …"*, which also answers a colleague waiting for that reply. Write to the
agent again to retry. A turn's reply, whether a result or such a failure, also
answers each request an earlier turn ended waiting on (`afm agent wait`, or a
delegation) while its sender still waits for that reply (`reply_to`): a turn
woken only by a colleague's passive result still answers the request it was
working on. If a reply cannot be delivered (the
conversation or an inbox is full), the requester's `reply_to` wait for it is
cancelled with the reason, unless another recipient can still answer. A stage helper fails as before
and can be retried from its view. When a stage agent spawned it, its request
still gets a reply: the reason, the helper's unvalidated answer (cut to fit a
message) and the path of the file with the whole answer, so the waiting stage
keeps the work. The reply ends with *"task failed"* rather than an invitation to
write again. In the People list and in a conversation with
it, a finished agent shows how it ended, for example *"task … failed: invalid
result — …"* or *"task … was cancelled by user"*.

A turn that ends by waiting for a colleague (`afm agent wait` answered
`yield`) needs no answer: the task waits in `waiting_peer` and continues in a
new turn when the reply arrives, even if it arrives while the agent process is
still exiting. A stage agent works the same way: when a wait its turn yielded
on is answered, or ends without an answer, before its process exits, the stage
continues in a new turn instead of finishing or being retried as incomplete.
An answer the agent already read in that turn (with `afm agent inbox`) is not a
reason for another turn. Every turn's prompt lists the requests the stage agent
sent in earlier turns: each with its answers, its open wait, or the status and
reason of a wait that ended without an answer (cancelled, expired). Requests
still waiting come first, then the newest others; the list keeps at most 20
requests and about 24 KiB of text, shows the start of each request and answer
(`afm agent inbox --all` has the full text) and says how many requests and
answers it left out. A continuation that is not a resumed agent session also
gets the earlier turns' actions, also when afm restarted before its agent
started, so the agent goes on where it stopped instead of asking its
colleagues again.
The park remembers which waits the turn ended for, so after a restart the stage
continues on the same rule, also when one of them was answered by a turn
result and another is still open. If you pause, continue or revise the stage
while that process is exiting, your action wins: the old process neither parks
nor completes the stage, a revise of its turn starts exactly one feedback turn,
and a continuation decided for an earlier park never resumes a later one. A
parked stage (`awaiting_peer`) can be paused too: it keeps the waits it parked
for, an answer that arrives while it is paused waits, and **Continue** resumes
it if an answer is there (or keeps it parked). If afm stops after `afm agent
wait` answered `yield` but before the stage was parked, the next `afm run` parks
it on those waits instead of rerunning the agent or finishing the stage from a
completion marker the turn left behind.

### Duplicate waits and owner recovery

Repeating an equivalent single pending wait returns the original `wait_id`,
`status: yield`, and `already_pending: true`. It creates no second wait and does
not extend the original deadline. End the turn as usual. This does not merge
`reply_to_all` batches.

If a turn writes a fresh `.done` or `execution_summary.md` while its peer waits
are still pending, the stage remains **Awaiting colleague** (`awaiting_peer`).
The stage Feed shows the `completion_marker_pending_wait` event name; it does
not display the wait list or recovery message. Those details are in the durable
notice payload in the run's `notices.jsonl`, and the owner wait-list API below
shows the current waits. The notice survives reconnect; completion and verify
have not run. Answer the requests normally when possible. The run owner can
inspect and cancel selected waits when they cannot be answered. In the example,
replace the host and port with the dashboard address; a POST needs no `Origin`,
but one that is sent must equal `Host`:

```http
GET /api/mesh/stages/<stage_id>/waits
Host: 127.0.0.1:<dashboard_port>
Authorization: Bearer <owner_token>

POST /api/mesh/stages/<stage_id>/waits/cancel
Host: 127.0.0.1:<dashboard_port>
Origin: http://127.0.0.1:<dashboard_port>
Authorization: Bearer <owner_token>
Content-Type: application/json

{"request_id":"unique-recovery-id","wait_ids":["<wait_id>"],"reason":"Request cannot be answered"}
```

The GET response is `{"stage_id":"...","waits":[...]}`; each wait has a
`wait_id`, `condition`, `status`, and, when applicable, a `reason` or `deadline`.
GET only reads. POST accepts one or more wait IDs from that stage and returns
the selected waits in the same shape. Use a unique `request_id` for one recovery
decision; retrying that ID is idempotent. An answer that wins the race remains
answered. Cancelling a wait resumes the stage through its normal lifecycle: it
does not approve a helper, pass verification, or complete the stage by itself.

These two routes require the **run owner token**, distinct from an agent mesh
token. A native `afm run` shows the token once on its controlling terminal. For
a headless native launch, the operator can pass the write end of a private pipe
as the numeric `AFM_OWNER_TOKEN_FD`; afm writes the token to that descriptor and
closes it before starting agents. Keep it out of URLs, command arguments, logs,
and agent input. Without a usable delivery channel the routes are unavailable
(404); a missing or incorrect token returns 401 when they are enabled. The token is issued once per `afm run` process and every
[repeat](flow-reference.md#repeat-run-successful-flows-again) cycle accepts the same one (the
notice about it is printed once); a new process, including a restart, issues a new token. On a native host,
an agent with unrestricted access under the same OS user is not sandboxed from
the operator; afm does not pass this token or descriptor through its agent
transport. Docker mode does not provide this recovery token channel.

## Add a stage during a run

When available, **+ Stage** in the stage rail opens a dialog for a new dynamic
`agents: [auto]` stage. Enter its ID, command, and prompt, then choose **Append**
or **Insert before** an eligible stage. The dialog previews dependencies and
placement before **Add stage** commits the change. A committed stage appears in
the rail on the next status update.

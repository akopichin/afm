# Web dashboard

The dashboard is the default `afm run` mode. `afm run --mode core` serves the same
API without the Web UI: see [Core mode](core-mode.md).

On startup (if `server.open_browser: true`) the dashboard opens. Its URL is always
printed as a separate block set off by blank lines, so it stands out from the run
header and stage logs:

```text
  ➜  dashboard: http://localhost:9876
     open this URL in your browser to follow the run
```

The second line is shown only with `server.open_browser: false`, and only for the
first [repeat](flow-reference.md#repeat-run-successful-flows-again) cycle; later
cycles print the URL block without it. In a terminal the block is coloured. With
`NO_COLOR` set (see [no-color.org](https://no-color.org)), or when output goes to a
pipe, a file or CI, the same text is printed without colour codes, so
`grep 'dashboard: http'` still finds it.

In message and feedback fields, **Enter** submits and **Shift+Enter** adds a line.
This applies to Feed Chat/Restart with note, Team and run conversations, the Assistant,
dialog answers, notes to agents, and plan, question, file and review-note editors.
Creating stages, agents, helpers and Board tasks keeps its existing behavior.

## Feed after sleep or a hidden tab

When the tab becomes visible again or the browser reports that the network is
back, the Feed reads the event history at once and adds the events it missed,
each one once. The server sends a heartbeat every 30 seconds. If a visible tab
has heard nothing for 45 seconds, it treats the connection as dead and opens a
new one without waiting for the old one to close. A tab that received a message
recently keeps its connection, so an ordinary switch between tabs does not
reconnect. The rows you have opened stay open and your reading position stays
where it was. An agent action shows the same text in the Feed and in the history;
its length is limited by `executor.truncate_output` (no limit by default).

## After the run ends

In dashboard mode, `afm run` keeps the dashboard up for 5 seconds after the final
result, whether or not a tab is open, and then stops (Ctrl+C stops it at once).
An open tab shows the final state of every stage and keeps what it has loaded.
Once afm has exited, new plans and files cannot be opened in that tab.

## Following a repeated flow

When [repeat](flow-reference.md#repeat-run-successful-flows-again) starts the next
cycle, the dashboard closes briefly and starts again on the same port. An open
tab reconnects and switches to the new run automatically, without a manual
reload. Its Feed and stage histories show the new run's events; conversations
and unsent stage drafts from the previous run are cleared. With
`server.open_browser: true`, afm opens a tab only for the first cycle.

The layout is a **stage rail** on the left plus one **tabbed workspace** on the
right. The selected stage's Feed can also show a People panel on wide screens.

- **Stage rail** — a compact vertical timeline of the run: status nodes (filled
  for completed stages), each stage's `id` (its `name` as a tooltip), a human-readable status
  line, and, in the rail head, the
  run progress (`done / total`). Attached helper tasks appear beneath their stage;
  a stage that has not started yet shows a [declared-helpers hub](#declared-helpers-before-a-stage-starts);
  **+ Stage** is available when a live stage can be added. A stage using
  [AI-verify](verify.md) shows a small
  verify-status badge next to its status line; it's a durable field computed
  server-side from the stage's own notices, so — unlike the feed it used to be
  derived from — a completed verify outcome stays visible for as long as the stage
  exists, regardless of how much other event activity has happened since. (One
  exception: a stale `running` verify badge is hidden once the stage itself is
  terminal — `done`/`failed` — so it can't pulse beside a finished dot.) On narrow
  viewports the rail collapses into a slide-over drawer (open with the ☰ toggle
  next to the tabs). On wider screens, drag the rail divider, use Left/Right while
  it is focused, or double-click it to restore its default width. The width is
  saved in the browser. Run metrics (Started / Elapsed / Idle / Backoff) live in
  the header, center; the afm version appears at the bottom of the rail.
- **Workspace** — a permanent **Feed** tab (a messenger-style view of the
  *selected stage's own* event history, capped at its last 2,000 events) plus one
  contextual tab for the selected stage — live/actionable, or completed with a
  plan or Q&A history to reopen. In `team` mode, when Agent Mesh is available,
  run-wide **Team** and **Board** tabs appear beside each other. Team opens the
  participant roster and conversations; Board groups tasks by status (see
  [Board tasks](collaboration.md#board-tasks)). There is no visible **Full feed**
  tab. Feed always reflects whichever stage is selected, including an old,
  already-completed one. Clicking a `pending` or `done` stage stays on Feed; read-only
  history is not opened automatically. A completed stage that has a plan or an
  answered-question history still exposes that contextual detail tab, so its
  **Plan | Dialog** history is always one click away — you just have to click the
  tab, it never opens on its own. When a stage needs action the contextual
  tab is labelled by kind (**Approval / Question / Paused / Failed / Hook
  failed**) with a count and a glow, and the workspace auto-opens it — one
  active view at a time, filling the whole area. When several stages await
  action, prev/next navigation steps through the queue. If an action arrives
  while you're mid-task — typing in a note field, with an overlay open, or while
  the **Hold the agent while you type** pause is in flight — the workspace does
  **not** steal focus: the contextual tab appears and glows as a beacon, and the action opens
  automatically the moment you finish (blur the field, close the overlay), as long
  as it's still current. It is never silently dropped. Merely focusing a checkbox
  (such as the **Hold the agent while you type** toggle) does not count as typing,
  so a question arriving then opens right away.
- **Following the Feed** — the Feed stays at the newest event while you are at
  the bottom. Expanding an `N tool calls` series or scrolling up keeps your
  reading position, and the **Jump to latest** button shows how many events
  arrived below. Collapsing the series near the bottom, scrolling back down or
  pressing **Jump to latest** follows new events again.
- **Long runs** — the Feed and the Team **Activity** tab are virtualized: only the
  rows near the viewport are in the page, so a long run stays smooth and the
  whole client-side history scrolls continuously, with no **Show earlier**
  button. An `N tool calls` series is one summary button; its calls appear
  when you expand it, and the series stays expanded (and an opened verify
  report or **Raw** body stays open) after you scroll away and back. Clicking a
  quote scrolls to its message; if the message is outside the loaded history, a
  "Message is outside the loaded history" notice appears instead. Because
  off-screen rows are not in the page, browser find (**Ctrl/Cmd+F**) and text
  selection reach only the mounted rows. The Activity tab renders only while it
  is selected. To check dashboard memory and scroll behaviour on a long run,
  use the `scripts/dashboard-load/` fixture (fake agents, no LLM; see its
  README).
  Known limitations: while events stream in and the list holds a long
  conversation before them, a focused tool-series button can lose keyboard
  focus to the Feed when old rows are evicted; and after **Jump to latest**
  from far above the end under a very high event rate (about 40–50 per
  second) the view can briefly trail the bottom until it catches up.
- **Stage header** — a compact row above the selected stage's view shows its name
  and current status. When applicable it shows a reply count, **People**,
  **Retry** for a failed stage, and **Pause** or **Continue**. **People** shows
  and hides the [People panel](#people-panel) and is highlighted in the theme's
  accent color while the panel is visible. **Pause** and **Continue** are
  icon buttons with accessible labels.
- **Approval / Question views** — the plan with line-by-line review and inline
  comments, or the agent's question with answer options and a free-text reply, each
  with a fixed bottom action bar.
- **Failed view** — a failed stage shows the **Stage failed** banner. **View in Feed**
  in the banner opens the Feed of the stage the view is showing, including after you
  moved through the attention queue, so you can read what the agent did before it
  failed. The view and focus mode are not otherwise changed. A **Hook failed** banner
  has no such button.
- **Dialog history** — while a question is active, answered history is collapsed by
  default so the current question stays in view. Expand it with **EXPAND HISTORY**;
  when there is no active question, the full history is shown automatically.
- **Folder icon (Docker mode only)** — opens the [project file browser](docker.md#project-file-browser).
- **Est. cost tile & Cost tab** — the header's fifth metric shows the run's estimated
  cost and opens a **Cost** tab with a per-stage/overhead/total breakdown; the stage
  rail shows a quiet per-stage cost. All of it can be switched off — see
  [Cost tracking](#cost-tracking) below.
- **Helpers** — attached helper tasks appear beneath their stage.
  Select one to see its messages, tool calls, result and controls. Its
  [activity history](collaboration.md#selected-helper-activity) is separate from
  the stage Feed and stays available after the helper finishes; messages and
  tool calls update in place, and a tool shows its start and outcome. The view
  includes a **repaired** badge for an answer whose JSON needed repair or the
  raw answer behind a protocol error when available. With collaboration on,
  your conversation with a stage's agent lives
  in its **Feed** (see [Chat](#chat) and
  [Conversations in the stage feed](#conversations-in-the-stage-feed)); **+ Stage**
  can add a stage to a live run. See [Helpers and collaboration](collaboration.md).

The **+ Stage** button is hidden when adding stages is disabled by
[`add_stage.enabled` or `AFM_ADD_STAGE`](config-reference.md#adding-stages-during-a-run);
it is not shown as a disabled button. In that state `/api/status` reports
`capabilities.add_stage: false`, and `/api/run/graph/preview` and
`/api/run/graph/commit` return HTTP 404. The setting takes effect when afm
starts or resumes the run.

### Insertion points

A stage with `stages_from` is an [insertion point](planned-stages.md#insertion-points) of a planned stages flow: it
has no agent, so the dashboard does not list it or count it in "X of Y done" while it goes its normal way. When the
plan is added, its stages appear in the list in place of the point, without reloading the page. A point that failed
or is paused is shown like any stage, with the reason it failed. For a failed point, fix the plan file and press
**Retry**; for a paused one, press **Continue** (for a budget hold it opens the budget window: raise the
limit and choose **Save and continue**). It has no
message field and no helper button, because there is no agent to talk to. In the **+ Stage** dialog a stage that depends
on a point that has not added its stages yet shows the plan file ("stages planned in `plan/stages.json`") instead of the
point. `/api/status` marks a point with `stages_from`, and a hidden one with `hidden: true`; `afm report`, `afm check`
and MCP skip a hidden point as well.

### Declared helpers before a stage starts

A stage that has never started and declares `assistants:` in `flow.yaml` shows a
small dashed hub in its rail row, with the number of declared helpers. Hover,
focus or tap the hub to open an orbit of helper circles with their initials; hover
or focus a circle for a tooltip with the helper name and trigger, for example
`QA gate · On stage completion · Required` (`· every 5m` for a loop). Up to four
helpers are shown at once; with five or more, three circles plus a **+N** circle
that pages through the rest. Escape or a tap outside closes the orbit.

The orbit is a preview: no helper tasks exist yet, so nothing can be selected or
changed. The hub disappears when the stage first starts, including its planning
phase (helpers of a stage with planning attach only after plan approval); from
then on the attached helper tasks appear beneath the stage as usual. Stages
without declared helpers show no hub, and the hub is not shown when
[collaboration](collaboration.md) is disabled.

## Usage-limit waits

When an agent hits a provider usage limit, its stage shows **Usage limit** in
the rail. The stage panel shows the provider, limit window when known, the
expected resume or next check time, and a countdown. The Feed records a notice;
it remains visible after reconnect. `afm check` also shows the wait reason and
time. A helper task can show the same wait in its task row. Times in the panel
use the afm host's time zone, as described under [Message times](#message-times).

The stage resumes automatically when its wait expires. If you have reset the
limit yourself, press **Limit reset, continue** in the stage header or the stage
panel. Every stage, verify step and helper that waits for the same provider
makes one attempt at once, with a fresh session; if the provider still refuses,
it waits again. A stage or helper you paused stays paused: use its **Continue**.
The button does not change the account or the key an agent uses. A provider quota with no reset, a reset beyond
`usage_limit.max_wait`, or too many consecutive refusals instead shows a paused
stage with the reason. See [Stage lifecycle](stage-lifecycle.md#stage-lifecycle)
and [Usage limits](config-reference.md#usage-limits).

## Waiting for a colleague

When a stage agent yields on a peer wait, its rail status is **Awaiting
colleague**. If that turn also wrote a fresh completion marker, the Feed shows
`completion_marker_pending_wait` as an event name. It does not display the
pending waits or recovery message; those are in the durable notice payload in
the run's `notices.jsonl`. There is no recovery button in the dashboard; the
run owner can use the [authenticated wait list and cancel API](collaboration.md#duplicate-waits-and-owner-recovery)
to inspect current waits before deciding which requests cannot be answered.

## Team workspace

In `team` mode, Team appears when the dashboard's first Agent Mesh roster probe
succeeds; a 404 hides it. This gate is separate from stage collaboration. Under
**Messages**, the left pane opens on **Conversations**; switch to **People** to
find a participant.
Search applies to the visible list. The action above it is **New conversation**
or **Add run agent**, respectively. Conversation rows show the latest saved
message preview and relative time, and sort by message sequence rather than wall
clock time. On wide screens, the newest conversation is selected on first load
unless you choose something else. **Board** and **Activity** cover the whole run
and have no conversation heading.

A conversation can have an optional topic. Select a person for an untitled
direct message, or create a titled discussion with the same person without
merging them. **Edit topic** can save or clear the selected conversation's topic;
changes persist after reload and do not change message order. **New to you**
counts conversations with new incoming messages in this dashboard page, and
filters the list when pressed. Reading at the bottom of a visible conversation
clears its marker; reading while scrolled up does not. The first roster snapshot
sets the baseline, and reloading the page resets it. Leaving Team for the Feed and coming back keeps the
selected conversation, its unsent draft and its reading position. On narrow screens, select
from the list and use **Back** from the conversation; on wide screens, drag or
keyboard-resize the divider. See [Team conversations](collaboration.md#team-conversations)
for messaging and participant details.

Answers to agent requests are linked the same way as in
[Run conversations](#run-conversations): the latest unanswered request in the
selected conversation is preselected as the reply target, so the agent's
`reply_to` wait resumes. Cancel the target to send a plain message, or choose
**Reply** on another message.

## Run conversations

In `assistants` mode, the **Run conversations** button in the workspace tabs
opens a right-hand panel for conversations that include you and someone else and
have no stage origin or stage participant. This includes conversations started by
run agents; conversations involving a stage agent or stage helper stay in the stage
Feed. The button appears when Agent Mesh is available and the run has such a
conversation. A message is not required: a run agent, whether declared in `team:` or
started from the dashboard, already has a conversation with you. Without one there
is no button, panel or extra space, and profiles, the Assistant and stage helpers
do not add them. When the first conversation appears, the panel stays closed; it
never opens itself. A closed conversation, or one with an agent that has finished,
stays readable, including after the run ends. The panel is available across Feed,
Plan, Cost, and Assistant views; changing views keeps the selected conversation
and draft. There are no People, agent creation, or board task controls in this
panel.

On wide screens the panel shares the workspace area; drag its left edge to
resize it. On screens 1180 px wide or less, it opens over the workspace as a
drawer. **Back** returns from a conversation to the list. Close the panel with
its button or **Escape**; the narrow drawer also closes when you click outside
it. Keyboard focus returns to the opener.

Only an explicit message from an agent addressed to you raises the new-message
signal. The closed opener pulses and shows a count; the conversation row and a
newly viewed message briefly brighten. Your own sends, agent-to-agent messages,
and passive turn results do not raise it. The signal survives a reload and
clears only when the addressed message is visible in the selected conversation.
If it is below the visible history, **New message below** jumps to it. With
reduced motion, the accent remains briefly without animation.

When an agent's latest unanswered request is selected, its reply target appears
above the composer. Sending your answer links it to that request so the agent's
`reply_to` wait can resume. You can cancel the target to send a plain message or
choose **Reply** on another message. A newer request does not replace the target
while you are typing.

See [Collaboration modes](collaboration.md#collaboration-modes) for configuration
and the controls available in each mode.

## Board tab

In `team` mode, the run-wide **Board** tab shows tasks in **Todo**, **In progress**,
and **Done** columns. Task cards are gray, blue, and green, respectively. Search matches a
task's key and text; the assignee filter can show one agent's tasks or unassigned
tasks. The header shows completed tasks out of all tasks. Below the columns, a
**Facts** section lists the other board entries (key, version, status, author,
artifacts and the reports on them) with the same cards as Team's Board subtab; search
and the filter do not apply to it, and it is absent when the board has no facts.
**New task** opens the posting form, and selecting a card opens its text, assignees, and current reports.
New tasks start in Todo.

In a run with [typed tasks](collaboration.md#typed-tasks) (every run started by
this afm version), the form's **Assignee** picker can assign the task to one
agent at once, or leave it with **Nobody yet**; the agent is told about it
immediately. The picker, like the **Assign to** list in task details, offers
every reachable run agent, idle or paused ones included, and the agent of each
reachable stage that is working (running, planning, revising or retrying) or
waiting for a colleague (`awaiting_peer`). The Assistant and helpers are not
offered. A card shows each assignee with its own state —
**Assigned**, **In progress** or **Done** — so an assigned agent is visible
before it starts, and search also matches the latest progress or result. Task
details show the title, description and latest note, every active assignment
with its result (or its progress when there is no result yet) and artifacts,
and a **History** of released and
reopened assignments. As the user you can **Assign** a task that is not Done,
**Release** an active assignment that is not done, and **Reopen** the task,
with an optional **Reason**; the column itself still follows the agents'
assignments. If the task changed meanwhile, details reload it (**Task changed,
reloaded**). When the answer to a change was lost (a network error or a server
error), clicking the same action again — the same action on the same task,
assignment and recipient — resends the original change with its request id,
even if the task changed in between; a different action or recipient is a new
change. Likewise, posting a new task again resends the lost create, assignee
included, as long as the title still gives the same task key; a title with a
different key is a new task. A successful post clears only the text that was
actually sent. Closing the form or the details forgets the pending retry.

In a run started by an older afm, statuses come from agent reports, the form
picks agents to **Notify**, and there is no control for a person to move a task
between columns.

Team keeps its own **Board** subtab. It shows the same color-coded task cards in
one mixed grid alongside non-task board entries, without status columns. Both
views update from the shared board. While it loads, the Board tab says so; if
loading fails, **Retry** is available. If a later refresh fails, the last loaded
cards stay visible with an out-of-date warning.

In `assistants` mode neither Board view exists: the Board is off for the dashboard,
agents and the CLI. See [The Board in `assistants` mode](collaboration.md#the-board-in-assistants-mode).

## Message times

Event rows in the stage **Feed** and Assistant history, and message
bubbles in **Team**, Run conversations, and stage Feed conversations, show the message time as `HH:MM`
in the host's 24-hour clock. Hover over the time, or focus its label or enclosing
interactive row with a keyboard, to see the elapsed gap (`+7s`, `+2m`, etc.). The
first item in a feed or displayed conversation block shows `+0s`. The time label
has a larger hover area, and switching labels does not move the row. Its native
tooltip and accessible name include the full host-local date and time, down to
seconds, and the gap. With touch alone, `HH:MM` remains visible; the gap needs a
pointer or keyboard focus, and the native tooltip depends on browser hover/focus
support.

The clock uses the time zone of the OS running afm, including its `TZ` override,
even when the browser is in another zone. In automatic Docker mode, afm passes
the launching host's zone to the container. When an IANA zone name is available,
historical daylight saving time follows that zone. If the name is unavailable or
the browser cannot use it, the display falls back to the host's signed UTC offset
reported by `/api/status`; this fixed offset cannot reconstruct historical
daylight saving changes.

## Assistant — a free-form chat alongside the run

Open the **Assistant** — a large centered modal over the dashboard — to talk
directly to the same agent your flow uses (`client.command`), in the same working
directory and environment as the flow's stages. Use it to ask questions, probe the
project, or run a quick command-style exchange *without* touching the run.

- **Open it** with the **Assistant** button in the header, or press **Cmd/Ctrl+`**
  (the backquote key, recognised physically so keyboard layout doesn't matter).
  Focus moves to the message field when it opens. Opening the window by itself
  does not call the model; **Escape** closes it. The header button carries a
  small indicator — it lights while a reply is in flight and
  flags an unseen result once one arrives while the window is closed.
- **One conversation per run, one turn at a time.** The chat keeps a single
  conversation tied to the run. While the Assistant is replying you can keep
  sending: the message goes into a durable queue on the server and the field is
  cleared. Queued messages appear under **Queued (N)** with their context
  (stage or **No stage**); **Remove from queue** deletes one that has not started.
  When the current turn ends, afm takes the longest run of waiting messages that
  share one context and sends them to the agent as the next turn, shown as
  separate lines in one **You** bubble; a message with a different context waits
  for its own turn. Accepted does not mean read: a message stays queued until its
  turn starts. **Stop** or a failed turn does not clear the queue — the next
  group starts by itself. The queue survives closing the window, reloading the
  page and restarting afm. Messages sent to `@assistant` through Agent Mesh join
  this history too, but they wait for their turn and are never merged into a
  group; while the modal queue is not empty, a Mesh turn and the end of the flow
  wait for it. A normal finish of afm works through the accepted queue first,
  for up to 5 minutes; `Ctrl+C` interrupts the running turn and keeps messages
  that have not started for the next resume (see
  [Stopping afm run](stage-lifecycle.md#stopping-afm-run)).
- **Independent execution.** The Assistant chat has its own journal and its own
  cost accounting; it is *not* part of any stage. Its turns do not change stage
  status or trigger stage timers or lifecycle hooks, and an error in a turn cannot
  fail a stage. Mesh messages to and from the Assistant appear in their original
  Team or stage Feed conversations. When Agent Mesh is available, the Assistant
  appears in Team as **Assistant** with the handle `@assistant` in newly registered
  runs, and a separate chip names the executor it runs (for example **Claude
  Code**). Older runs keep their saved `@side` handle; their roster entry is shown
  as **Assistant** too, without rewriting the journal.
- **Messages from colleagues appear here too.** A message addressed to `@assistant`
  from Team, a stage Feed, or an agent starts a turn in this conversation. The
  incoming message is labelled **From <sender>**; while it runs, the header says
  **Replying to <sender>…**. The agent receives the sender and original Mesh
  conversation in its prompt, so it can answer there with `afm agent reply`.
  If it does, and writes no separate final answer, its linked reply is also shown
  in this modal. Otherwise, a successful final answer is posted back to the
  original conversation unless the agent already replied explicitly. A failed
  turn or unavailable conversation settles with **Could not answer** or an
  undeliverable receipt in the source conversation. Automatic turn results do
  not trigger an automatic answer back to their sender.
- **The agent outlives the HTTP request.** Once a message is accepted the agent runs
  under afm's own lifetime, not the browser request — closing the window or reloading
  the page does **not** interrupt it. **Stop** is available only for a turn started
  from this modal; it cannot stop a colleague's turn. `Ctrl+C` or afm shutting
  down also ends the work. Reopening the window catches you back up on whatever
  ran while it was closed.
- **afm assembles the context, with an explicit budget.** Each turn is a fresh
  agent call (a turn may carry several queued messages); afm rebuilds the conversation itself rather than relying on the agent's
  native resume. The assembled prompt has a hard byte budget — exceeding it is a
  `context_limit` error, never a silent drop of older turns. The budget is checked
  when a turn starts: a group that does not fit is shortened to the largest fitting
  prefix, and a message that cannot fit alone is marked failed (`context_limit`) and
  the queue moves on.
- **File comments can be sent to the Assistant from the Docker file browser.**
  Use **Send** on one comment or **Send all (N)**, select Assistant, and optionally
  add a message. While the Assistant is busy the packet is queued like any other
  message; the accepted request appears in Assistant history. See
  [File comments](#file-comments-docker-mode).
- **Mention a helper role.** When collaboration is available, type `@` in the
  message field to choose a configured role. A mention is recorded with the
  message; it does not attach a helper by itself. See
  [Helpers and collaboration](collaboration.md).

The Assistant is on by default whenever the dashboard is up. Disable it with a
toggle resolved **flow `side_agent` > env `AFM_SIDEAGENT` > config
`side_agent.enabled` > default ON**:

```yaml
# .afm/config.yaml
side_agent:
  enabled: false        # turn the Assistant off for this project
```

```yaml
# flow.yaml (top level) — overrides config and env for this flow
side_agent: true
```

`AFM_SIDEAGENT=0` disables it for a single run (and `=1` re-enables), overriding the
config but not an explicit `side_agent` in `flow.yaml`. When it is off the manager is
never created: the `/api/side-agent*` routes are not registered, the `side_agent`
capability reports `false`, and the header **Assistant** button is hidden.

Because it runs an arbitrary agent command with full project access, its endpoints
require a trusted local client. This loopback boundary does **not** depend on the
toggle: on a native host afm **always** binds the dashboard to `127.0.0.1`, and in
Docker mode the port is **always** published loopback-only (see [Docker](docker.md)) —
the dashboard also exposes unauthenticated mutating stage/flow APIs, so the bind is
unconditional regardless of whether the Assistant or file browser is enabled.
Remote/authenticated access is not supported in this version.

## Executor names

Wherever the dashboard shows who runs an agent, it shows a readable **executor
name** instead of the raw command: `Codex Reviewer`, not `codex-as-claude`. The
server resolves the name from [`command_names`](config-reference.md#executor-names)
in the global or project `config.yaml`, then a built-in list (`Claude Code`,
`Codex`, `Cursor Agent`, `OpenAI`, `OpenAI Agent`), then the command's file name.
It is presentation only; the command that runs, participant handles and the
journals do not change. The name is a separate chip next to the participant's own
name: `Architecture` is the participant and `Codex Reviewer` is its executor.

The name appears in:

- the stage **People** panel and the **Assistant** row of the Team roster. The
  other Team roster rows do not show an executor chip;
- the sender header of a message in a Team conversation and in the stage Feed;
- the context line above the Feed, for example `Stage 1 of 2 · Development Agent`;
- **Attach helper…**, **Add run agent** and the attach confirmation, for example
  `Codex Reviewer (profile)` and **Configured executor**;
- the **Assistant** window, and the **Executor** line of the **+ Stage** preview;
- [Verify](verify.md#naming-a-step) lines in the Feed and the rail's verify
  badge, for an AI step.

A long name is shortened with an ellipsis in the chip. Hover over any of these
to see a tooltip with the full name and a second line `Command: <raw command>`.
Names are plain text: a name such as `<b>Tag</b> Agent` is shown literally. Names
come from the config read at start, so after you edit `command_names` restart
the run; earlier history shows the new names as well. If the server sends no name
for a command, the chip falls back to `<prefix>-1`, `<prefix>-2`, … with one
number per command and the raw command in its tooltip; the prefix is
[`unknown_command_name`](config-reference.md#executor-names), `Unknown` by default.

To hide the raw command from every tooltip (leaving only the full name), a skin
sets the CSS variable `--afm-raw-command-tooltip: none`; see
[Themes](#themes).

## Themes

The dashboard ships with three built-in themes; choose one with `theme:` in
`.afm/config.yaml`:

- **`graphite`** (default) — the product skin: material hierarchy on a cool graphite
  canvas, indigo interaction accent, mint success and amber attention, in both dark
  and light modes.
- **`goga`** — the classic look of the early dashboard: compact monospace text, a low header, flat dark tech
  palette with a teal accent and the Goga wordmark.
- **`novacorps`** — a hi-tech theme (mint accent, monospace, scanline/neon decor).

Empty or unknown values fall back to `graphite` (an unknown value logs a warning to
stderr). The legacy `theme: coffee` value is still accepted as a compatibility alias
that normalizes to `graphite`. Light vs. dark mode is toggled inside the dashboard
itself and is independent of the theme choice. A fully custom skin can be supplied
via the top-level `skin_dir:` config option (a directory containing `index.css`),
which overrides the built-in theme.

Checkboxes (composer options, file picker, dialogs) take their colours from the
active theme and mode instead of the browser's native look.

A skin can also hide raw commands from the [executor-name](#executor-names)
tooltips by setting `--afm-raw-command-tooltip: none` on `:root`. The tooltips then
keep the full name (and a Verify step's number) without the command. To keep a
built-in look and only add this, point `skin_dir` at a directory whose
`index.css` imports the built-in skin:

```css
/* .afm/skin/index.css, with skin_dir: .afm/skin in config.yaml */
@import url("../graphite/index.css");
:root { --afm-raw-command-tooltip: none; }
```

The dashboard serves a custom skin at `/skins/custom/` and the built-in ones at
`/skins/<theme>/`, so `../<theme>/index.css` reaches a built-in skin; use `goga` or
`novacorps` in place of `graphite` for those looks. Without the variable the tooltips show the command as before. The
visible text does not change: an unnamed shell Verify step still reads
`Verify step 1 · make test`.

The dashboard uses entrance animations as content appears. The reply-to-thought
quote chip and the line-comment quote mark glow in, taking their accent color from
the active theme. The newest feed message slides and fades in over 420 ms with a
brief accent glow that disappears by the end of the animation. In a collapsed
`N tool calls` series, the number briefly grows and flashes in the theme's accent
color when the agent adds a call to a series you already see; it does not play when
the series first appears, on page load, or when you switch stage or feed filter.
All of them honor
`prefers-reduced-motion`: if your system requests reduced motion, they collapse to
effectively instant.

## Stage time

Every stage that has started shows how long it has been going.

- **Stage rail** — a time under each stage name, such as `3m 05s` or
  `1h 02m 03s`. A stage that has not started shows `—`; a started stage that has
  spent no time yet shows `0s`. The figure for an active stage ticks every second.
- **Cost tab** — a **Time** column with the same figures, plus a summary of
  **Run elapsed**, **Stage work**, **Stage waiting** and **Stage paused**.
  Expand a row to see its **Time breakdown**. When a stage spent time waiting for
  you or paused, the time carries a quiet note, such as `42m 31s (28m 35s idle)`.
  The time still includes the idle part. Hover or focus the note to see
  *Idle includes approval/reply waits and pauses.*

Time is counted from the stage's **first start** and includes retries, waiting and
pauses. Time before the first start (waiting for dependencies, a run that has not
reached the stage yet) is not counted. It stops when the stage is `done` or
`failed`, or when the run ends. **Retry** on a failed stage counts the time it
spends waiting to be scheduled again, and the earlier time stays.

The idle note is **Approval & replies** plus **Paused** from the breakdown below.
Helper waits, backoff and scheduling are not idle. It is absent when that sum is
zero or the stage time is unknown (`—`). It is per stage and is not the run-level
**Idle** metric in the header. That metric counts the time when at least one stage
is waiting for a human, so with parallel stages it is not the sum of the stages'
idle notes.

The breakdown splits the time into three groups:

| Group | Statuses |
|---|---|
| **Working** | `planning`, `running`, `revising` |
| **Waiting** | **Approval & replies** — `awaiting_approval`, `awaiting_user_input`, `hook_failed`, and `awaiting_assistants` or `awaiting_pre_completion` when a required helper task needs your decision; **Helpers & colleagues** — `awaiting_peer`, and `awaiting_assistants` or `awaiting_pre_completion` while helpers are still working; **Backoff & usage limits** — `retrying`, `awaiting_quota`; **Scheduling** — a started stage that is `pending` or `ready` again (shown only when above zero) |
| **Paused** | `paused` |

The figures come from the server and are derived from the
[event log](internals/event-log.md), so a reload, a resumed run and `afm check`
agree. The dashboard adds the running part of the current interval and rounds
each group down to whole seconds, so the groups always add up to the total. While
the dashboard cannot reach `/api/status` (for example when the connection is
lost), the figures stop instead of running ahead of the server and catch up when
the connection returns.

**Run elapsed** is the duration of the run (the same figure as **Elapsed** in the
header). **Stage total** — the sum of stage times — can exceed it when stages run
in parallel. After a crash the stage times and **Run elapsed** both stop at the
last record in the log, so the gap until you resumed is not counted. Older
runs are supported: their logs are replayed like any other. Only a stage whose
start the log cannot place — it started before the first `run_started` record, or
its history exists only in a migrated `state.json` — has an unknown time. Such a
stage shows `—` and **Incomplete time** in the Cost tab, and it is left out of the
totals, which then say so.

## Cost tracking

The dashboard surfaces the run's **estimated** cost in three places:

- an **Est. cost** tile in the header (the run total; an amber marker flags a coverage
  gap or that the accounting writer went unavailable),
- a **Cost** tab — the same per-stage / run-overhead / total table as `afm report`
  with a [**Time**](#stage-time) column, each row expandable into its time breakdown
  and a token-mix breakdown,
- a quiet per-stage figure in the stage rail once a stage has a priced record — while
  an active stage's first estimate is still pending, a small spinner sits in its place.

The Cost tab also opens [**Models & agents**](#models-and-agents), a breakdown by
model and agent with the list of agent jobs.

All three are a **list-price estimate**, not an invoice. To hide them entirely, set
`accounting: { enabled: false }` (or `AFM_ACCOUNTING=0`) — cost is still collected
into `usage.jsonl`, just not displayed. See [Cost accounting](accounting.md) for the
full model (token semantics, `pricing:` overrides, coverage, and the display switch).

The **Cost** tab also lists the run's [spending budgets](budgets.md#in-the-dashboard)
(run, stages, helpers, run agents, including scopes with no limit), each with an
**Edit** button, whether or not accounting is displayed. Budget warnings appear in
the stage feed, the stage rail shows a `Budget N%` badge, and a stage stopped by
its budget shows a **Stopped by budget** banner.

With accounting off, or on a run with no usage data, the **Cost** tab is still
available as **Stage time**: the same summary and **Time** column without the token
and cost columns. The rail keeps showing stage time.

## Models & agents { #models-and-agents }

The **Cost** tab has a compact **Models & agents** entry between the time summary
and the stage table. It shows how many models and agents the run used and opens
details that answer which model or agent spent the tokens and time, and in which
job. **Cost overview** returns to the tab. The entry is there whenever the server
provides agent-job analytics, also when accounting is off. See
[Agent jobs and agent time](accounting.md#agent-jobs-and-agent-time) for what the
figures mean.

The details have three views. Filters and sorting are kept while you switch
views, tabs and stages, and they reset when you open another run.

- **Breakdown** — **By model** or **By agent**. Every row shows **Jobs**,
  **Agent time**, **Tokens** and **Est. cost** with its share of the total, and an
  arrow that opens the matching jobs. By model, a row also shows the provider and
  how many agents used the model. By agent, a row shows the role (**Stage agent**,
  **Helper**, **Run agent**, **Verify**, **Assistant**, **Run overhead** or
  **Unattributed**) and the model, or **Mixed models** / **Model unknown**. Two
  helpers of one profile are two rows. Select the **Tokens** total above the
  table to see uncached input, cache read, cache write and output. The **Assistant**
  row is marked **Outside run total**.
- **Agent jobs** — one row per job, ten per page, with **Job / stage**, **Model**,
  **Start**, **Duration**, **Tokens** and **Est. cost**. **Start** is the time since
  the run began, counted as active time (for example `+1m 05s`), not a clock time.
  A failed or interrupted job is labelled (**Failed**, **Interrupted**, **Idle
  timeout**, **Usage limit**, **Cancelled**). Use the **Agent**, **Model** and
  **Stage** filters (**Run-wide** and **Unattributed** are stage choices too),
  **Sort**, the **Previous jobs** / **Next jobs** buttons or the column headers.
  Changing a filter or sort goes back to the first page; **Clear filters** resets
  them.
- **Charts** — the same data as bars. Choose **By model** or **By agent** and
  compare **Estimated cost**, **Agent time** or **Tokens** (only the ones the mode
  allows). **When agents worked** is a timeline of jobs on the run's active time.
  Selecting a bar opens the matching jobs; selecting a timeline job opens the jobs
  list on its page with the row highlighted. A job whose start cannot be placed,
  such as one interrupted by a crash, is counted but not drawn.

Each model keeps one colour in every view, and the colour is never the only
sign: every bar, row and legend entry also has a text label. A collapsed **How
usage is counted** note explains agent time, tokens and cost. On a narrow window
the tables become cards with labelled values, without horizontal scrolling.

The figures follow the same [display switches](accounting.md#turning-the-display-off)
as the rest of the Cost tab:

| Setting | What the details show |
|---|---|
| accounting on, `show_money: true` | tokens, agent time and **Est. cost** |
| accounting on, `show_money: false` (default) | tokens and agent time; no cost column, sort, chart button or price label |
| `accounting.enabled: false` | jobs and agent time only; no tokens, no metric switch |

If you change these settings and restart while the page is open, a sort or chart
metric that is no longer available switches to the first one that is. The details
are loaded only while they are open and refresh when the run's usage changes. If
an update fails, the last data stays with a notice that it may be out of date, and
**Retry** appears after an error. Unknown values are shown as `—`, and partial
data gets a label such as **Partial time** or **Partial tokens** with the reason
(for example "a job was interrupted, its duration is unknown" or "this run has no
agent jobs journal"), never a made-up `0s`.

## Inline plan comments

When a stage is in `awaiting_approval`:

1. Hover the plan — each source line, including an empty line, table line or
   code fence, has a comment target. Click its line number or text to open a
   comment form at that line.
2. Write a remark — the target stays highlighted and shows a saved-comment indicator.
3. Click "Send revision (N)" — all comments are sent to the agent, each tagged with
   its source line (`Line N: …`).

The editor saves with **Add** (or **Update** for an existing comment) or
**Cmd/Ctrl+Enter**. **Escape** or ✕ folds it without discarding nonempty text;
unsaved edits show **Draft** when folded. Plan and question
comments survive switching tabs or stages within the run, but not a page reload or
new run. **Approve** stays disabled while the plan has unsent comments. Comments on
an older plan version can be shown, copied or dismissed; they are not sent with a
new version. Question answers and free-text drafts are likewise retained until sent.

On a server that reports `capabilities.conditional_approval`, **Approve** approves
exactly the plan revision the tab shows: it reads the plan through
`GET /api/stages/{id}/approval` and sends that revision with the approval. If the
plan changed elsewhere in the meantime, nothing is approved; the tab reads the plan
again and says *The plan changed while you were reviewing it…*, and you approve the
new plan after reading it. Another refusal is shown as *Failed to approve: …* with the
server's reason. While the plan is not loaded (it failed to load or is being reloaded),
**Approve** is disabled and **Reload plan** reads it again; this applies to servers
without the capability too, which still use the older `POST /approve`.

The plan renders as markdown (lists, tables, blockquotes and code stay intact),
while comments anchor to the exact source line, even inside a paragraph, list
item or table row. A wide table scrolls within the plan on a narrow screen.
Keyboard: the plan body is navigable (↑/↓ move between commentable lines, Enter
opens the form). The `## Assumptions` and `## Acceptance Criteria` headings stay
in the document without separate collapse controls. The same line commenting
works on an agent's **question** in the Communication channel, for every pending
question including ones with listed options. **Send feedback** answers the question
and resumes the agent; it does not approve a plan or choose an option. Comment
drafts left from an earlier question can be copied or discarded.

## Writing to a stage from its Feed

A messenger-style composer is pinned to the bottom of a stage's **Feed**.

There is always **one** input. With collaboration off (`AFM_COLLABORATION=0`) it is
the plain note field, shown only while the stage is `running` (and not a script
stage); it works like **Restart with note**. With Agent Mesh and collaboration on, a
**Send as** group of two buttons above the input chooses what Send does with what
you wrote:

- **Chat** (selected by default) — ask or tell people in the run; the agent keeps
  working on its task. Available for any non-script stage while the run is going,
  whatever the stage's status.
- **Restart with note** — the agent stops and restarts its current phase with your
  note as new instructions. The button is there only while the stage can be restarted: `running`, `awaiting_approval` or
  `awaiting_assistants` or `awaiting_pre_completion`, and not during a review pause.

Choosing a way sends nothing. The text, the attached images, the selection and the
cursor stay exactly as they were, and the keyboard focus stays on the button you
pressed; only the **To** row, the hint, the Send button's label and the options
beside **Send as** follow the chosen way. Write first and decide afterwards: the
same text and images can go out as a Chat message or as a restart note.

The input, the **Send as** choice and the people picked as recipients are kept per
stage: switching to another stage, the Feed following the run to the next stage, or
opening another tab and coming back restores them. They are not kept across a
page reload. When Agent Mesh becomes available only after the composer appeared,
it switches to **Chat** unless you already chose a way, started writing or
are holding the agent for a restart note.

If the chosen way stops being available (for example the stage finished, or the
run was paused), your text stays, Send is off and the reason is shown under the
input. afm never turns Chat into Restart with note, or the other way round, by
itself: a **Use Chat** / **Use Restart with note** button offers the other way and
you press it.

A send in progress owns the input: until it finishes, the other way cannot send the
same input. You may keep typing meanwhile. When the send succeeds only what was
sent is removed, so anything you typed or attached after pressing Send stays. If you
changed the reply while the request ran, the whole input stays, because it no longer
belongs to what was sent.

### Restart with note

1. Select the stage and open its **Feed** tab (with the **Send as** group, pick **Restart with note**). The
   input is a growing textarea, an **Attach** button and a send button.
2. Type your note and send it — click **Restart with note** under the input (without
   collaboration the send button does the same), or press **Enter**
   (**Shift+Enter** inserts a newline). **Attach** lets you paste or upload an image,
   and in Docker mode reference a project file. An image sent with the note is
   removed from the composer once the send succeeds, even if you edited the line
   after its `[Screenshot: …]` label; if the send fails it stays.
3. The agent finishes its current step, then receives SIGINT (a graceful interrupt,
   not a kill); the stage moves through `revising` and restarts the same phase
   (planning/implementation/review/autonomous) with your note folded into its
   context, then continues toward `done`. An agent waiting for its helpers
   (`awaiting_assistants`) has finished its turn; Restart with note starts it again.
4. Your note appears in the Feed as a right-side bubble carrying its text, alongside
   the agent's own messages (it is not clickable — it's a record of what you sent).

In this way the **To** row shows only the stage's agent: a restart cannot be addressed
to a helper or another agent. The recipients and options you set for Chat are not
used, but they stay and come back when you return to Chat. A `/loop` command is not
sent as a note: the input shows **Slash commands run in Chat** and offers **Use Chat**,
with your text kept. Attaching a helper is not done from here either: the chosen
helper gets no note and nothing is created.

Click **↩** on one of the agent's thoughts to answer it; see
[Replying to a thought or a message](#replying-to-a-thought-or-a-message). Without
collaboration the button is named **Restart with quoted note** and quotes the thought
into the one restart note field.

### Chat

The **To** row above the input lists who the message goes to:

- People you click in the [People panel](#people-panel) — each click adds a
  recipient chip; your text is left as it is.
- `@handles` you type in the text. Type `@` (or click **+** in the **To** row) to
  pick someone under **This run**, **This stage** or **Other stages**; their `@handle` goes into
  the text and shows as a chip. A handle typed by hand counts too.
- Nobody named — the stage's own agent, shown as a dashed **stage agent** chip.
  If it cannot read a message (the stage has finished, or it waits for its
  helpers and reads a note only through Restart with note), the row says why and you must pick
  someone; **Use Restart with note** switches the way when it is available.

**×** on a chip removes that recipient everywhere it came from: the pick and
every mention of them in the text (a full id such as `@stage:docs` included). A
name nobody in the run has, an alias several people share, someone who can no
longer receive messages, or a picked person who has left the run is marked on
its chip and explained under the input; nothing is sent until you fix it. afm
never sends to someone else instead.

Sending posts **one** message to all recipients:

- A new message whose recipients include **the stage's own agent** is a post in
  your conversation with that agent; anyone else you named joins that same
  conversation. This is the path that can interrupt the agent and that marks a
  post the stage finished without answering (**Not answered**). While the stage
  is `running`, an **Interrupt agent** switch appears next to the **Send as**
  buttons (not in the **To** row): switched on, the agent stops its current turn,
  answers your message, then continues its work; off, it reads the message at its
  next inbox check. You choose it for each send.
- Any other message — without the stage agent, or a **↩ Reply in conversation** —
  goes to exactly its recipients: into your open conversation with those people
  that this stage's feed shows (a reply stays in the conversation it answers), or
  a new one there, opened in the same step.
- Once the stage has finished, its agent is no longer the default recipient, but
  you can still name it (`@` or the People panel): the chip says *finished — post
  recorded, not read*. The post is kept in your conversation with that stage and
  reaches the other agents you named; the stage's agent does not read it.

**Enter** sends; **Shift+Enter** adds a line. While there is text, a hint under
the input shows these shortcuts. With the `@` menu open, **Enter** selects the
highlighted person or role instead of sending.

**Interrupt agent** is reset after each successful send and kept after a failed
one, so a retry interrupts too.

A failed send keeps the draft and shows the
server's reason; sending it again is the same message, never a duplicate. Under
the input each recipient gets its own delivery state: *Accepted · waiting for an
inbox check* until afm actually hands the message to that agent's turn or inbox
read, then *Delivered*; *Paused · waiting for Continue*, *Unavailable*, and
*Answered* once that recipient replies.

**Attach to stage** in the `@` list lists available configured roles: picking one
adds an *Attach helper* chip, and Send opens the attach preview with your text as
the helper's assignment (it must be the only recipient). See
[Team conversations](collaboration.md#team-conversations).

### Replying to a thought or a message

A reply is context for the one input, not a second input. Choosing it keeps the text
and images already in the field, and one reply is active at a time: choosing another
replaces it, **✕** on its chip removes it. Removing a reply also removes the recipient
it required, and keeps your text, images and the recipients you chose yourself.

**↩ on a thought** of the stage's agent (**Reply to this thought**) quotes it in a
**↩ In reply to** chip above the input and moves the keyboard focus into the field
(pressing **↩** on the same thought again only returns the focus). With collaboration
it selects **Chat**; without it, **Restart with note**. In Chat the thought's author,
the stage's agent, becomes a required recipient — shown in **To** without a **×** —
and it stays when your text already mentions `@reviewer` or you picked someone else:
they are added, never swapped in. The new message goes to the stage's agent through
the stage discussion, as an ordinary post, not as a reply to the thought.

The quote is not part of your text. It is added in front of what you wrote only when
you send — the same way for Chat and for **Restart with note** — and an `@handle`
inside the quote addresses nobody; only `@handles` you typed do.

**↩ Reply in conversation** on a message in the feed (see
[Conversations in the stage feed](#conversations-in-the-stage-feed)) selects **Chat**
and makes the message's author a required recipient of the answer. The reply stays in
that conversation: if your text or the picked people name someone who is not in it,
their chip shows an error and Chat cannot send until you remove them — afm never drops
them silently and never sends the text to another conversation.

Switching such a reply to **Restart with note** keeps your text and images, but the
conversation reply is not sent with a restart: the chip says so, the **To** row shows
the stage's agent, and the message is not quoted into the note. Going back to Chat
before sending restores the reply and its recipients. If the conversation closes
while you write, your text and images stay and the chip says **This conversation is
closed.**; Chat cannot send it as a new message, and the chip offers **Remove reply**
or **Use Restart with note**.

After a successful send, the text and images that were sent are cleared, and the reply
ends with them once nothing new is left in the field. Text you typed or images you
attached while the request was running stay, and so does the reply they belong to.
If you replaced or removed the reply meanwhile, the whole input stays. After a failed
send everything stays, and sending again is the same message.

### Repeating a prompt with /loop

In **Feed → Chat**, type `/loop` to see syntax guidance and selectable
**5m**, **15m** and **1h** intervals. For example:

```text
/loop 5m @watcher Check the latest logs
/loop 5m --until-stage-end @watcher Check logs until this stage ends
/loop list
/loop stop L1
```

The `@` menu offers existing run agents and this stage's helpers. One explicit
target is required; later mentions are part of the prompt. **Start loop** or
**Enter** creates the schedule; **Shift+Enter** adds a line. The receipt names its ID, next tick
in host time with seconds, original Feed and stop command. If a stage has no
display name, its ID identifies the Feed. The receipt stays until the next edit
or Escape; `/loop list` retrieves saved schedules after a reload.

A run-agent loop continues after stage auto-advance, with ticks and replies
still shown in its original Feed. A helper loop ends with that helper's stage.
List and stop work from other Feeds, including a completed stage while the run
remains open, without a recipient or Interrupt switch. The list includes ended
loops and their reasons. Stopping prevents future ticks; an agent already
working can finish its current turn.

Loop commands have their own route: ordinary **To** selections, reply recipients
and helper-attachment chips do not receive their text. A selected reply's quote is
not added to the command, and a successful command leaves the reply selected. An
invalid command keeps the draft and shows an error; **Restart with note** asks you
to use **Chat**. See
[Repeating prompts with loops](loops.md) for fixed-slot timing, skipped ticks,
agent commands, thread limits and recovery.

### People panel

In `team` mode, with Agent Mesh and collaboration on, the stage **Feed** has a **People** panel on the right:
everyone this stage can talk to, in three groups — **This stage** (the stage's
agent and its helpers), **Run agents** (run agents and the Assistant) and
**Other stages** (in flow order, each with its helpers). It is the Team roster
with the selected stage on top; conversations stay in the **Team** tab.

To give the Feed more room, drag the divider at the left edge of the right-hand
People panel to the right; drag it left to widen People. Focus the divider and
press **Left** or **Right** to resize in 16 px steps. Double-click it to restore
the 280 px default. The panel can be 200–560 px wide, provided at least 320 px
remains for the Feed. Its width is saved in the browser separately from the Team
roster's width, so it survives reloads and tab changes. If the available space
shrinks, the panel becomes narrower without losing your saved preference; it
returns to that width when space grows again. If browser storage is unavailable,
resizing still works, but the width is not retained.

- Each row shows the person's `@handle`, what they are doing now and a presence
  dot. A chip next to the name shows the executor they run, by its
  [readable name](#executor-names): the stage's command for a stage agent, the
  resolved executor for a run agent or helper (the profile's command, or the one
  it inherits; see
  [Which executor a helper runs](collaboration.md#which-executor-a-helper-runs)). A run agent
  or helper also shows its read-only guarantee: **read-only** (an OS sandbox
  enforces it) or **no sandbox** (only the container or the prompt limits it).
  Both come from the server. For a live agent the guarantee is the one the
  current environment gives its command; if the agent was added under a
  different one (for example, a host run resumed in Docker), the badge's tooltip
  says so. A finished agent shows the guarantee it ran under.
- Click a person to add them to the composer's recipients: the composer switches
  to **Chat** (the text and images you were writing stay) and the person gets a chip
  in the **To** row; click more people to write to several at once. You can do this while the stage's composer is
  shown (any non-script stage while the run is going).
- A finished stage or task stays listed but is disabled (*Finished — can't
  write*). A script stage is listed but disabled too: no agent reads its
  messages. A stage that has not started yet can be addressed: it reads the
  message when it starts. An agent you just added shows under its `@handle` and
  can be picked right away.
- Two buttons at the bottom add someone new: **Add run agent…** opens the same
  dialog as **Add run agent** in Team (an agent of the whole run, which can talk
  to every stage); **Attach helper to stage…** opens the stage's **Attach
  helper** dialog (a helper that works for this stage's agent). The second is
  shown only while the stage can take a helper.
- In the **Attach helper** dialog, **Trigger** also offers **Pre-completion review**,
  with a hint that the helper runs after the stage agent finishes its turn, before
  verify, and that a required one sends the work back while an advisory one never
  blocks. See [Pre-completion review](collaboration.md#pre-completion-review).
- A stage in `awaiting_pre_completion` is shown as **Pre-completion review** in the
  stage list and the workspace header. The header adds the used corrections and
  the budget (for example `corrections 0 of 1`) and the decision; the round ID is
  in its tooltip. A reviewing round is background work with no attention badge;
  only a round that needs your decision shows the blocked badge and enters the
  attention queue. Open the helper task and **Waive…** it to decide the round
  again. Pause and Restart with note are available in this status. The feed
  shows the opened rounds, the requested changes with the correction count and the
  accepted round as readable rows that stay after a reload.
- In the **Attach helper** dialog, **Trigger** offers **On message**: the helper
  waits idle until it is sent a message, answers each one in its own turn and
  stays attached; its task view then shows **Waiting for message** and the last
  request. See
  [Helpers that wait for messages](collaboration.md#helpers-that-wait-for-messages).
- Where there is no People panel (for example in `assistants` mode, or with
  collaboration on but no Agent Mesh), the stage header has an **Attach helper…**
  button instead, shown under the same condition. It opens the same dialog.
- With `collaboration.hide_attach_helpers: true` (or `AFM_HIDE_ATTACH_HELPERS=1`) both
  **Attach helper to stage…** and the header **Attach helper…** are not shown, and
  **Add run agent…** and People stay. **Attach to stage** in the Feed `@` list and
  helpers that already exist are unaffected. See
  [Config reference](config-reference.md#configuration).

On a wide screen the panel is open by default next to the Feed. Click **People**
in the stage header, or **×** in the panel, to hide it; the Feed and composer then
use the full width. Click **People** again to bring it back at its saved width.
Your choice holds when you change stage or tab, until you reload the page. Picking
a person, **Add run agent…**, **Attach helper to stage…** and **Escape** leave the
panel open.

At viewport widths of 1180 px or less, the panel becomes a right-side drawer,
closed by default: open it with the **People** button in the stage header, which
is highlighted while the drawer is open. The wide panel and the drawer remember
their state separately: narrowing the window does not open the drawer, and
widening it restores the wide panel as you left it. The resize divider
is hidden; if it had keyboard focus when the layout changed, focus moves to the
**People** button. The open drawer takes the keyboard focus and keeps **Tab**
inside it; **Escape**, **×**, a click beside it or a pick closes it and returns
the focus. A long command is shortened with an ellipsis; hover it for the full
value.

### Conversations in the stage feed

With Agent Mesh and collaboration on, a stage's **Feed** also shows its conversations,
between the stage's own events in time order: conversations the stage opened
(its agent or helpers wrote first, you started one from this feed, or you added a
run agent from this stage's People panel), conversations its agent or one of its
helpers is in, and your conversation with the stage's agent. Each message
appears once, as its bubble, with Markdown rendered. Each message shows its
author, the command they run, **→** whom it is addressed to, the time, a quote of
the message it answers (click the quote to jump to that message) and a **turn
result** tag on a turn result. A post of yours that the stage finished without
anyone answering is marked **Not answered** (the mark goes once a reply arrives).

Runs recorded before conversations lived in the feed keep their stage
conversation log: its posts — including helper results with the evidence they
cited, which reached no inbox — show as read-only bubbles in journal order, once
each, next to the newer messages. Such a bubble shows its author's role and the
cited ids as tags; an agent's answer to your post counts as addressed to you, so
**Author's work** keeps it. Until that log is read, such a post shows as a
line such as *"reviewer posted in the stage conversation"*.

- Filter the feed with **All**, **Conversations** (only the messages) or
  **Author's work** (only the stage's own events). Each chip shows how many
  rows that filter shows. Messages addressed to you stay visible under every
  filter.
- **↩ Reply in conversation** answers that message in its conversation: the
  composer switches to **Chat**, the author becomes a recipient and a
  **↩ Reply in conversation** chip quotes the message, which is highlighted in
  the feed. It uses the text already in the one input and goes to that
  conversation's people only. Naming someone who is not in that conversation, or
  the finished stage's agent, is an error on their chip and Send stays off — a
  conversation never gains members. One message is answered at a time — choosing
  another replaces it; **✕** cancels. It is told apart from answering a thought by
  its colour. It is offered while the composer is shown, on open conversations you
  are a member of, and while the author can still read it. See
  [Replying to a thought or a message](#replying-to-a-thought-or-a-message) for
  Restart with note, a conversation that closes meanwhile, and what a send clears.
- A line such as *@qa is working* at the bottom shows who among the people in
  this stage's conversations, and its helpers, is in a turn right now.

The feed reads conversations by itself every few seconds, so a message appears
even when the live connection drops. It keeps the newest 2,000 conversation
messages of a stage; Team shows every conversation in full.

### Hold the agent while you type

A running agent can finish (or move on) before you're done typing a note. The
composer has a **Hold the agent while you type** toggle above the input,
aligned to the right, for this. With collaboration it is shown next to **Send as**
while **Restart with note** is chosen (in Chat that place holds **Interrupt agent**),
because only a restart note needs the agent to wait:

- With it **on**, clicking into the field while **Restart with note** is chosen
  pauses the running stage — the agent is put on hold and a banner shows
  *"Stage paused. The agent is on hold — it'll resume when you send."*
  Take your time; the agent won't advance past where it was. Clicking into the
  field in Chat does not pause.
- **Send** resumes the stage and delivers your note in one step. **Resume now** (or
  leaving an empty field and clicking away) un-pauses without sending.
- If you switch to **Chat** while the stage is held, nothing is resumed: the banner
  becomes *"Stage paused by you — Chat messages don't resume it."*, and a Chat
  message is sent without continuing the stage. Use **Resume now** to continue it.
  Switching the way never resumes the stage by itself, and a field that holds text
  keeps the hold when you click away.
- With it **off**, the composer behaves as above (Send interrupts the live agent, no
  pause).

The toggle is remembered across sessions. It reuses the ordinary pause and
note-delivery paths, so on resume the agent restarts the phase once with your note
in context. Only the stage you're writing to is paused — other running stages are
untouched.

At the `awaiting_approval` checkpoint you redirect the stage a different way — with
line comments and "Send revision" (see [Inline plan comments](#inline-plan-comments) above).

> An earlier version offered "Add a note for the agent" in a per-stage menu; that
> item was replaced by this Feed composer, and the menu itself is gone. **Pause**
> and **Continue** are icon buttons in the stage header, **Retry** appears there
> for a failed stage, and [stage buttons](#stage-buttons) follow the stage name.
> **Pause** is offered while a stage is `planning`, `running` (not for a running
> script), `revising`, `retrying`, `awaiting_peer` (parked waiting for a
> colleague's reply) or `awaiting_quota` (parked for a provider usage limit);
> **Continue** returns a paused `awaiting_peer` stage to its wait, and it goes on
> by itself if the wait was answered meanwhile.

A message whose post the server refuses — for example because someone you named
can no longer read it — keeps its draft and shows the server's reason under the
input (*"@qa cannot read this post (…) — remove the mention and send again"*).

## Feed focus

Focus mode gives one stage's conversation the whole window. It is on the stage
toolbar, above the Feed: **Focus** (an icon only in windows up to 1180 px wide —
its name and the **F** shortcut are in the tooltip and accessible name). The button
is offered on the stage's **Feed** and on every other view of that stage —
**Approval**, **Question**, plan or dialog history, **Paused**, **Failed**, **Hook
failed** and **Helpers**; it is not offered for a helper, or in **Team**, **Board**
and **Cost**.

In focus mode the run header, the tab strip, **Stages**, the [People
panel](#people-panel), the run conversations button and the dividers between the
panels are hidden. What stays is the stage toolbar (stage name and status,
**Pause**, **Continue**, **Retry**, [stage buttons](#stage-buttons)), the Feed
filters, the Feed and its composer. If another stage is waiting for you, the toolbar
also shows a button with that wait's tab label and count (**Approval**,
**Question**, …): it opens that Approval or Question view and keeps focus mode on.
From an Approval or Question view, **Feed** in the toolbar opens the stage's Feed and
also keeps focus mode on. **View in Feed** in the **Stage failed** banner does the same.

Nothing is reloaded when you switch: the composer draft with its selection, recipients,
reply and attachments, the reading position in the Feed (a Feed scrolled to the bottom
keeps following new messages) and the widths of Stages and People are the same as before.

**Turn on:** click **Focus**, or press **F** (the physical key, so it works on any
keyboard layout). **F** is ignored while you type in a field, with **Shift**, **Ctrl**,
**Alt** or **Cmd** held, when a key is held down, and while a dialog, the Assistant or a
Stages or People drawer is open. Opening focus mode closes an open People drawer.

**Turn off:** click **Exit focus**, press **F** or press **Escape**. **Escape**
closes the topmost thing first: an open `@` menu, the attachment menu, the Assistant
or another dialog. Only when none is open does it end focus mode, also from the
composer, where the draft and the cursor stay.

Focus mode ends only when you end it: **Exit focus**, **F** or **Escape**. The
dashboard never turns it off by itself, so answering a question or approving a plan
keeps it on. A view that opens by itself — an approval or question of another stage,
a stage failing, pausing or failing a lifecycle hook, a stage waiting for a helper
decision, or the Paused view after a click on **Pause** — opens inside focus mode,
with **Feed** and **Exit focus** in the stage toolbar. After you answer or approve,
the next waiting item opens, or the stage's Feed when nothing else waits. If the
wait had opened over **Cost**, **Team** or **Board**, you land on the stage's Feed
instead, because those views have no focus mode. Such a view opens by itself only
when you are not typing. Focus mode is not turned on again by itself when you return
to the Feed, and it is not kept after a page reload.

## Images in the feed (agent → you)

An agent can show you an image it produced — a chart, a rendered diagram, a
screenshot, a downloaded picture — right in the **Feed**. It publishes the file as
a stage artifact and references it by name; afm renders it inline.

1. The agent writes the image **atomically** to `$AFM_STAGE_DIR/artifacts/<name>`
   (a temp file, then `rename`), where `<name>` matches `[A-Za-z0-9._-]+` and ends
   in `.png` / `.jpg` / `.jpeg` / `.gif`. This contract is part of the agent's
   system prompt, so any agent can do it without extra configuration.
2. It then prints the marker on its own line in its narrative: `[AFM image: <name>]`
   (one marker per line; several images → several lines).
3. The Feed renders each marker as an inline image; the surrounding text renders as
   normal markdown.

The image is served read-only from that stage's artifact directory over
`GET /api/stages/<id>/artifacts/<name>` — addressed by stage + opaque name (never a
client-supplied path), format-checked (PNG/JPEG/GIF only), size- and
dimension-capped, and served with an `ETag` (revalidated, so an overwritten image
is never shown stale). External markdown images in agent text
(`![](https://…)`) are **not** loaded — a Content-Security-Policy and a renderer
rule keep the feed from fetching off-origin URLs.

## Stage buttons

A stage can declare named one-click actions in `flow.yaml`. Each button carries a
canned prompt; clicking it in the stage header delivers that prompt to the stage's
live agent — the same graceful-revise path as a Feed note, but reusable with a single
click.

```yaml
stages:
  - name: build
    buttons:
      Run linter: "Run golangci-lint and fix every finding"
      Rebuild:    "Rebuild the project from scratch and make sure tests pass"
```

The buttons sit in the header of the selected stage, right after its name and
status; their order matches declaration order. They are available while the stage
is `running` or `awaiting_approval` (not on `script:` stages) and are hidden while
the workspace shows a helper's branch instead of the stage itself. On a narrow
screen they wrap under the name.

## Stage note

You can attach a note to a stage that hasn't started yet (`pending`, not a
`script:` stage). A **Stage note** block appears above the Feed of such a stage.
Its text is spliced into the agent's context on the stage's **first** start, as
part of the original task (unlike a note to a running stage, which restarts an
already-running agent).

- **Add note** (or **Edit note**) opens an editor. **Save note** stores the text,
  **Cancel** returns to the saved text, and **Remove note** deletes it. The editor
  accepts pasted images and `@` file references like the Feed composer.
- **Cmd/Ctrl+Enter** saves and **Esc** cancels. Plain **Enter** adds a line,
  unlike in message fields. The text is shown as written, without markdown
  formatting.
- An unsaved draft is kept when you switch to another stage and back, until you
  reload the page.
- The stage rail marks a stage that has a note with a 📝 icon.

### Folding the note

The note has two modes, expanded and compact:

- Before the stage first starts the note is expanded. When the stage first
  starts, the note folds once into a one-line row; stages that have already
  started show the row from the beginning.
- The row shows the **Stage note** title, a one-line preview of the text, and a
  **Read only** badge. On a `pending` stage it shows **Edit note** (or **Add
  note**) instead. An unsaved draft is marked **Unsaved draft**.
- Click the title to expand or fold the note; with the keyboard, focus it and
  press **Enter** or **Space**. Expanded, the note scrolls inside its own card,
  so the header and the Feed composer stay in view.
- Your choice is remembered per stage until you reload the page or start a new
  run. After a reload the default applies again. Other stages changing state
  never changes a note you opened or folded.
- The note cannot be folded while an editable editor is open or a save is in
  progress. **Edit note** on the row expands the note and opens the editor.
- After the stage starts, a read-only draft can be folded and expanded again
  like any note. Expand the **Unsaved draft** row to reach **Discard draft**.

Once the stage starts, the note stays above the Feed as **Read only**, so you can
check what the agent was given. If it starts while you are editing, the editor
turns read only, keeps your draft and offers **Discard draft**; the note is not
saved. After you discard the draft, the note returns to the saved text in the
row. If the stage starts at the very moment you save, the dashboard warns that
the agent may not have received the note.

## File comments (Docker mode)

In **Files**, click a line number in the **FILE** view to write a local comment.
**Save** or **Cmd/Ctrl+Enter** saves and folds it; **Escape** or ✕ folds nonempty
text without saving it, and the card then shows **Draft**. **Delete** removes a
comment. Clicking a line does not pause the flow, including when an external
review pause is already active. These comments are separate from review notes.

Use **Files / Comments (N)** to see the full text, file and line for every local
file comment and open its source. On narrow screens, **Comments (N)** opens this
list in a drawer. The file preview also keeps comments under
their lines, and files with comments show **● N** in the file tree, search results
and changed-files list. A collapsed folder also shows the total number of comments
in files beneath it. Comments survive switching files and **FILE / DIFF** tabs.
Leaving a file — another file, **DIFF** or closing Files — folds its open editor
into a card; unsaved text shows **Draft**. Closing and
reopening Files also restores the selected file, tab and scroll position in this run.
Reloading the page or starting a new run clears the local comments.

Use **Send** on a comment card or **Send all (N)** at the bottom of Files. The send
dialog previews the comments and lets you add an optional message and choose
**one** recipient. Available choices are the Assistant and reachable stage,
helper or run agents; when Assistant is the only choice it is selected
automatically. **Send all** sends one message to the chosen agent, regardless of
recipients selected on individual cards. The Assistant route works without Agent
Mesh; if the Assistant is busy, the packet is placed in its queue (**Queued (N)**)
and can be removed there before it starts. Sending does not pause or revise a stage.

Before sending, Files checks the source again. If a line changed or disappeared,
confirm the old quote or choose its current line; if a file is gone, confirm
sending without a current quote or delete its comment. A read error blocks Send
while keeping the text. The dialog also blocks packets over the 16 KiB Mesh or
64 KiB Assistant message limit. After the server accepts a request, only the
submitted versions are removed and **Accepted: N comments → Agent (not read yet)**
appears; this means acceptance, not that the agent has read or answered. A failed
request keeps the comments. **Retry** resends the same packet, while edits made
during the request remain as new drafts.

## Review notes — pause the whole flow and comment on files (Docker mode)

Where a Feed note redirects **one running stage** with free-text, the
flow-wide review pause holds the **entire flow** and can deliver stored,
line-anchored review notes to a stage. This path requires the Docker file browser.

The dashboard no longer starts a flow-wide review pause by clicking a file line.
An existing review pause started through the flow API remains supported: it shows
a banner, holds new stages, and gracefully pauses active agent stages. Review
notes stored through that API remain distinct from the local file comments above.
They are labelled **Review note · sent with Continue** in the dashboard. The
**Review notes** modal can edit and delete those stored notes.

When a review pause and its notes already exist, click **Send notes** to open the
modal. It groups notes by file, lets you edit or delete them, and asks which
**target stage** should receive them. **Inject** renders the notes into that
stage's `feedback.md` (exactly once, crash-safe) and resumes the flow: the target
stage restarts with the notes in its context, and other paused stages continue
where they left off. **Cancel** discards the notes and resumes without them.

The pause/notes/resume cycle is durable: it survives an `afm` restart mid-review, a
resume interrupted by a crash finishes on the next start, and while a review round is
open the ordinary controls (approve/retry/continue/dialog-answer) return
`409 flow_paused` so nothing races the review.

## Auto-approving a stage's plan

Set `auto_approve: true` on a stage to skip the human approval checkpoint entirely —
useful for CI runs where some stages need review and others don't:

```yaml
stages:
  - id: lint
    agents: [planning, implementation]
    auto_approve: true    # no human ever needs to click Approve for this stage
  - id: deploy
    agents: [planning, implementation]
    depends_on: [lint]    # still requires a human Approve — auto_approve not set
```

The plan is approved the instant it's ready, whether or not a dashboard is attached
and regardless of `--require-approval` (which normally fails a headless run with no
dashboard). If the dashboard is open, the stage's plan is still shown, with an
"Auto-approved" badge in place of the Approve/Revise buttons.

## Pausing a stage before it starts

Set `auto_run: false` on a stage to hold it at `paused` the instant it becomes
eligible to start (once `depends_on` are satisfied), instead of running unattended —
useful for a checkpoint you want a human to explicitly kick off (e.g. a stage that
commits/deploys):

```yaml
stages:
  - id: build
    agents: [planning, implementation]
  - id: deploy
    agents: [planning, implementation]
    depends_on: [build]
    auto_run: false    # waits for a human to click Continue before it starts
```

The dashboard shows a Continue button instead of the stage running on its own. This
only gates the stage's very first activation — once it's been through a pause/Continue
cycle, later retries (e.g. after a `failed`) run normally without pausing again.

You can also pause any `running`/`planning`/`revising`/`retrying` stage mid-flight
with **Pause** in the stage header — the same action, just triggered manually. The agent
gets a graceful interrupt (SIGINT), and Continue resumes it exactly where
recovery-on-restart would (`--resume` for agents that support it). Script-only stages
(`script:`) can only be paused via `auto_run: false`, before they start.

An `awaiting_quota` stage can also be paused while its agent is parked; its
countdown then stops until you press Continue.

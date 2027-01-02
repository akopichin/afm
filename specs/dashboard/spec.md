# dashboard

## Requirements

### Requirement: DASH-R01 — Focus mode ends only on an explicit user action
The dashboard's stage focus mode MUST stay on until the user leaves it with the stage toolbar's
**Exit focus** button, the **F** key or the **Escape** key. A view change made by the dashboard itself
MUST NOT end it: a wait of any stage opening by itself, the resolution of the wait on screen, and a
stage failing, pausing, failing a lifecycle hook or waiting for a helper decision keep focus mode on
and show that stage view inside it, with **Feed** and **Exit focus** in the stage toolbar. After a
question is answered or a plan is approved, the next waiting item of the attention queue opens, or the
stage's Feed when the queue is empty, still in focus mode. While focus mode is on, the dashboard never
stays on Cost, Team or Board: a resolved wait that would return there opens the stage's Feed instead.
Focus mode is not kept across a page reload.

Evidence: `afm:pkg/web/dashboard/src/hooks/use-feed-focus/use-feed-focus.ts` `useFeedFocus`;
`afm:pkg/web/dashboard/src/app/App.tsx` `focusAvailable`; `afm:pkg/web/dashboard/src/app/App.feed-focus.test.tsx`.

#### Scenario: DASH-S01 — Answering a question keeps focus mode
- GIVEN focus mode is on and the Question view of stage S opened by itself while no other stage waits
- WHEN the user answers the question and S resumes running
- THEN the Feed of S is shown, focus mode is still on and the toolbar offers Exit focus

#### Scenario: DASH-S02 — Approving a plan keeps focus mode
- GIVEN focus mode is on and the Approval view of stage S is shown while no other stage waits
- WHEN the user approves the plan and S resumes running
- THEN the Feed of S is shown and focus mode is still on

#### Scenario: DASH-S03 — The next waiting item opens in focus mode
- GIVEN focus mode is on, the Question view of stage S is shown and stage T also waits for an answer
- WHEN the user answers the question of S
- THEN the Question view of T opens and focus mode is still on

#### Scenario: DASH-S04 — A wait opened over Cost returns to the Feed
- GIVEN the Question view of stage S opened by itself over Cost and the user turned focus mode on there
- WHEN the user answers the question and S resumes running
- THEN the Feed of S is shown instead of Cost and focus mode is still on

#### Scenario: DASH-S05 — Failed and Paused views open inside focus mode
- GIVEN focus mode is on in the Feed of a stage
- WHEN another stage fails or the user pauses the stage, and its Failed or Paused view opens by itself
- THEN that view is shown in focus mode with Feed and Exit focus in the toolbar, and Feed returns to the Feed in focus mode

#### Scenario: DASH-S06 — Exit focus, F and Escape end focus mode
- GIVEN focus mode is on in a stage view and no dialog, menu or drawer is open
- WHEN the user clicks Exit focus, presses Escape, or presses F
- THEN focus mode ends and the run header, the tab strip and the Stages rail are shown again

### Requirement: DASH-R02 — Focus mode is offered on every view of a stage
The stage toolbar MUST offer focus mode, and **F** MUST turn it on, on a stage's Feed and on each of its
views: Approval, Question, Paused, Failed, Hook failed, Helpers, and plan or dialog history. It MUST NOT
be offered for a helper's feed or in Team, Board and Cost, where **F** does not turn it on.

Evidence: `afm:pkg/web/dashboard/src/app/App.tsx` `focusAvailable`;
`afm:pkg/web/dashboard/src/components/workspace/WorkspaceHeader.tsx` `feedFocus`;
`afm:pkg/web/dashboard/src/app/App.feed-focus.test.tsx`.

#### Scenario: DASH-S07 — A Failed view offers focus mode and Cost does not
- GIVEN focus mode is off, the Failed view of a stage is shown, and then Cost is opened
- WHEN the user presses F on the Failed view and later presses F on Cost after leaving focus mode
- THEN the Failed view offers Focus on this view and F turns focus mode on there, while Cost offers no Focus button and F leaves focus mode off

### Requirement: DASH-R03 — The Stage failed banner opens the failed stage's Feed
The **Stage failed** banner of a stage with status `failed` MUST offer a **View in Feed** button, also
when the stage has no plan yet. The button MUST open the Feed of the stage that the Failed view shows,
including a stage the user moved to with the attention queue's **Previous item** or **Next item**, and
select that stage in the Stages rail. The Feed MUST stay open while the stage remains in the same
failure, and focus mode MUST stay as it was. On a narrow screen the button MUST stay inside the banner.
No other banner offers the button, including **Hook failed**.

Evidence: `afm:pkg/web/dashboard/src/components/workspace/AttentionBanner.tsx` `AttentionBanner`;
`afm:pkg/web/dashboard/src/app/App.tsx` `attentionBanner`; `afm:pkg/web/dashboard/src/app/App.view-in-feed.test.tsx`.

#### Scenario: DASH-S08 — View in Feed opens the Feed of a stage that failed before a plan
- GIVEN stage S failed before it wrote a plan and its Failed view is shown
- WHEN the user clicks View in Feed in the Stage failed banner
- THEN the Feed tab is active, the stage toolbar names S and the Feed shows the events of S

#### Scenario: DASH-S09 — View in Feed follows the attention queue
- GIVEN stages S and T failed and the Failed view of T is shown
- WHEN the user moves the attention queue to S and clicks View in Feed
- THEN the Feed of S is shown, not the Feed of T

#### Scenario: DASH-S10 — The Feed stays open while the stage remains failed
- GIVEN the user opened the Feed of the failed stage S with View in Feed
- WHEN the dashboard refreshes the run status and S is still in the same failure
- THEN the Feed of S stays open and the Failed view does not open again by itself

#### Scenario: DASH-S11 — View in Feed keeps focus mode
- GIVEN focus mode is on and the Failed view of stage S is shown
- WHEN the user clicks View in Feed
- THEN the Feed of S is shown, focus mode is still on and the toolbar offers Exit Feed focus

#### Scenario: DASH-S12 — View in Feed fits the banner on a narrow screen
- GIVEN the dashboard window is 390 px wide and the Failed view of a stage is shown
- WHEN the user looks at the Stage failed banner
- THEN the View in Feed button lies fully inside the banner and the page does not scroll horizontally

#### Scenario: DASH-S13 — The Hook failed banner offers no View in Feed
- GIVEN the script_before hook of stage S failed and its Hook failed view is shown
- WHEN the user looks at the Hook failed banner
- THEN the banner shows no View in Feed button

### Requirement: DASH-R04 — Approve sends the plan revision the user saw
When the server reports `capabilities.conditional_approval`, the plan panel of a stage in `awaiting_approval` MUST
read the plan with `GET /api/stages/{id}/approval` and approve with `POST /approval` carrying the `run_id` and
`expected_revision` of that same snapshot; without the capability it keeps the plan read and the `/approve` call.
On `approval_stale` the panel MUST read the plan again and say that the plan changed while the user was reviewing
it, and the next Approve MUST send the new revision. Another refusal MUST be shown as `Failed to approve: …` without
reloading the plan. While no plan is loaded (the read failed or is being repeated) Approve MUST stay disabled on both
routes, and the panel MUST offer **Reload plan**.

Evidence: `afm:pkg/web/dashboard/src/components/plan-panel/PlanPanel.tsx` `PlanPanel`;
`afm:pkg/web/dashboard/src/api/run-client.ts` `getApprovalSnapshot`, `approveStageExpected`;
`afm:pkg/web/dashboard/src/components/plan-panel/PlanPanel.test.tsx` (`reads the plan through /approval and approves the revision it showed`,
`approval_stale: shows the current plan with a notice and approves its revision on the next click`,
`another refusal is shown and does not reload the plan`, `Approve stays disabled when the plan fails to load, and Reload plan reads it again`).

#### Scenario: DASH-S14 — The plan changed in another place
- GIVEN the panel showed revision `rev1` and the plan was revised elsewhere to `rev2`
- WHEN the user clicks Approve
- THEN the server answers `approval_stale`, the panel shows the current plan with the change notice and does not approve until the user clicks again

### Requirement: DASH-R05 — The feed catches up at once after sleep or a hidden tab
When the tab becomes visible or the browser reports that the network is back, the dashboard MUST read the event
history at once and add the missed events to the feed. The server sends a heartbeat every 30 s, so a connection that
brought no message for more than 45 s is dead: the dashboard MUST open a new one without waiting for the old one to
close, both when the tab returns and, within a few seconds, in a tab that stays visible. A connection that brought a
message in the last 45 s MUST be kept. Late messages and the close of a replaced connection MUST change nothing. An
agent action and a script line have an id that is the same in the live event and in the history and unique in the stage:
the place of the action in the log of its phase, or a random id of the script line. Every event that the history
returns (the last 10 000) MUST be shown once, whether it came live, from the history or both, in any order; repeated
identical actions are separate rows. A row MUST keep its identity when a live event is replaced by its history copy or
the history is read again, and rows already shown MUST keep their order: only the missed rows are inserted, among the
rows of their own stage in the order of its log. So an opened series of tool calls stays open. A history that holds
nothing new MUST leave the feed as it is. Notices without an id are matched by content, one to one. When afm has already
exited the history cannot be read and the loaded feed MUST stay on the screen.

Evidence: `afm:pkg/web/dashboard/src/hooks/use-event-feed/use-event-feed.ts` `useEventFeed`;
`afm:pkg/web/dashboard/src/hooks/use-event-feed/event-buffer.ts` `EventBuffer.merge`;
`afm:pkg/web/dashboard/src/hooks/use-event-feed/use-event-feed.wake.test.ts`;
`afm:pkg/web/dashboard/src/hooks/use-event-feed/event-buffer.test.ts`;
`afm:pkg/web/dashboard/src/components/feed-workspace/feed-live-keys.test.ts`;
`afm:cmd/afm/run_live_history_test.go` `TestLiveAndHistory_GiveTheSameAgentActions`.

#### Scenario: DASH-S15 — Missed events appear when the tab is shown again
- GIVEN a hidden tab whose connection went silent while the run published events
- WHEN the user returns to the tab
- THEN the missed events are in the feed at once, each of them once

#### Scenario: DASH-S16 — Missed events appear when the network is back
- GIVEN a tab that missed events while the network was down
- WHEN the browser reports that the network is back
- THEN the dashboard reads the event history at once and shows the missed events

#### Scenario: DASH-S17 — A dead connection is replaced in a visible tab
- GIVEN a visible tab whose connection brought no message, not even a heartbeat, for more than 45 s and did not close
- WHEN the dashboard makes its next check of the connection
- THEN it opens a new connection without waiting for the old one to close and the missed events appear in the feed

#### Scenario: DASH-S18 — An ordinary tab switch keeps the connection
- GIVEN a connection that brought a message in the last 45 s
- WHEN the user switches to another tab and back
- THEN the same connection stays open and no new one is opened

#### Scenario: DASH-S19 — A replaced connection has no effect
- GIVEN a dead connection that was replaced by a new one
- WHEN the old connection delivers a late message or reports its close
- THEN the feed, the connection state and the new connection do not change

#### Scenario: DASH-S20 — A history with nothing new keeps the feed as it is
- GIVEN a feed that already shows every event of the history
- WHEN the dashboard reads the history again
- THEN no row is added, removed or moved

#### Scenario: DASH-S27 — A repeated action is not lost
- GIVEN an agent runs the same command several times, some of them before the history request was sent or while the
  connection is dead
- WHEN the user returns to the tab
- THEN the feed of the stage shows the command as many times as it was run

#### Scenario: DASH-S28 — Shown rows stay where they are
- GIVEN a feed with a note between two series of tool calls, the second one opened
- WHEN the dashboard reads a history that puts the note elsewhere and has one more action
- THEN the action is added at the end, the other rows keep their order and the second series stays open

#### Scenario: DASH-S21 — Returning to the tab after afm has exited keeps the feed
- GIVEN a tab with a loaded feed whose afm process has exited
- WHEN the user switches to another tab and back
- THEN the loaded feed stays on the screen

### Requirement: DASH-R06 — An agent action has the same text live and in the history
The event history MUST give an agent action the same text as the live event: a command or another tool's detail is
limited by `executor.truncate_output` and is complete when it is 0, the default; the agent's own text and file names
are never cut. Otherwise the text of a row would depend on how the tab received it.

Evidence: `afm:pkg/server/events_handler.go` `reconstructAgentActions`; `afm:cmd/afm/run.go` `executeFlow`;
`afm:pkg/server/events_handler_test.go` `TestReconstructAgentActions_LimitsTheTextLikeTheLiveEvent`;
`afm:cmd/afm/run_live_history_test.go` `TestLiveAndHistory_GiveTheSameAgentActions`.

#### Scenario: DASH-S22 — A long command is shown once after the history is read again
- GIVEN the feed received a command longer than 200 characters live and `executor.truncate_output` is not set
- WHEN the dashboard reads the history again
- THEN the command is in the feed once, with its complete text

#### Scenario: DASH-S23 — The configured limit applies to the history
- GIVEN `executor.truncate_output` is 50
- WHEN a client reads the event history of a stage that ran a command of 300 characters
- THEN the text of the command is cut at the same 50 characters as in the live event

### Requirement: DASH-R07 — afm stops 5 seconds after the result even with an open tab
After a result that is not a failure and has no further `repeat` cycle, `afm run` in dashboard mode MUST keep the
dashboard up for 5 s, whether or not a tab is open, and then begin to stop. The terminal line says that afm holds 5 s
and then stops. During these 5 s an open tab MUST show the final state of every stage. Ctrl+C MUST end the hold at
once. The work that afm waits for while it stops, core mode and the pause between `repeat` cycles are not affected.

Evidence: `afm:cmd/afm/run.go` `holdAfterResult`; `afm:cmd/afm/run_dashboard_drain_test.go`
`TestHoldAfterResult_DashboardHoldsTheSameTimeWithAnOpenTab`, `TestHoldAfterResult_InterruptEndsTheDashboardHold`.

#### Scenario: DASH-S24 — An open tab does not prolong the run
- GIVEN a run in dashboard mode with a dashboard tab connected and no work left to wait for
- WHEN the run reaches its result
- THEN the terminal says that afm holds 5 s and then stops, and the process exits with code 0 about 5 s later

#### Scenario: DASH-S25 — The open tab shows the final state
- GIVEN a tab connected to a run whose last stage is running
- WHEN the run reaches its result and afm exits
- THEN the tab shows every stage as done and the feed stays on the screen

#### Scenario: DASH-S26 — Ctrl+C ends the hold at once
- GIVEN afm holds the dashboard after the result of a flow without `repeat`
- WHEN the user presses Ctrl+C
- THEN the hold ends at once and afm exits with code 0

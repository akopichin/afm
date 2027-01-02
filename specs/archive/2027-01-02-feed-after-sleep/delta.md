# The feed catches up after sleep and afm stops 5 seconds after the result

## ADDED

### Requirement: dashboard/DASH-R05 — The feed catches up at once after sleep or a hidden tab
When the tab becomes visible or the browser reports that the network is back, the dashboard MUST read the event
history at once and add the missed events to the feed. The server sends a heartbeat every 30 s, so a connection that
brought no message for more than 45 s is dead: the dashboard MUST open a new one without waiting for the old one to
close, both when the tab returns and, within a few seconds, in a tab that stays visible. A connection that brought a
message in the last 45 s MUST be kept. Late messages and the close of a replaced connection MUST change nothing. Every
event MUST be shown, and once, except at one boundary: identical actions are matched in order with the history, so a
repeated action is not lost, and a history that holds nothing new MUST leave the feed and its order as they are. An
action has no event number. Whatever arrived before the history request was sent, and whatever was missed during sleep,
MUST be shown exactly once. Of the actions that come in while the history is being read, those that repeat the end of
the history are ambiguous: that identical sequence may be shown twice or may be missing until the next read; the rest
of them are newer and MUST be added. Two more limits are accepted. The copy of an action that reaches the tab over the
connection more than 80 ms after the history response may be shown twice. A repeated action missed during sleep may stay
out of the feed of an open stage until the stage is opened again, when other stages have pushed the old rows of that
stage out of the 10 000 events window of the feed. When afm has already exited the history cannot be read and the loaded feed MUST
stay on the screen.

Evidence: `afm:pkg/web/dashboard/src/hooks/use-event-feed/use-event-feed.ts` `useEventFeed`;
`afm:pkg/web/dashboard/src/hooks/use-event-feed/event-buffer.ts` `EventBuffer.merge`;
`afm:pkg/web/dashboard/src/hooks/use-event-feed/use-event-feed.wake.test.ts`;
`afm:pkg/web/dashboard/src/hooks/use-event-feed/event-buffer.test.ts`.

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
- THEN the feed of the stage shows the command as many times as it was run; only a sequence that repeats the end of
  the history and arrived while the history was being read may be shown twice or be missing until the next read

#### Scenario: DASH-S21 — Returning to the tab after afm has exited keeps the feed
- GIVEN a tab with a loaded feed whose afm process has exited
- WHEN the user switches to another tab and back
- THEN the loaded feed stays on the screen

### Requirement: dashboard/DASH-R06 — An agent action has the same text live and in the history
The event history MUST give an agent action the same text as the live event: a command or another tool's detail is
limited by `executor.truncate_output` and is complete when it is 0, the default; the agent's own text and file names
are never cut. Otherwise the dashboard would take the two copies for different events and show the action twice.

Evidence: `afm:pkg/server/events_handler.go` `reconstructAgentActions`; `afm:cmd/afm/run.go` `executeFlow`;
`afm:pkg/server/events_handler_test.go` `TestReconstructAgentActions_LimitsTheTextLikeTheLiveEvent`;
`afm:cmd/afm/run_live_history_test.go` `TestLiveAndHistory_GiveAgentActionsTheSameText`.

#### Scenario: DASH-S22 — A long command is shown once after the history is read again
- GIVEN the feed received a command longer than 200 characters live and `executor.truncate_output` is not set
- WHEN the dashboard reads the history again
- THEN the command is in the feed once, with its complete text

#### Scenario: DASH-S23 — The configured limit applies to the history
- GIVEN `executor.truncate_output` is 50
- WHEN a client reads the event history of a stage that ran a command of 300 characters
- THEN the text of the command is cut at the same 50 characters as in the live event

### Requirement: dashboard/DASH-R07 — afm stops 5 seconds after the result even with an open tab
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

## MODIFIED

## REMOVED

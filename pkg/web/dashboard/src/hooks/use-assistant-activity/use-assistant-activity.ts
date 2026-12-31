import { useEffect, useMemo, useRef, useState } from 'react'
import type { AssistantActivityEntry } from '../../types/assistant-activity'
import { useRunEpoch } from '../use-run-epoch'
import { initialData, startActivityRunner, type ActivityControls, type ActivityData, type ActivityStatus } from './activity-runner'
import { projectActivity, type ActivityRow } from './activity-projection'
import { MAX_ACTIVITY_ENTRIES, mergeActivity, type OrderMemory } from './activity-window'

export { MAX_ACTIVITY_ENTRIES, mergeActivity }
export type { ActivityStatus }

// The open socket may drop messages: completeness comes from this poll.
const POLL_INTERVAL_MS = 3000

export type AssistantActivity = {
  // Always ends at the live end.
  entries: AssistantActivityEntry[]
  rows: ActivityRow[]
  status: ActivityStatus
  // Shown rows are kept; only live ones if the first load failed (then `status` is 'error' too).
  refreshFailing: boolean
  hasOlder: boolean
  loadingOlder: boolean
  // The panel is full, Load older has nothing to add.
  olderCapped: boolean
  loadOlder: () => void
  // For a finished task whose last read failed: polling no longer retries it.
  retry: () => void
}

// State is keyed by (runEpoch, taskId). terminal: one last catch-up, then polling stops.
// running and currentTurn decide whether a tool without an outcome is still in progress.
export function useAssistantActivity(
  taskId: string | null,
  runId: string,
  live: AssistantActivityEntry[],
  connected: boolean,
  terminal: boolean,
  running = false,
  currentTurn?: number,
): AssistantActivity {
  const runEpoch = useRunEpoch(runId)
  const key = taskId === null ? '' : `${runEpoch}:${taskId}`
  const [data, setData] = useState<ActivityData>(() => initialData(key))
  const controls = useRef<ActivityControls | null>(null)
  // Order knowledge survives switching helpers.
  const orderMemory = useRef(new Map<string, OrderMemory>())
  // The ring is read at request or trim time, not at start.
  const liveRef = useRef(live)
  useEffect(() => {
    liveRef.current = live
  }, [live])

  useEffect(() => {
    if (taskId === null) {
      controls.current = null
      return
    }
    const ofTask = () => liveRef.current.filter((e) => e.taskId === taskId).map((e) => e.eventId)
    const remembered = orderMemory.current
    const runner = startActivityRunner(taskId, key, setData, ofTask, remembered.get(key))
    controls.current = runner.controls
    return () => {
      remembered.set(key, runner.stop())
      controls.current = null
    }
  }, [taskId, key])

  useEffect(() => {
    if (taskId === null || terminal) return
    const timer = setInterval(() => controls.current?.poll(), POLL_INTERVAL_MS)
    return () => clearInterval(timer)
  }, [taskId, key, terminal])

  const previousConnected = useRef(connected)
  const previousTerminal = useRef(terminal)
  useEffect(() => {
    const reconnected = connected && !previousConnected.current
    const justFinished = terminal && !previousTerminal.current
    previousConnected.current = connected
    previousTerminal.current = terminal
    if (reconnected || justFinished) controls.current?.sync()
  }, [connected, terminal])

  const current = data.key === key ? data : initialData(key)
  const { rows, hasOlder, unplaced, seen } = current.window
  const entries = useMemo(
    () => (taskId === null ? rows : mergeActivity(rows, live.filter((e) => e.taskId === taskId), { atStart: !hasOlder, unplaced, seen })),
    [taskId, rows, hasOlder, unplaced, seen, live],
  )

  const projected = useMemo(() => projectActivity(entries, running, currentTurn), [entries, running, currentTurn])

  return {
    entries,
    rows: projected,
    status: current.status,
    refreshFailing: current.refreshFailing || (current.status === 'error' && entries.length > 0),
    hasOlder,
    loadingOlder: current.loadingOlder,
    olderCapped: hasOlder && rows.length >= MAX_ACTIVITY_ENTRIES,
    loadOlder: () => controls.current?.loadOlder(),
    retry: () => controls.current?.sync(),
  }
}

import { useCallback, useMemo, useRef, useState } from 'react'
import type { MeshThread, MeshThreadSummaries } from '../../api/mesh-client'

// localStorage: runId -> { threadId: last seen agent-to-user seq }, survives a reload.
export const RUN_CONVERSATIONS_SEEN_KEY = 'afm.runConversationsSeen'

type SeenSeqs = Record<string, number>

function readStore(): Record<string, SeenSeqs> {
  try {
    const stored: unknown = JSON.parse(localStorage.getItem(RUN_CONVERSATIONS_SEEN_KEY) ?? '{}')
    return typeof stored === 'object' && stored !== null ? (stored as Record<string, SeenSeqs>) : {}
  } catch {
    return {}
  }
}

// Absent or corrupt entries count as 0 (unseen).
function loadSeen(runId: string): SeenSeqs {
  const stored = readStore()[runId]
  if (typeof stored !== 'object' || stored === null) return {}
  return Object.fromEntries(Object.entries(stored).filter(([, seq]) => typeof seq === 'number' && seq > 0))
}

// Merge into what is stored now: another tab may have written other threads or a higher cursor.
function saveSeen(runId: string, threadId: string, seq: number): void {
  try {
    const store = readStore()
    const stored = store[runId]
    const runSeen = typeof stored === 'object' && stored !== null ? stored : {}
    const storedSeq = runSeen[threadId]
    const kept = typeof storedSeq === 'number' ? storedSeq : 0
    localStorage.setItem(RUN_CONVERSATIONS_SEEN_KEY, JSON.stringify({ ...store, [runId]: { ...runSeen, [threadId]: Math.max(kept, seq) } }))
  } catch {
    // Storage disabled or full: the cursor lives only for this page.
  }
}

export type RunConversationsSeen = {
  unreadThreadIds: ReadonlySet<string>
  seenSeqs: Readonly<SeenSeqs>
  markSeen: (threadId: string, seq: number) => void
}

export function useRunConversationsSeen(runId: string, threads: MeshThread[], summaries: MeshThreadSummaries): RunConversationsSeen {
  const [state, setState] = useState(() => ({ runId, seen: loadSeen(runId) }))
  const current = state.runId === runId ? state : { runId, seen: loadSeen(runId) }
  if (current !== state) setState(current)
  const seenRef = useRef(current.seen)
  seenRef.current = current.seen

  const markSeen = useCallback((threadId: string, seq: number): void => {
    if (seq <= (seenRef.current[threadId] ?? 0)) return
    const seen = { ...seenRef.current, [threadId]: seq }
    seenRef.current = seen
    setState({ runId, seen })
    saveSeen(runId, threadId, seq)
  }, [runId])

  const unreadThreadIds = useMemo(
    () => new Set(threads.filter((t) => (summaries[t.id]?.last_agent_to_user_message_seq ?? 0) > (current.seen[t.id] ?? 0)).map((t) => t.id)),
    [threads, summaries, current.seen],
  )
  return { unreadThreadIds, seenSeqs: current.seen, markSeen }
}

import { useEffect, useState } from 'react'
import { getStageMessages, type MeshMessage, type MeshThread } from '../../api/mesh-client'
import { readPagesFrom, startSerialPoll } from '../../lib/serial-poll'

const POLL_INTERVAL_MS = 3000
const PAGE_LIMIT = 100
// Only the newest stay; Team still shows everything.
export const MAX_STAGE_MESSAGES = 2000
// The most recently changed stay.
export const MAX_STAGE_THREADS = 500

export type StageConversation = {
  messages: MeshMessage[]
  // The server resends a thread only when opened or closed.
  threads: Record<string, MeshThread>
  // Cumulative: keeps growing at the cap.
  arrived: number
}

type Loaded = StageConversation & { stageId: string | null }

const EMPTY: Loaded = { stageId: null, messages: [], threads: {}, arrived: 0 }

// Forward from the last seq; serial polls keep the cursor exact. null: no requests.
export function useStageConversation(stageId: string | null): StageConversation {
  const [loaded, setLoaded] = useState<Loaded>(EMPTY)
  // Сбрасываем в рендере: иначе при возврате мелькнуло бы старое, а курсор нового опроса уже с 0.
  const [subscribed, setSubscribed] = useState(stageId)
  if (subscribed !== stageId) {
    setSubscribed(stageId)
    setLoaded(EMPTY)
  }

  useEffect(() => {
    if (stageId === null) return
    let cursor = 0
    const poll = startSerialPoll(async (isStopped) => {
      const read = await readPagesFrom(cursor, async (c) => {
        const page = await getStageMessages(stageId, c, PAGE_LIMIT)
        return { ...page, next: page.next_cursor, hasMore: page.has_more }
      })
      if (isStopped()) return
      cursor = read.cursor
      const messages: MeshMessage[] = read.pages.flatMap((p) => p.messages)
      const threads: MeshThread[] = read.pages.flatMap((p) => p.threads)
      setLoaded((prev) => {
        const firstRead = prev.stageId !== stageId
        const base = firstRead ? { ...EMPTY, stageId } : prev
        const known = new Set(base.messages.map((m) => m.id))
        const added: MeshMessage[] = []
        for (const m of messages) {
          if (known.has(m.id)) continue
          known.add(m.id)
          added.push(m)
        }
        const changedThreads = threads.filter((t) => !sameThread(base.threads[t.id], t))
        if (added.length === 0 && changedThreads.length === 0 && base === prev) return prev
        const kept = added.length === 0 ? base.messages : [...base.messages, ...added].slice(-MAX_STAGE_MESSAGES)
        const arrived = firstRead ? 0 : base.arrived + added.length
        return { stageId, messages: kept, threads: mergeThreads(base.threads, changedThreads), arrived }
      })
    }, POLL_INTERVAL_MS)
    return poll.stop
  }, [stageId])

  // A response for the previous stage is never shown.
  return loaded.stageId === stageId ? loaded : EMPTY
}

// Record insertion order is change order.
function mergeThreads(known: Record<string, MeshThread>, changed: MeshThread[]): Record<string, MeshThread> {
  const merged = { ...known }
  for (const t of changed) {
    delete merged[t.id]
    merged[t.id] = t
  }
  const entries = Object.entries(merged)
  return entries.length <= MAX_STAGE_THREADS ? merged : Object.fromEntries(entries.slice(-MAX_STAGE_THREADS))
}

function sameThread(a: MeshThread | undefined, b: MeshThread): boolean {
  return a !== undefined && JSON.stringify(a) === JSON.stringify(b)
}

import { useEffect, useRef, useState } from 'react'
import { getMeshThread, type MeshMessage } from '../../api/mesh-client'
import { startSerialPoll } from '../../lib/serial-poll'

const POLL_INTERVAL_MS = 3000

// Explicit, so "the page came back full" is a reliable signal.
const PAGE_LIMIT = 50

// A thread can exceed one page (agentcomm.MaxThreadMessages = 200).
async function loadAllMessages(threadId: string): Promise<MeshMessage[]> {
  const all: MeshMessage[] = []
  let cursor = 0
  for (;;) {
    const page = await getMeshThread(threadId, cursor, PAGE_LIMIT)
    all.push(...page.messages)
    if (page.messages.length < PAGE_LIMIT || page.next_cursor <= cursor) break
    cursor = page.next_cursor
  }
  return all
}

// Re-reads the whole thread each tick (short, budget-capped). null: not opened yet, no calls.
export function useMeshThread(threadId: string | null): MeshMessage[] {
  const [messages, setMessages] = useState<MeshMessage[]>([])
  const seenThreadId = useRef<string | null>(null)

  useEffect(() => {
    if (threadId === null) {
      setMessages([])
      return
    }
    if (seenThreadId.current !== threadId) {
      seenThreadId.current = threadId
      setMessages([])
    }
    // Serial: a slow read never overwrites a newer one.
    const poll = startSerialPoll(
      (isStopped) =>
        loadAllMessages(threadId).then(
          (all) => {
            if (!isStopped()) setMessages(all)
          },
          () => {
            /* Transient: keep what we had. */
          },
        ),
      POLL_INTERVAL_MS,
    )
    return poll.stop
  }, [threadId])

  return messages
}

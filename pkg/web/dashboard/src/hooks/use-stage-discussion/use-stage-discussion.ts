import { useEffect, useState } from 'react'
import { listStageDiscussion, type DiscussionMessageWire } from '../../api/run-client'
import { readPagesFrom, startSerialPoll } from '../../lib/serial-poll'

const POLL_INTERVAL_MS = 3000

// Mirrors the server's DiscussionMessageView (pkg/server/discussion.go).
export type DiscussionMessage = {
  id: string
  authorKind: string // 'human' | 'main_agent' | 'assistant' | 'afm'
  authorId?: string
  role?: string
  round: number
  parentMessageId?: string
  evidence?: string[]
  body: string
  // Mesh participants the human also addressed.
  mentions?: string[]
  // A human post of a finished stage that nobody replied to.
  unanswered?: boolean
  // A turn result afm posted as the agent's reply.
  autoResult?: boolean
  createdAt: string
  // Order shared with mesh messages; undefined when the server has none.
  seq?: number
}

function toMessage(w: DiscussionMessageWire): DiscussionMessage {
  return {
    id: w.id,
    authorKind: w.author_kind,
    authorId: w.author_id,
    role: w.role,
    round: w.round,
    parentMessageId: w.parent_message_id,
    evidence: w.evidence,
    body: w.body ?? '',
    mentions: w.mentions,
    unanswered: w.unanswered,
    autoResult: w.auto_result,
    createdAt: w.created_at,
    seq: w.seq,
  }
}

// Rows already read keep their fetched flag; a later non-human reply answers them.
export function withAnswersApplied(messages: DiscussionMessage[]): DiscussionMessage[] {
  const answered = new Set(messages.filter((m) => m.authorKind !== 'human' && m.parentMessageId).map((m) => m.parentMessageId))
  return messages.map((m) => (m.unanswered === true && answered.has(m.id) ? { ...m, unanswered: false } : m))
}

// Keeps answered ids and positions, so a page touches only the rows its replies answer.
type History = { messages: DiscussionMessage[]; answered: ReadonlySet<string>; positions: ReadonlyMap<string, number> }

export function emptyHistory(): History {
  return { messages: [], answered: new Set(), positions: new Map() }
}

// Same result as withAnswersApplied on the concat; unchanged rows keep identity.
export function appendPage(history: History, added: DiscussionMessage[]): History {
  const answered = new Set(history.answered)
  const newlyAnswered: string[] = []
  for (const m of added) {
    const parent = m.parentMessageId
    if (m.authorKind !== 'human' && parent && !answered.has(parent)) {
      answered.add(parent)
      newlyAnswered.push(parent)
    }
  }
  const markAnswered = (m: DiscussionMessage) => (m.unanswered === true && answered.has(m.id) ? { ...m, unanswered: false } : m)
  const messages = history.messages.slice()
  for (const parent of newlyAnswered) {
    const position = history.positions.get(parent)
    const row = position === undefined ? undefined : messages[position]
    if (position !== undefined && row) messages[position] = markAnswered(row)
  }
  const positions = new Map(history.positions)
  for (const m of added) {
    positions.set(m.id, messages.length)
    messages.push(markAnswered(m))
  }
  return { messages, answered, positions }
}

type Loaded = { stageId: string | null; history: History }
const EMPTY: Loaded = { stageId: null, history: emptyHistory() }

// finished: read again from the start, since not-yet-answered posts become never answered. null: no requests.
export function useStageDiscussion(stageId: string | null, finished: boolean): DiscussionMessage[] {
  const [loaded, setLoaded] = useState<Loaded>(EMPTY)

  useEffect(() => {
    if (stageId === null) return
    let cursor = 0
    let fresh = true // The first read replaces what an earlier one left.
    const poll = startSerialPoll(async (isStopped) => {
      // A failed page rejects: the next tick reads from the same cursor.
      const read = await readPagesFrom(cursor, async (c) => {
        const page = await listStageDiscussion(stageId, c)
        return { ...page, next: page.nextCursor }
      })
      if (isStopped()) return
      cursor = read.cursor
      const added = read.pages.flatMap((p) => p.messages.map(toMessage))
      const replace = fresh
      fresh = false
      if (added.length === 0 && !replace) return
      setLoaded((prev) => {
        const base = replace || prev.stageId !== stageId ? emptyHistory() : prev.history
        return { stageId, history: appendPage(base, added) }
      })
    }, POLL_INTERVAL_MS)
    return poll.stop
  }, [stageId, finished])

  // A response for the previous stage is never shown.
  return loaded.stageId === stageId ? loaded.history.messages : EMPTY.history.messages
}

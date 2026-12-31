// A post mirrored into the mesh keeps the SAME id and shows once; log-only posts (older journals, helper results,
// afm bookkeeping) become read-only bubbles. The log also carries the "Not answered" marks.

import type { MeshMessage } from '../../api/mesh-client'
import type { DiscussionMessage } from '../../hooks/use-stage-discussion'

export type LegacyPostMeta = { role?: string; evidence?: string[] }

export type StageFeedConversation = {
  messages: MeshMessage[]
  unanswered: ReadonlySet<string>
  legacy: ReadonlyMap<string, LegacyPostMeta>
}

function logSender(m: DiscussionMessage, stageId: string): string {
  if (m.authorId !== undefined && m.authorId !== '') return m.authorId
  switch (m.authorKind) {
    case 'human':
      return 'user'
    case 'main_agent':
      return `stage:${stageId}`
    default:
      return m.authorKind
  }
}

// Its thread is no mesh thread (no Reply). An answer to a human post is addressed to the human,
// so "Author's work" still shows it.
function fromLog(m: DiscussionMessage, stageId: string, humanPosts: ReadonlySet<string>): MeshMessage {
  const parent = m.parentMessageId !== undefined && m.parentMessageId !== '' ? m.parentMessageId : undefined
  const recipients = m.authorKind === 'human' ? [`stage:${stageId}`, ...(m.mentions ?? [])] : parent !== undefined && humanPosts.has(parent) ? ['user'] : []
  return {
    id: m.id,
    thread_id: `discussion:${stageId}`,
    sender_id: logSender(m, stageId),
    recipient_ids: recipients,
    kind: 'message',
    in_reply_to: parent,
    body: m.body,
    auto_result: m.autoResult === true ? true : undefined,
    seq: m.seq ?? 0,
    created_at: m.createdAt,
  }
}

// Journal seq is the run's durable order; time is only a fallback.
function before(a: MeshMessage, b: MeshMessage): boolean {
  if (a.seq > 0 && b.seq > 0) return a.seq < b.seq
  return Date.parse(a.created_at) < Date.parse(b.created_at)
}

// Stable; on a tie the mesh one goes first.
function mergeInOrder(meshMessages: MeshMessage[], logOnly: MeshMessage[]): MeshMessage[] {
  const out: MeshMessage[] = []
  let j = 0
  for (const m of meshMessages) {
    while (j < logOnly.length && before(logOnly[j] as MeshMessage, m)) out.push(logOnly[j++] as MeshMessage)
    out.push(m)
  }
  return out.concat(logOnly.slice(j))
}

export function withStageDiscussion(messages: MeshMessage[], log: DiscussionMessage[], stageId: string): StageFeedConversation {
  if (log.length === 0) return { messages, unanswered: NO_IDS, legacy: NO_META }
  const inMesh = new Set(messages.map((m) => m.id))
  const humanPosts = new Set([...log.filter((m) => m.authorKind === 'human').map((m) => m.id), ...messages.filter((m) => m.sender_id === 'user').map((m) => m.id)])
  const legacyPosts = log.filter((m) => !inMesh.has(m.id))
  const logOnly = legacyPosts.map((m) => fromLog(m, stageId, humanPosts))
  const merged = logOnly.length === 0 ? messages : mergeInOrder(messages, logOnly)
  const answered = new Set(merged.filter((m) => m.sender_id !== 'user' && m.in_reply_to !== undefined).map((m) => m.in_reply_to))
  const unanswered = new Set(log.filter((m) => m.unanswered === true && !answered.has(m.id)).map((m) => m.id))
  const legacy = new Map<string, LegacyPostMeta>()
  for (const m of legacyPosts) {
    const evidence = m.evidence !== undefined && m.evidence.length > 0 ? m.evidence : undefined
    const role = m.role !== undefined && m.role !== '' ? m.role : undefined
    if (role !== undefined || evidence !== undefined) legacy.set(m.id, { role, evidence })
  }
  return { messages: merged, unanswered, legacy }
}

const NO_IDS: ReadonlySet<string> = new Set()
const NO_META: ReadonlyMap<string, LegacyPostMeta> = new Map()

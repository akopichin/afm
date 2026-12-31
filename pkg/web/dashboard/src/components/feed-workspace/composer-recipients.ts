// Pure functions; FeedComposer only renders what they decide.

import type { MeshParticipant } from '../../api/mesh-client'
import { mentionHandles } from '../../lib/mesh-roster'
import { removeMention } from '../assistants/mention-match'

// Where a chip came from first.
export type RecipientSource = 'reply' | 'picked' | 'typed' | 'default'

export type ComposerRecipient = {
  // `@handle` for a typed name nobody in the run has.
  key: string
  handle: string
  participantId: string | null
  source: RecipientSource
  // typedTokens: every `@token` naming them, so one × un-addresses them all.
  picked: boolean
  typedTokens: string[]
  // Send stays off while any recipient has one.
  problem: string | null
  note: string | null
}

// Recorded in the stage conversation and reaches others named; the finished agent never reads it.
export const FINISHED_STAGE_NOTE = 'finished — post recorded, not read'

export type ComposerRecipients = {
  recipients: ComposerRecipient[]
  // Why the stage agent cannot be the default.
  defaultProblem: string | null
}

type StageStatusLike = { id: string; status: string }

// `@` at the start or after whitespace, so an e-mail is no mention; trailing punctuation dropped.
export function typedMentionHandles(draft: string): string[] {
  const out: string[] = []
  for (const m of draft.matchAll(/(^|\s)@([^\s@]+)/g)) {
    const handle = (m[2] ?? '').replace(/[.,;:!?)]+$/, '')
    if (handle !== '') out.push(handle)
  }
  return out
}

const HELPER_WAIT_STATUSES: ReadonlySet<string> = new Set(['awaiting_assistants', 'awaiting_pre_completion'])

// A stage agent waiting for helpers would read the message only after a Revise restarts it.
export function recipientProblem(p: MeshParticipant, handle: string, stages: StageStatusLike[]): string | null {
  if (p.kind === 'user') return `@${handle} is you — you can't write to yourself`
  if (!p.reachable) return `@${handle} can't receive messages: ${p.unreachable_reason !== undefined && p.unreachable_reason !== '' ? p.unreachable_reason : 'unavailable'}`
  if (p.kind === 'stage_agent' && HELPER_WAIT_STATUSES.has(stages.find((s) => s.id === p.stage_id)?.status ?? '')) {
    return `@${handle} has finished its turn and waits for its helpers — it reads a note only through Restart with note`
  }
  return null
}

// An alias shared by several people is an error, never a silent pick.
export function resolveTyped(handle: string, participants: MeshParticipant[], handles: Map<string, string>): MeshParticipant | 'ambiguous' | null {
  const h = handle.toLowerCase()
  const byHandle = participants.find((p) => (handles.get(p.id) ?? p.id).toLowerCase() === h || p.id.toLowerCase() === h)
  if (byHandle !== undefined) return byHandle
  const byAlias = participants.filter((p) => (p.alias ?? '').toLowerCase() === h)
  if (byAlias.length > 1) return 'ambiguous'
  return byAlias[0] ?? null
}

export type ComposerRecipientsInput = {
  participants: MeshParticipant[]
  stages: StageStatusLike[]
  // Its agent is the default recipient.
  stageId: string
  picked: string[]
  draft: string
  // For a reply to the stage agent's thought: `stage:<id>` with replyMembers null.
  replyTo?: string | null
  // A conversation never gains members. null — not a reply.
  replyMembers?: string[] | null
}

// An explicit recipient with a problem stays listed: never dropped or replaced.
export function composerRecipients({ participants, stages, stageId, picked, draft, replyTo = null, replyMembers = null }: ComposerRecipientsInput): ComposerRecipients {
  const handles = mentionHandles(participants)
  const handleOf = (p: MeshParticipant): string => handles.get(p.id) ?? p.id
  const recipients: ComposerRecipient[] = []
  const byKey = new Map<string, ComposerRecipient>()
  const add = (key: string, from: RecipientSource, found: () => Pick<ComposerRecipient, 'handle' | 'participantId' | 'problem' | 'note'>, token?: string): void => {
    let r = byKey.get(key)
    if (r === undefined) {
      r = { key, ...found(), source: from, picked: false, typedTokens: [] }
      byKey.set(key, r)
      recipients.push(r)
    }
    if (from === 'picked') r.picked = true
    if (token !== undefined) r.typedTokens.push(token)
  }
  // A finished stage agent can still be named in a new message (a post in the stage conversation), not in a reply.
  const finishedHere = (p: MeshParticipant): boolean =>
    replyMembers === null && p.id === `stage:${stageId}` && ['done', 'failed'].includes(stages.find((s) => s.id === stageId)?.status ?? '')
  const outsideReply = (p: MeshParticipant): string | null =>
    replyMembers !== null && !replyMembers.includes(p.id) ? `@${handleOf(p)} is not in this conversation — a reply goes only to its members` : null
  const known = (p: MeshParticipant) => () =>
    finishedHere(p)
      ? { handle: handleOf(p), participantId: p.id, problem: null, note: FINISHED_STAGE_NOTE }
      : { handle: handleOf(p), participantId: p.id, problem: recipientProblem(p, handleOf(p), stages) ?? outsideReply(p), note: null }
  // Departed from the roster: still a chip, so Send cannot quietly go elsewhere.
  const departed = (id: string) => () => ({ handle: id, participantId: null, problem: `@${id} is no longer available in this run`, note: null })
  const byId = (id: string, from: RecipientSource): void => {
    const p = participants.find((x) => x.id === id)
    add(id, from, p !== undefined ? known(p) : departed(id))
  }

  if (replyTo !== null && replyTo !== 'user') byId(replyTo, 'reply')
  for (const id of picked) byId(id, 'picked')
  for (const handle of typedMentionHandles(draft)) {
    const p = resolveTyped(handle, participants, handles)
    if (p === 'ambiguous') {
      add(`@${handle.toLowerCase()}`, 'typed', () => ({ handle, participantId: null, problem: `@${handle} matches several people — pick one from the list`, note: null }), handle)
    } else if (p === null) {
      add(`@${handle.toLowerCase()}`, 'typed', () => ({ handle, participantId: null, problem: `No one is called @${handle} in this run`, note: null }), handle)
    } else {
      add(p.id, 'typed', known(p), handle)
    }
  }
  if (recipients.length > 0) return { recipients, defaultProblem: null }

  const stageAgent = participants.find((p) => p.id === `stage:${stageId}`)
  if (stageAgent === undefined) return { recipients, defaultProblem: 'Pick someone to write to' }
  const problem = recipientProblem(stageAgent, handleOf(stageAgent), stages)
  if (problem !== null) return { recipients, defaultProblem: problem }
  return {
    recipients: [{ key: stageAgent.id, handle: handleOf(stageAgent), participantId: stageAgent.id, source: 'default', picked: false, typedTokens: [], problem: null, note: null }],
    defaultProblem: null,
  }
}

// Keep the Restart offer for a waiting stage agent, explicit recipient or not.
export function awaitingAgentNeedsRestart({ recipients, defaultProblem, stageId, stages }: {
  recipients: ComposerRecipient[]
  defaultProblem: string | null
  stageId: string
  stages: StageStatusLike[]
}): boolean {
  if (!HELPER_WAIT_STATUSES.has(stages.find((s) => s.id === stageId)?.status ?? '')) return false
  if (recipients.length === 0) return defaultProblem !== null
  return recipients.some((r) => r.participantId === `stage:${stageId}`)
}

// The answered message keeps its sender: cancel the reply instead.
export function withoutRecipient(r: ComposerRecipient, current: { picked: string[]; draft: string }): { picked: string[]; draft: string } {
  return {
    picked: r.picked ? current.picked.filter((id) => id !== r.key) : current.picked,
    draft: r.typedTokens.reduce((d, token) => removeMention(d, token), current.draft),
  }
}

// 'stage': a new message naming the stage agent posts to its conversation (/api/stages/{id}/discussion), which can
// interrupt it; other mentions join, so it is one message. 'set': anything else (/api/mesh/messages).
export type MessageRoute = { kind: 'stage'; mentions: string[] } | { kind: 'set' }

export function messageRoute(stageId: string, recipientIds: string[], replying: boolean): MessageRoute {
  const stageAgent = `stage:${stageId}`
  if (replying || !recipientIds.includes(stageAgent)) return { kind: 'set' }
  return { kind: 'stage', mentions: recipientIds.filter((id) => id !== stageAgent) }
}

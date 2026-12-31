// Pure transitions, so every race of a late result is a plain unit test.

import type { MeshParticipant } from '../../api/mesh-client'
import { attachmentMarker, type ImagePasteDraft } from '../../hooks/use-image-paste'
import { removeSubmittedText } from '../../hooks/use-retryable-submit'
import { buildReplyBody } from '../../lib/quote'
import { composerRecipients, messageRoute, type ComposerRecipients, type MessageRoute } from './composer-recipients'
import { isLoopCommandDraft } from './loop-command'

export type ComposerMode = 'chat' | 'restart'

// The reply stays in its conversation, so only members can get it.
export type MeshReplyTarget = { messageId: string; threadId: string; senderId: string; preview: string; members: string[] }

export type ReplyContext = { kind: 'thought'; key: string; text: string } | { kind: 'conversation'; target: MeshReplyTarget }

export type ComposerOp = 'chat' | 'restart' | 'loop' | 'attach'
export type InFlight = { op: ComposerOp; token: number }
// An unchanged retry reuses the request id, so a lost response does not duplicate the message.
export type UnsettledChat = { intentKey: string; requestId: string; error: string | null }
// Send opens the attach preview instead of sending.
export type Attaching = { profileId: string; title: string }

export type ComposerDraft = {
  mode: ComposerMode
  // Once chosen, a late mesh never overrides the mode.
  modeChosen: boolean
  text: string
  attachments: ImagePasteDraft
  // Restart keeps them for the way back to Chat.
  picked: string[]
  attaching: Attaching | null
  interrupt: boolean
  context: ReplyContext | null
  // Tells A → B → A apart for a late result.
  contextGeneration: number
  inFlight: InFlight | null
  unsettled: UnsettledChat | null
}

// One object, so a store snapshot stays stable.
export const EMPTY_COMPOSER_DRAFT: ComposerDraft = Object.freeze({
  mode: 'chat',
  modeChosen: false,
  text: '',
  attachments: [],
  picked: [],
  attaching: null,
  interrupt: false,
  context: null,
  contextGeneration: 0,
  inFlight: null,
  unsettled: null,
})

// An upload in progress counts.
export function hasInput(d: ComposerDraft): boolean {
  return d.text.trim() !== '' || d.attachments.length > 0
}

export function defaultMode(hasMesh: boolean): ComposerMode {
  return hasMesh ? 'chat' : 'restart'
}

// A chosen mode, started input or an active Hold keep their mode.
export function withDefaultMode(d: ComposerDraft, env: { hasMesh: boolean; holdActive: boolean }): ComposerDraft {
  if (d.modeChosen || hasInput(d) || env.holdActive) return d
  const mode = defaultMode(env.hasMesh)
  return d.mode === mode ? d : { ...d, mode }
}

// Same object when nothing changes, so no one is notified.
export function patchDraft(d: ComposerDraft, patch: Partial<ComposerDraft>): ComposerDraft {
  const keys = Object.keys(patch) as (keyof ComposerDraft)[]
  return keys.every((key) => d[key] === patch[key]) ? d : { ...d, ...patch }
}

export function setMode(d: ComposerDraft, mode: ComposerMode): ComposerDraft {
  return d.mode === mode && d.modeChosen ? d : { ...d, mode, modeChosen: true }
}

export function pickRecipient(d: ComposerDraft, participantId: string): ComposerDraft {
  const picked = d.picked.includes(participantId) ? d.picked : [...d.picked, participantId]
  return picked === d.picked && d.mode === 'chat' && d.modeChosen ? d : { ...d, picked, mode: 'chat', modeChosen: true }
}

// An attaching helper is dropped: it cannot take a reply.
function withContext(d: ComposerDraft, context: ReplyContext, mode: ComposerMode): ComposerDraft {
  return { ...d, context, contextGeneration: d.contextGeneration + 1, mode, modeChosen: true, attaching: null }
}

// The same thought again only asks for focus.
export function selectThought(d: ComposerDraft, thought: { key: string; text: string }, hasMesh: boolean): ComposerDraft {
  if (d.context?.kind === 'thought' && d.context.key === thought.key) return d
  return withContext(d, { kind: 'thought', key: thought.key, text: thought.text }, defaultMode(hasMesh))
}

export function selectConversation(d: ComposerDraft, target: MeshReplyTarget): ComposerDraft {
  if (d.context?.kind === 'conversation' && d.context.target.messageId === target.messageId) return d
  return withContext(d, { kind: 'conversation', target }, 'chat')
}

export function cancelContext(d: ComposerDraft): ComposerDraft {
  return d.context === null ? d : { ...d, context: null, contextGeneration: d.contextGeneration + 1 }
}

let lastLockToken = 0

// Only the operation that took the lock releases it.
export function nextLockToken(): number {
  lastLockToken += 1
  return lastLockToken
}

// Unchanged while another operation runs.
export function takeLock(d: ComposerDraft, op: ComposerOp, token: number): ComposerDraft {
  return d.inFlight !== null ? d : { ...d, inFlight: { op, token } }
}

export function releaseLock(d: ComposerDraft, token: number): ComposerDraft {
  return d.inFlight?.token === token ? { ...d, inFlight: null } : d
}

// An unchanged retry keeps the unsettled request id.
export function startChat(d: ComposerDraft, intentKey: string, token: number, freshRequestId: string): ComposerDraft {
  if (d.inFlight !== null) return d
  const requestId = d.unsettled?.intentKey === intentKey ? d.unsettled.requestId : freshRequestId
  return { ...d, inFlight: { op: 'chat', token }, unsettled: { intentKey, requestId, error: null } }
}

// The quote itself is never read for @mentions.
export function draftRecipients(d: ComposerDraft, roster: { participants: MeshParticipant[]; stages: { id: string; status: string }[]; stageId: string }): ComposerRecipients {
  const reply =
    d.context?.kind === 'thought'
      ? { replyTo: `stage:${roster.stageId}`, replyMembers: null }
      : d.context?.kind === 'conversation'
        ? { replyTo: d.context.target.senderId, replyMembers: d.context.target.members }
        : { replyTo: null, replyMembers: null }
  return composerRecipients({ ...roster, picked: d.picked, draft: d.text, ...reply })
}

export type SubmissionEnv = {
  stageId: string
  hasMesh: boolean
  // null when Restart with note is allowed.
  restartBlock: string | null
  recipients: ComposerRecipients
  conversationClosed: boolean
  stageRunning: boolean
}

export type ChatIntent = { route: MessageRoute; recipientIds: string[]; inReplyTo: string | null; body: string; interrupt: boolean }

// A null reason is already explained on screen. switchTo is never chosen automatically.
export type Submission =
  | { kind: 'blocked'; reason: string | null; switchTo?: ComposerMode }
  | { kind: 'chat'; intent: ChatIntent }
  | { kind: 'restart'; body: string }
  | { kind: 'loop' }
  | { kind: 'attach'; profileId: string; instruction: string }

export const SLASH_IN_RESTART = 'Slash commands run in Chat'
const CHAT_OFF = "Chat isn't available now — collaboration is off. Your text is kept."
const SLASH_WITHOUT_CHAT = `${SLASH_IN_RESTART}. ${CHAT_OFF}`
const CLOSED_CONVERSATION = "Chat can't reply in a closed conversation. Your text is kept."
const ATTACH_ALONE = 'An attached helper gets the text alone — remove the other recipients or the helper'
const ATTACH_NO_REPLY = 'An attached helper gets the text alone — remove the reply or the helper'

export function buildSubmission(d: ComposerDraft, env: SubmissionEnv): Submission {
  const quote = d.context?.kind === 'thought' ? d.context.text : null
  if (d.mode === 'restart') {
    if (env.restartBlock !== null) {
      return { kind: 'blocked', reason: `Restart with note isn't available now — ${env.restartBlock}. Your text is kept.`, ...(env.hasMesh ? { switchTo: 'chat' as const } : {}) }
    }
    if (isLoopCommandDraft(d.text)) return env.hasMesh ? { kind: 'blocked', reason: SLASH_IN_RESTART, switchTo: 'chat' } : { kind: 'blocked', reason: SLASH_WITHOUT_CHAT }
    if (d.text.trim() === '') return { kind: 'blocked', reason: null }
    return { kind: 'restart', body: buildReplyBody(quote, d.text) }
  }

  if (!env.hasMesh) return { kind: 'blocked', reason: CHAT_OFF, ...(env.restartBlock === null ? { switchTo: 'restart' as const } : {}) }
  if (isLoopCommandDraft(d.text)) return { kind: 'loop' }
  if (d.text.trim() === '') return { kind: 'blocked', reason: null }
  const conversation = d.context?.kind === 'conversation' ? d.context.target : null
  if (conversation !== null && env.conversationClosed) return { kind: 'blocked', reason: CLOSED_CONVERSATION }
  const { recipients } = env.recipients
  if (d.attaching !== null) {
    if (d.context !== null) return { kind: 'blocked', reason: ATTACH_NO_REPLY }
    if (recipients.some((r) => r.source !== 'default')) return { kind: 'blocked', reason: ATTACH_ALONE }
    return { kind: 'attach', profileId: d.attaching.profileId, instruction: d.text.trim() }
  }
  const recipientIds = recipients.flatMap((r) => (r.participantId !== null ? [r.participantId] : [])).sort()
  if (recipientIds.length === 0 || recipients.some((r) => r.problem !== null)) return { kind: 'blocked', reason: null }
  const route = messageRoute(env.stageId, recipientIds, conversation !== null)
  return {
    kind: 'chat',
    intent: {
      route,
      recipientIds,
      inReplyTo: conversation?.messageId ?? null,
      body: buildReplyBody(quote, d.text),
      interrupt: d.interrupt && offersInterrupt(route, env.stageRunning),
    },
  }
}

export function offersInterrupt(route: MessageRoute, stageRunning: boolean): boolean {
  return route.kind === 'stage' && stageRunning
}

// Content only, so an identical request after A → B → A or a remount reuses the request id.
export function chatIntentKey(intent: ChatIntent): string {
  const addressees = intent.route.kind === 'stage' ? [...intent.route.mentions].sort() : [...intent.recipientIds].sort()
  return JSON.stringify([intent.route.kind, addressees, intent.inReplyTo, intent.body, intent.interrupt])
}

// Raw text, not the quoted body.
export type SendSnapshot = {
  op: ComposerOp
  token: number
  text: string
  sentAttachments: ImagePasteDraft
  contextGeneration: number
  // A pick made since is a new one, even of the same profile.
  attaching: Attaching | null
  requestId: string | null
}

export function snapshotSend(d: ComposerDraft, op: ComposerOp, token: number, requestId: string | null = null): SendSnapshot {
  const sentAttachments = attachmentsIn(d.attachments, d.text)
  return { op, token, text: d.text, sentAttachments, contextGeneration: d.contextGeneration, attaching: d.attaching, requestId }
}

// Those whose label is in the text.
export function attachmentsIn(attachments: ImagePasteDraft, text: string): ImagePasteDraft {
  return attachments.filter((a) => {
    const marker = attachmentMarker(a)
    return marker !== null && text.includes(marker)
  })
}

// One still named stays: the text cannot be split from new edits.
export function attachmentsToDiscard(sent: ImagePasteDraft, nextText: string): ImagePasteDraft {
  return sent.filter((a) => {
    const marker = attachmentMarker(a)
    return marker === null || !nextText.includes(marker)
  })
}

// Removes only what it sent; content only while the context is unchanged.
export function completeSend(d: ComposerDraft, snap: SendSnapshot): { draft: ComposerDraft; discard: ImagePasteDraft } {
  let next = releaseLock(d, snap.token)
  if (snap.op === 'chat') next = { ...next, interrupt: false, unsettled: next.unsettled?.requestId === snap.requestId ? null : next.unsettled }
  if (snap.op === 'attach' && next.attaching === snap.attaching) next = { ...next, attaching: null }
  if (d.contextGeneration !== snap.contextGeneration) return { draft: next, discard: [] }

  const text = removeSubmittedText(d.text, snap.text)
  const discard = attachmentsToDiscard(snap.sentAttachments, text)
  const gone = new Set(discard.map((a) => a.previewUrl))
  const attachments = gone.size === 0 ? d.attachments : d.attachments.filter((a) => !gone.has(a.previewUrl))
  const endsContext = snap.op !== 'loop' && d.context !== null && text.trim() === '' && attachments.length === 0
  return {
    draft: { ...next, text, attachments, ...(endsContext ? { context: null, contextGeneration: d.contextGeneration + 1 } : {}) },
    discard,
  }
}

// Keeps everything for the retry.
export function failSend(d: ComposerDraft, snap: SendSnapshot, error: string): ComposerDraft {
  const next = releaseLock(d, snap.token)
  if (snap.op !== 'chat' || next.unsettled === null || next.unsettled.requestId !== snap.requestId) return next
  return { ...next, unsettled: { ...next.unsettled, error } }
}

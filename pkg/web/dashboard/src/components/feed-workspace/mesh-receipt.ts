// Real signals only: accepted by the API is not delivered until the delivery receipt arrives.

import type { MeshMessage, MeshParticipant } from '../../api/mesh-client'
import type { AfmEvent } from '../../types'

export type ReceiptPhase =
  | 'awaiting'
  | 'delivered'
  | 'waiting_inbox'
  | 'answered'
  | 'could_not_answer'
  | 'paused'
  | 'unavailable'
  | 'messaging_unavailable'

export const RECEIPT_LABEL: Record<ReceiptPhase, string> = {
  awaiting: 'Awaiting delivery',
  delivered: 'Delivered',
  waiting_inbox: 'Accepted · waiting for an inbox check',
  answered: 'Answered',
  could_not_answer: 'Could not answer',
  paused: 'Paused · waiting for Continue',
  unavailable: 'Unavailable',
  messaging_unavailable: 'Messaging unavailable',
}

export type ReceiptInput = {
  // undefined before the roster poll sees it: not the same as unreachable.
  participant: MeshParticipant | undefined
  // Only meaningful for a stage_agent/helper.
  stagePaused: boolean
  answered: boolean
  // Send has not resolved yet; the message id is unknown.
  inFlight: boolean
  // Delivery or acknowledgement receipt arrived.
  delivered: boolean
}

// Most specific wins: answer, in flight, unreachable, paused, delivered, else only accepted.
export function computeReceiptPhase(input: ReceiptInput): ReceiptPhase {
  if (input.answered) return 'answered'
  if (input.inFlight) return 'awaiting'

  const p = input.participant
  if (p !== undefined && !p.reachable) {
    return p.unreachable_reason?.toLowerCase().includes('mesh') === true ? 'messaging_unavailable' : 'unavailable'
  }
  if (input.stagePaused) return 'paused'
  return input.delivered ? 'delivered' : 'waiting_inbox'
}

export function deliveryKey(messageId: string, participantId: string): string {
  return `${messageId}|${participantId}`
}

// Each recipient needs its own evidence.
export function messageDelivered(message: MeshMessage, messages: readonly MeshMessage[], deliveries: ReadonlySet<string>): boolean {
  return message.recipient_ids.length > 0 && message.recipient_ids.every((id) =>
    id === 'user' || deliveries.has(deliveryKey(message.id, id)) ||
    messages.some((reply) => reply.in_reply_to === message.id && reply.sender_id === id),
  )
}

// Delivered or acknowledged both mean the recipient got it.
export function meshDeliveries(events: readonly AfmEvent[]): ReadonlySet<string> {
  const out = new Set<string>()
  for (const e of events) {
    if (e.type !== 'mesh_receipt' || e.payload === null || typeof e.payload !== 'object') continue
    const p = e.payload as { message_id?: unknown; participant_id?: unknown; status?: unknown }
    if ((p.status === 'delivered' || p.status === 'acknowledged') &&
      typeof p.message_id === 'string' && typeof p.participant_id === 'string') out.add(deliveryKey(p.message_id, p.participant_id))
  }
  return out
}

// Undeliverable also covers a queued message that could not start; older failures come from side_agent_failed.
export function sideAgentFailures(events: readonly AfmEvent[]): ReadonlySet<string> {
  const ids = new Set<string>()
  for (const event of events) {
    if (event.type === 'mesh_receipt' && event.payload !== null && typeof event.payload === 'object') {
      const receipt = event.payload as { message_id?: unknown; participant_id?: unknown; status?: unknown }
      if (receipt.status === 'undeliverable' && typeof receipt.message_id === 'string' &&
        typeof receipt.participant_id === 'string' && receipt.participant_id.startsWith('side:')) ids.add(receipt.message_id)
    }
    if (event.type !== 'side_agent_mesh_failure' || event.payload === null || typeof event.payload !== 'object') continue
    const id = (event.payload as { source_message_id?: unknown }).source_message_id
    if (typeof id === 'string' && id !== '') ids.add(id)
  }
  return ids
}

// Only the addressed side participant's reply settles its receipt.
export function sideAgentOutcome(
  message: Pick<MeshMessage, 'id' | 'recipient_ids'> & Pick<MeshMessage, 'auto_result' | 'side_agent_failed'>,
  messages: readonly MeshMessage[],
  failures: ReadonlySet<string>,
  recipientId?: string,
): 'answered' | 'could_not_answer' | null {
  // A passive result asks for no answer, so its undeliverable receipt after restart is not a failure.
  if (message.auto_result === true || messages.some((m) => m.id === message.id && m.auto_result === true)) return null
  const sideIds = message.recipient_ids.filter((id) => id.startsWith('side:') && (recipientId === undefined || id === recipientId))
  if (sideIds.length === 0) return null
  const linked = messages.find((reply) => reply.in_reply_to === message.id && sideIds.includes(reply.sender_id))
  if (linked?.kind === 'result' && linked.auto_result === true) return 'could_not_answer'
  if (linked !== undefined) return 'answered'
  // The durable flag survives the event replay cap. A send receipt has only the id, so check the polled message too.
  const originalFailed = message.side_agent_failed === true || messages.some((m) => m.id === message.id && m.side_agent_failed === true)
  return originalFailed || failures.has(message.id) ? 'could_not_answer' : null
}

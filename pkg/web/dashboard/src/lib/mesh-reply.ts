import type { MeshMessage, MeshParticipant, MeshThread } from '../api/mesh-client'

// Not the human's, agent-to-agent or auto_result. Mirrors the backend cursor for last_agent_to_user_message_seq.
export function isAgentMessageToUser(m: MeshMessage): boolean {
  return m.sender_id !== 'user' && m.recipient_ids.includes('user') && m.auto_result !== true
}

// Open thread, human is a member (agent-only threads are read-only) and the author can still read.
export function canReplyInConversation(m: MeshMessage, thread: MeshThread | undefined, participants: MeshParticipant[]): boolean {
  if (m.sender_id === 'user') return false
  if (thread === undefined || thread.status === 'closed' || !thread.members.includes('user')) return false
  return participants.find((p) => p.id === m.sender_id)?.reachable === true
}

// Backend rule (MessageAnsweredByRecipient): only a request recipient's reply resumes the wait.
function isAnsweredByRecipient(request: MeshMessage, messages: MeshMessage[]): boolean {
  return messages.some((m) => m.in_reply_to === request.id && request.recipient_ids.includes(m.sender_id))
}

// A typed reply links to it, so the agent's `reply_to` wait resumes.
// justAnswered: replied to, not yet in the list.
export function latestUnansweredRequest(messages: MeshMessage[], thread: MeshThread | undefined, participants: MeshParticipant[], justAnswered: ReadonlySet<string> = new Set()): MeshMessage | undefined {
  return messages.filter((m) => m.kind === 'request' && isAgentMessageToUser(m) && !justAnswered.has(m.id) && !isAnsweredByRecipient(m, messages) && canReplyInConversation(m, thread, participants)).at(-1)
}

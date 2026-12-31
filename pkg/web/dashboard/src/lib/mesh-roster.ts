// Человекочитаемые имена вместо внутренних id (`mt-…`, `side:<run-id>`).

import type { MeshParticipant, MeshThread, MeshThreadSummaries } from '../api/mesh-client'

const USER_ID = 'user'

export function participantLabel(p: MeshParticipant): string {
  // display_name стадии это длинный name из flow.yaml.
  if (p.kind === 'stage_agent' && p.stage_id !== undefined && p.stage_id !== '') return p.stage_id
  if (p.display_name !== undefined && p.display_name !== '') return p.display_name
  if (p.alias !== undefined && p.alias !== '') return p.alias
  return p.id
}

// The roster wins once it has them.
export function mergeById<T extends { id: string }>(fromRoster: T[], local: T[]): T[] {
  const missing = local.filter((l) => !fromRoster.some((r) => r.id === l.id))
  return missing.length === 0 ? fromRoster : [...fromRoster, ...missing]
}

export function mentionHandle(p: MeshParticipant): string {
  return p.alias !== undefined && p.alias !== '' ? p.alias : p.id
}

// Уникален: при совпадении alias (без регистра) полный id, чтобы упоминание не адресовало двоих.
export function mentionHandles(participants: MeshParticipant[]): Map<string, string> {
  const owners = new Map<string, number>()
  for (const p of participants) {
    const h = mentionHandle(p).toLowerCase()
    owners.set(h, (owners.get(h) ?? 0) + 1)
  }
  return new Map(participants.map((p) => [p.id, owners.get(mentionHandle(p).toLowerCase()) === 1 ? mentionHandle(p) : p.id]))
}

export function participantInitials(name: string): string {
  const caps = name.replace(/[^A-Z]/g, '')
  if (caps.length >= 2) return caps.slice(0, 2)
  const words = name.split(/\s+/).filter(Boolean)
  // One word gives its first two letters.
  const letters = words.length > 1 ? words.map((w) => w[0]).join('') : (words[0] ?? name)
  return letters.slice(0, 2).toUpperCase()
}

export type Presence = 'working' | 'waiting' | 'failed' | 'idle'

export function activityLabel(activity: string | undefined): string | null {
  switch (activity) {
    case 'working':
      return 'Working'
    case 'waiting':
      return 'Waiting'
    case 'idle':
      return 'Idle'
    case 'paused':
      return 'Paused'
    case 'done':
      return 'Done'
    default:
      return null
  }
}

export function activityPresence(activity: string | undefined, reachable: boolean): Presence {
  switch (activity) {
    case 'working':
      return 'working'
    case 'waiting':
    case 'paused':
      return 'waiting'
    case 'idle':
    case 'done':
      return 'idle'
    default:
      return reachable ? 'working' : 'idle'
  }
}

export function stagePresence(status: string): Presence {
  switch (status) {
    case 'running':
    case 'planning':
    case 'revising':
    case 'retrying':
      return 'working'
    case 'paused':
    case 'awaiting_user_input':
    case 'awaiting_approval':
    case 'awaiting_assistants':
    case 'awaiting_pre_completion':
    case 'awaiting_peer':
    case 'awaiting_quota':
      return 'waiting'
    case 'failed':
    case 'hook_failed':
      return 'failed'
    default:
      return 'idle'
  }
}

// Ждущая человека, упавшая, завершённая или script-стадия сообщение не прочитает.
export function boardNotifyCandidates(
  participants: MeshParticipant[],
  stages: { id: string; status: string }[],
): MeshParticipant[] {
  return participants.filter((p) => {
    if (p.reachable !== true) return false
    if (p.kind === 'run_agent') return true
    if (p.kind !== 'stage_agent') return false
    const stage = stages.find((s) => s.id === p.stage_id)
    return stage !== undefined && (stagePresence(stage.status) === 'working' || stage.status === 'awaiting_peer')
  })
}

export function participantMentionNote(p: MeshParticipant): string {
  const role = p.kind === 'stage_agent' ? 'Stage agent' : participantRole(p.kind)
  const scope = p.activity === 'done' ? 'Finished · history only' : p.scope === 'run' ? 'Whole run' : p.stage_id ?? 'This stage'
  return `${role} · ${scope}`
}

export function participantRole(kind: string): string {
  switch (kind) {
    case 'run_agent':
      return 'Run agent'
    case 'stage_agent':
      return 'Stage executor'
    case 'helper':
      return 'Helper'
    case 'side_agent':
      return 'Assistant'
    default:
      return kind
  }
}

// Внутренние `run:t-…` в интерфейс не попадают: задача называется «Agent».
export function senderLabel(senderId: string, participants: MeshParticipant[]): string {
  if (senderId === USER_ID) return 'You'
  const p = participants.find((x) => x.id === senderId)
  if (p !== undefined) return participantLabel(p)
  const bare = senderId.includes(':') ? senderId.slice(senderId.indexOf(':') + 1) : senderId
  return bare === '' || /^t-[0-9a-f]+$/.test(bare) ? 'Agent' : bare
}

export function threadLabel(thread: MeshThread, participants: MeshParticipant[]): string {
  if (thread.title !== undefined && thread.title !== '') return thread.title
  const others = thread.members.filter((m) => m !== USER_ID).map((m) => senderLabel(m, participants))
  return others.length > 0 ? others.join(', ') : thread.id
}

// Only an untitled two-member thread is the reusable DM; latest message seq wins, ties by open order.
export function findExistingDirectThread(threads: MeshThread[], participantId: string, summaries: MeshThreadSummaries = {}): MeshThread | null {
  let latest: MeshThread | null = null
  let latestSeq = -1
  for (const thread of threads) {
    if (thread.status !== 'open' || thread.title || thread.members.length !== 2 ||
        !thread.members.includes(participantId) || !thread.members.includes(USER_ID)) continue
    const seq = summaries[thread.id]?.last_message?.seq ?? 0
    if (seq >= latestSeq) {
      latest = thread
      latestSeq = seq
    }
  }
  return latest
}

// Shown like a direct message, not a group.
export function directPeer(thread: MeshThread, participants: MeshParticipant[]): MeshParticipant | undefined {
  if (thread.members.length !== 2 || !thread.members.includes(USER_ID)) return undefined
  const other = thread.members.find((m) => m !== USER_ID)
  return participants.find((p) => p.id === other)
}

// Without an alias: the name.
export function participantHandle(p: MeshParticipant): string {
  return p.alias !== undefined && p.alias !== '' ? `@${p.alias}` : participantLabel(p)
}

// Unknown members show by name.
function memberHandle(memberId: string, participants: MeshParticipant[]): string {
  const person = participants.find((x) => x.id === memberId)
  return person !== undefined ? participantHandle(person) : senderLabel(memberId, participants)
}

export function threadHandlesLine(thread: MeshThread, participants: MeshParticipant[]): string {
  return thread.members
    .filter((m) => m !== USER_ID)
    .map((m) => memberHandle(m, participants))
    .join(', ')
}

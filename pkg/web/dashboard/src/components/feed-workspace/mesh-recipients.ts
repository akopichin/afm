
import type { AssistantProfile } from '../../types/assistant-profile'
import type { MeshParticipant } from '../../api/mesh-client'
import { mentionHandles, participantLabel, participantMentionNote } from '../../lib/mesh-roster'
import type { MentionGroup, MentionItem } from '../assistants/AssistantMentionMenu'

// participant: пост в его тред без новой задачи; профиль без участника: только через attachAndSendMesh.
// scope участника свой: у run-роли run-тред, даже из ленты стадии.
export type MeshMentionTarget =
  | { kind: 'participant'; id: string; scope: 'stage' | 'run' }
  | { kind: 'profile'; profileId: string }

export type MeshMentionItem = MentionItem & { target: MeshMentionTarget }

function toParticipantItem(p: MeshParticipant, handle: string): MeshMentionItem {
  return {
    id: p.id,
    handle,
    title: participantLabel(p),
    kind: p.kind,
    description: participantMentionNote(p),
    unavailable: !p.reachable,
    unavailableReason: p.unreachable_reason,
    target: { kind: 'participant', id: p.id, scope: p.scope === 'run' ? 'run' : 'stage' },
  }
}

export function buildMeshMentionGroups(
  participants: MeshParticipant[],
  profiles: AssistantProfile[],
  stageId: string,
): MentionGroup<MeshMentionItem>[] {
  const handles = mentionHandles(participants)
  const item = (p: MeshParticipant): MeshMentionItem => toParticipantItem(p, handles.get(p.id) ?? p.id)
  const thisRun = participants.filter((p) => p.scope === 'run' && p.kind !== 'user').map(item)
  const thisStage = participants.filter((p) => p.scope === 'stage' && p.stage_id === stageId).map(item)
  const otherStages = participants.filter((p) => p.scope === 'stage' && p.stage_id !== stageId).map(item)
  const attach: MeshMentionItem[] = profiles
    .filter((p) => p.available)
    .map((p) => ({ id: p.id, title: p.title, description: 'Helper · Attach to stage', kind: 'helper', target: { kind: 'profile', profileId: p.id } }))

  return [
    { label: 'This run', items: thisRun },
    { label: 'This stage', items: thisStage },
    { label: 'Other stages', items: otherStages },
    { label: 'Attach to stage', items: attach },
  ]
}

// Loop targets are run agents and this stage's helpers only.
export function isLoopTarget(p: MeshParticipant, stageId: string): boolean {
  return p.kind === 'run_agent' || (p.kind === 'helper' && p.stage_id === stageId)
}

export function buildLoopMentionGroups(participants: MeshParticipant[], stageId: string): MentionGroup<MeshMentionItem>[] {
  const handles = mentionHandles(participants)
  const items = (kind: string): MeshMentionItem[] =>
    participants.filter((p) => p.kind === kind && p.reachable && isLoopTarget(p, stageId)).map((p) => toParticipantItem(p, handles.get(p.id) ?? p.id))
  return [
    { label: 'This run', items: items('run_agent') },
    { label: 'This stage', items: items('helper') },
  ]
}

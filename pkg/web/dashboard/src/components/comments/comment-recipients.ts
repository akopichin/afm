// Ростер тот, что App уже опрашивает: второго опроса нет.

import { createContext, useContext, useMemo } from 'react'
import type { MeshParticipant } from '../../api/mesh-client'
import { participantLabel, participantRole } from '../../lib/mesh-roster'
import { recipientProblem } from '../feed-workspace/composer-recipients'
import { useSideAgentContext } from '../side-agent/side-agent-context'
import { useComments } from './CommentProvider'

export const CHOOSE_AGENT = 'Choose an agent'
export const NO_RECIPIENTS = 'No agent can receive comments right now'
export const RECIPIENT_GONE = 'The chosen agent is no longer available — choose another one'

export type CommentRecipient = {
  // Assistant — `side:<runId>` независимо от Mesh.
  id: string
  label: string
  role: string
  route: 'mesh' | 'assistant'
  // Достижимость сервер проверяет для любого адресата.
  originStage: string
}

export type CommentRecipientsInput = {
  runId: string
  // Пусто при выключенных Mesh/collaboration.
  participants: MeshParticipant[]
  stages: { id: string; status: string }[]
  assistant: { available: boolean }
}

const FINISHED_STAGE_STATUSES = ['done', 'failed']

// A finished stage agent reads no message; the roster's reachable flag ignores stage status.
function canReceive(p: MeshParticipant, stages: CommentRecipientsInput['stages']): boolean {
  if (!['stage_agent', 'helper', 'run_agent'].includes(p.kind)) return false
  if (recipientProblem(p, participantLabel(p), stages) !== null) return false
  return p.kind !== 'stage_agent' || !FINISHED_STAGE_STATUSES.includes(stages.find((s) => s.id === p.stage_id)?.status ?? '')
}

export function commentRecipients({ runId, participants, stages, assistant }: CommentRecipientsInput): CommentRecipient[] {
  const list: CommentRecipient[] = []
  if (assistant.available && runId !== '') {
    list.push({ id: `side:${runId}`, label: 'Assistant', role: 'Assistant', route: 'assistant', originStage: '' })
  }
  for (const p of participants) {
    if (!canReceive(p, stages)) continue
    list.push({
      id: p.id,
      label: participantLabel(p),
      role: participantRole(p.kind),
      route: 'mesh',
      originStage: p.kind === 'stage_agent' ? p.stage_id ?? '' : '',
    })
  }
  return list
}

export type RecipientChoice = { recipient: CommentRecipient | null; problem: string | null }

// Пропавший из ростера выбранный ID не стирается: Send выключен, пока агент не вернётся.
export function resolveCommentRecipient(options: CommentRecipient[], recipientId: string, lastRecipientId: string): RecipientChoice {
  const find = (id: string) => options.find((o) => o.id === id)
  const chosen = find(recipientId)
  if (recipientId !== '' && chosen === undefined) return { recipient: null, problem: RECIPIENT_GONE }
  const recipient = chosen ?? find(lastRecipientId) ?? (options.length === 1 ? options[0] : undefined)
  if (recipient === undefined) return { recipient: null, problem: options.length === 0 ? NO_RECIPIENTS : CHOOSE_AGENT }
  return { recipient, problem: null }
}

export type CommentRecipientsRoster = { runId: string; participants: MeshParticipant[]; stages: { id: string; status: string }[] }

// Вне App ростера нет.
export const CommentRecipientsContext = createContext<CommentRecipientsRoster>({ runId: '', participants: [], stages: [] })

export function useCommentRecipients(): CommentRecipient[] {
  const { runId, participants, stages } = useContext(CommentRecipientsContext)
  const { enabled } = useSideAgentContext()
  return useMemo(
    () => commentRecipients({ runId, participants, stages, assistant: { available: enabled } }),
    [runId, participants, stages, enabled],
  )
}

export function useCommentRecipientChoice(recipientId: string): RecipientChoice & { options: CommentRecipient[] } {
  const options = useCommentRecipients()
  const { lastRecipientId } = useComments()
  return { options, ...resolveCommentRecipient(options, recipientId, lastRecipientId) }
}

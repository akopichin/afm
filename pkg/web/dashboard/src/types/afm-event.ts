import { STAGE_STATUSES, type StageStatus } from './stage'

export const AFM_EVENT_TYPES = [
  'stage_status_changed',
  'approved',
  'revised',
  'retry_scheduled',
  'retry_exhausted',
  'manual_retry',
  'ask_user',
  'user_answered',
  'agent_action',
  'agent_completed',
  'script_output',
  'script_failed',
  'hook_failed',
  'hook_resolved',
  'auto_answered',
  'dialog_question',
  'dialog_answer',
  'agent_note',
  // Additive non-FSM mesh notices (pkg/orchestrator/bus.go EventMesh*), not the journal-only Effect kinds.
  'mesh_participant',
  'mesh_thread',
  'mesh_message',
  'mesh_receipt',
  'mesh_wait',
  'mesh_board',
  'side_agent_mesh_failure',
] as const

export type AfmEventType = (typeof AFM_EVENT_TYPES)[number]

// seq: стабильный ключ дедупликации событий из FSM-transition (только история /api/events).
export type AfmEvent = {
  type: string
  payload: unknown
  stageId: string
  timestamp: string
  seq?: number
  // Номер приёма live-события без seq и timestamp, ключ строки. Только на клиенте.
  receipt?: number
}

// По этим типам ре-запрашивается состояние флоу.
export const SIGNIFICANT_EVENT_TYPES: ReadonlySet<string> = new Set([
  'stage_status_changed',
  'approved',
  'revised',
  'retry_scheduled',
  'retry_exhausted',
  'manual_retry',
  'ask_user',
  'user_answered',
  'agent_completed',
  'dialog_question',
  'dialog_answer',
  // Публикуется после stage_status_changed; лишний /api/status безвреден.
  'agent_note',
  // mesh_* не входят: это не FSM-переходы стадии.
])

// data: строка или { status }.
export function extractStageStatus(payload: unknown): StageStatus | null {
  if (typeof payload === 'string') {
    return (STAGE_STATUSES as readonly string[]).includes(payload) ? (payload as StageStatus) : null
  }

  if (payload !== null && typeof payload === 'object' && 'status' in payload) {
    const status = (payload as { status: unknown }).status
    if (typeof status === 'string' && (STAGE_STATUSES as readonly string[]).includes(status)) {
      return status as StageStatus
    }
  }

  return null
}

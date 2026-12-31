import { quotaTitle, type StageQuota } from './stage'

// Источник: GET /api/stages/{id}/assistants и GET /api/assistants/{id}/events (pkg/server/assistants.go).

// Собственный жизненный цикл задачи, отдельный от stage-FSM (pkg/assistants.TaskStatus).
export const ASSISTANT_TASK_STATUSES = [
  'waiting_parent',
  'queued',
  'running',
  'waiting_children',
  'watching',
  'paused',
  'completed',
  'failed',
  'cancelled',
] as const

export type AssistantTaskStatus = (typeof ASSISTANT_TASK_STATUSES)[number]

export function isAssistantTaskStatus(value: unknown): value is AssistantTaskStatus {
  return typeof value === 'string' && (ASSISTANT_TASK_STATUSES as readonly string[]).includes(value)
}

// Больше не изменятся.
export const ASSISTANT_TASK_TERMINAL: ReadonlySet<AssistantTaskStatus> = new Set(['completed', 'failed', 'cancelled'])

export const ASSISTANT_TASK_STATUS_LABELS: Record<AssistantTaskStatus, string> = {
  waiting_parent: 'Waiting',
  queued: 'Queued',
  running: 'Running',
  waiting_children: 'Waiting on children',
  watching: 'Watching',
  paused: 'Paused',
  completed: 'Completed',
  failed: 'Failed',
  cancelled: 'Cancelled',
}

// Режим различаем текстом или значком, а не только цветом.
export type AssistantTaskMode = 'advisory' | 'required'

export function isAssistantTaskMode(value: unknown): value is AssistantTaskMode {
  return value === 'advisory' || value === 'required'
}

// Ответ получен или ход упал.
export type AssistantRequestOutcome = 'result' | 'failed'

export function isAssistantRequestOutcome(value: unknown): value is AssistantRequestOutcome {
  return value === 'result' || value === 'failed'
}

// pending_requests: число или список id запросов.
export function parsePendingRequestCount(raw: unknown): number | undefined {
  if (typeof raw === 'number') return Number.isInteger(raw) && raw >= 0 ? raw : undefined
  return Array.isArray(raw) ? raw.length : undefined
}

export type AssistantTask = {
  id: string
  parentTaskId: string | null
  profileId: string
  title: string
  mode: AssistantTaskMode
  trigger: string
  status: AssistantTaskStatus
  statusReason: string
  // 1 у верхней задачи, +1 за уровень делегирования.
  depth: number
  // Только у checkpoints/on_completion watcher; null у one_shot.
  watchPasses: number | null
  watchLastCheckpointSeq: number | null
  // true только если вся цепочка до стадии required; иначе required блокирует лишь своего родителя.
  blocksRootCompletion: boolean
  // Человек принял риск: UI больше не рисует задачу как блокирующую.
  waived: boolean
  waiverReason: string
  // Только on_message: сервер отдаёт omitempty.
  activeRequestId?: string
  queuedRequests?: number
  lastRequestId?: string
  lastOutcome?: AssistantRequestOutcome
  turn?: number
  // Задача остаётся queued, «Usage limit» выводится из этого поля.
  quota?: StageQuota
  // Продолжает только Continue.
  pausedByUser?: boolean
}

// queued с quota читается «Usage limit» или «Quota exhausted».
export function assistantTaskStatusLabel(task: Pick<AssistantTask, 'status' | 'quota' | 'trigger'>): string {
  if (task.status === 'queued' && task.quota !== undefined) return quotaTitle(task.quota)
  // Ждёт следующего сообщения, а не «наблюдает».
  if (task.status === 'watching' && task.trigger === 'on_message') return 'Waiting for message'
  return ASSISTANT_TASK_STATUS_LABELS[task.status]
}

// Глубина не ограничена, капается только отступ.
export type AssistantTaskNode = AssistantTask & { children: AssistantTaskNode[] }

// Root-first, the task included. A missing parent (stale snapshot) or a cycle stops the walk instead of hanging.
export function buildBreadcrumbChain(tasks: AssistantTask[], taskId: string): AssistantTask[] {
  const byId = new Map(tasks.map((t) => [t.id, t]))
  const chain: AssistantTask[] = []
  const visited = new Set<string>()
  let current: AssistantTask | undefined = byId.get(taskId)
  while (current !== undefined && !visited.has(current.id)) {
    chain.push(current)
    visited.add(current.id)
    current = current.parentTaskId !== null ? byId.get(current.parentTaskId) : undefined
  }
  return chain.reverse()
}

// null for an advisory task and a waived one (the risk was accepted).
export function assistantBlockingExplanation(task: AssistantTask, tasks: AssistantTask[]): string | null {
  if (task.mode !== 'required' || task.waived) return null
  if (task.blocksRootCompletion) return 'Blocks stage completion'
  if (task.parentTaskId === null) return null
  const parent = tasks.find((t) => t.id === task.parentTaskId)
  const parentTitle = parent !== undefined ? (parent.title !== '' ? parent.title : parent.profileId) : 'its parent task'
  return `Blocks ${parentTitle}`
}

export const ASSISTANT_VERDICTS = ['pass', 'needs_changes', 'inconclusive'] as const
export type AssistantVerdict = (typeof ASSISTANT_VERDICTS)[number]

function isAssistantVerdict(value: unknown): value is AssistantVerdict {
  return typeof value === 'string' && (ASSISTANT_VERDICTS as readonly string[]).includes(value)
}

// Вердикт различается текстом или значком, а не только цветом.
export function verdictLabel(verdict: AssistantVerdict): string {
  switch (verdict) {
    case 'pass':
      return 'Pass'
    case 'needs_changes':
      return 'Needs changes'
    case 'inconclusive':
      return 'Inconclusive'
  }
}

export function verdictGlyph(verdict: AssistantVerdict): string {
  switch (verdict) {
    case 'pass':
      return '✓'
    case 'needs_changes':
      return '✕'
    case 'inconclusive':
      return '?'
  }
}

export type AssistantFinding = {
  id: string
  severity: string
  path: string | null
  lineStart: number | null
  lineEnd: number | null
  detail: string
}

// Decoded from any journal event whose data has this shape (the "task_result" event).
export type AssistantResult = {
  verdict?: AssistantVerdict
  summary: string
  findings: AssistantFinding[]
  evidence: string[]
  contextVersion: string
  suggestedChange: string
  limitations: string
  // afm mechanically repaired the answer's syntax; the verdict is still the assistant's.
  repaired: boolean
  // Только у on_message.
  requestId?: string
  turn?: number
}

export function parseAssistantResult(raw: unknown): AssistantResult | null {
  if (raw === null || typeof raw !== 'object') return null
  const obj = raw as Record<string, unknown>
  if (typeof obj.summary !== 'string') return null
  if (obj.verdict !== undefined && !isAssistantVerdict(obj.verdict)) return null

  const findings: AssistantFinding[] = Array.isArray(obj.findings)
    ? obj.findings.map(toFinding).filter((f): f is AssistantFinding => f !== null)
    : []
  const evidence = Array.isArray(obj.evidence) ? obj.evidence.filter((v): v is string => typeof v === 'string') : []

  return {
    verdict: obj.verdict,
    summary: obj.summary,
    findings,
    evidence,
    contextVersion: typeof obj.context_version === 'string' ? obj.context_version : '',
    suggestedChange: typeof obj.suggested_change === 'string' ? obj.suggested_change : '',
    limitations: typeof obj.limitations === 'string' ? obj.limitations : '',
    repaired: obj.repaired === true,
    requestId: typeof obj.request_id === 'string' && obj.request_id !== '' ? obj.request_id : undefined,
    turn: typeof obj.turn === 'number' ? obj.turn : undefined,
  }
}

function toFinding(raw: unknown): AssistantFinding | null {
  if (raw === null || typeof raw !== 'object') return null
  const obj = raw as Record<string, unknown>
  if (typeof obj.id !== 'string' || typeof obj.severity !== 'string' || typeof obj.detail !== 'string') return null
  return {
    id: obj.id,
    severity: obj.severity,
    path: typeof obj.path === 'string' ? obj.path : null,
    lineStart: typeof obj.line_start === 'number' ? obj.line_start : null,
    lineEnd: typeof obj.line_end === 'number' ? obj.line_end : null,
    detail: obj.detail,
  }
}

// Сгенерированы из pkg/state.AllStatuses ('make generate').
export { STAGE_STATUSES, type StageStatus } from './stage-status.generated'
import type { StageStatus } from './stage-status.generated'
import type { CostSummary } from './cost'

export type Stage = {
  id: string
  name: string
  status: StageStatus
  updatedAt: string
  interactive: boolean
  autonomous: boolean
  autoApprove: boolean
  hasDialog: boolean
  showPlan: boolean
  showDialog: boolean
  // У скриптовой нет кнопок, заметки и Pause во время выполнения (нет graceful mid-script stop).
  isScript: boolean
  // '' вне status === 'paused'.
  pausedFrom: StageStatus | ''
  // Заметка до старта; '' значит нет.
  preNote: string
  // Метки кнопок flow.yaml в порядке объявления.
  buttons: string[]
  cost?: CostSummary
  // undefined: verify ни разу не было.
  verify?: StageVerify
  // Только при awaiting_assistants: нужно решение человека. Опционально ради тестовых фикстур.
  awaitingAssistantsBlocked?: boolean
  // preCompletionBlocked is true only for awaiting_pre_completion + needs_decision.
  preCompletion?: StagePreCompletion
  preCompletionBlocked?: boolean
  // Только у awaiting_quota и paused по лимиту.
  quota?: StageQuota
  // undefined: старый сервер.
  timing?: StageTiming
  // undefined: старый сервер, collaboration выключена или объявлений нет.
  declaredAssistants?: DeclaredAssistant[]
  // "<стадия>/<файл>": точка вставки, на её место встают стадии из файла.
  stagesFrom?: string
  // Точка вставки на обычном пути.
  hidden?: boolean
  // Причина падения точки вставки; в ленте её нет.
  failureReason?: string
}

// Без агента: ни сообщений, ни помощника, ни плана.
export function runsNoAgent(stage: Pick<Stage, 'isScript' | 'stagesFrom'>): boolean {
  return stage.isScript || stage.stagesFrom !== undefined
}

// Неизвестные trigger/mode показываются как есть.
export type DeclaredAssistant = {
  profile: string
  name: string
  trigger: string
  mode: string
  loopEvery?: string
}

// Пустой результат это undefined.
export function parseDeclaredAssistants(raw: unknown): DeclaredAssistant[] | undefined {
  if (!Array.isArray(raw)) return undefined
  const list: DeclaredAssistant[] = []
  for (const item of raw) {
    if (item === null || typeof item !== 'object') continue
    const obj = item as Record<string, unknown>
    if (typeof obj.profile !== 'string' || obj.profile === '' || typeof obj.trigger !== 'string') continue
    const name = typeof obj.name === 'string' && obj.name !== '' ? obj.name : obj.profile
    const mode = typeof obj.mode === 'string' ? obj.mode : 'advisory'
    const loopEvery = typeof obj.loop_every === 'string' && obj.loop_every !== '' ? obj.loop_every : undefined
    list.push({ profile: obj.profile, name, trigger: obj.trigger, mode, loopEvery })
  }
  return list.length > 0 ? list : undefined
}

// decision is a free string so a newer engine's value still renders.
export type StagePreCompletion = {
  roundId: string
  phase: string
  decision: string
  correctionCount: number
  maxFailures: number
  taskIds: string[]
}

// Useless without a round_id.
export function parseStagePreCompletion(raw: unknown): StagePreCompletion | undefined {
  if (raw === null || typeof raw !== 'object') return undefined
  const obj = raw as Record<string, unknown>
  if (typeof obj.round_id !== 'string' || obj.round_id === '') return undefined
  const count = (v: unknown): number => (typeof v === 'number' && Number.isFinite(v) ? v : 0)
  return {
    roundId: obj.round_id,
    phase: typeof obj.phase === 'string' ? obj.phase : '',
    decision: typeof obj.decision === 'string' ? obj.decision : '',
    correctionCount: count(obj.correction_count),
    maxFailures: count(obj.max_failures),
    taskIds: Array.isArray(obj.task_ids) ? obj.task_ids.filter((x): x is string => typeof x === 'string') : [],
  }
}

// Needs a human decision, not just machine work.
export function isGateBlocked(stage: Pick<Stage, 'status' | 'awaitingAssistantsBlocked' | 'preCompletionBlocked'>): boolean {
  if (stage.status === 'awaiting_assistants') return stage.awaitingAssistantsBlocked === true
  if (stage.status === 'awaiting_pre_completion') return stage.preCompletionBlocked === true
  return false
}

// RFC3339 UTC. until: когда продолжит афм, resetAt: сброс у провайдера. pauseReason пуст при ручной паузе и ожидании.
export const QUOTA_SOURCES = ['structured', 'text', 'probe', 'provider_hold'] as const
export const QUOTA_PAUSE_REASONS = ['exceeds_max_wait', 'no_reset', 'max_waits'] as const
export type StageQuota = {
  provider: string
  window: string
  source: (typeof QUOTA_SOURCES)[number]
  until: string
  resetAt: string
  pauseReason: (typeof QUOTA_PAUSE_REASONS)[number] | ''
}

// Без provider бесполезен; неизвестные enum'ы заменяются безопасными.
export function parseStageQuota(raw: unknown): StageQuota | undefined {
  if (raw === null || typeof raw !== 'object') return undefined
  const obj = raw as Record<string, unknown>
  if (typeof obj.provider !== 'string' || obj.provider === '') return undefined
  const source = (QUOTA_SOURCES as readonly unknown[]).includes(obj.source) ? (obj.source as StageQuota['source']) : 'text'
  const pauseReason = (QUOTA_PAUSE_REASONS as readonly unknown[]).includes(obj.pause_reason)
    ? (obj.pause_reason as StageQuota['pauseReason'])
    : ''
  return {
    provider: obj.provider,
    window: typeof obj.window === 'string' ? obj.window : '',
    source,
    until: typeof obj.until === 'string' ? obj.until : '',
    resetAt: typeof obj.reset_at === 'string' ? obj.reset_at : '',
    pauseReason,
  }
}

// insufficient_quota: пополнение автоматически не ждётся.
export function quotaTitle(quota: StageQuota | undefined): string {
  return quota?.pauseReason === 'no_reset' ? 'Quota exhausted' : 'Usage limit'
}

export const STAGE_TIME_KINDS = ['work', 'approval', 'helpers', 'backoff', 'scheduling', 'paused'] as const
export type StageTimeKind = (typeof STAGE_TIME_KINDS)[number]

// ms только у стартовавшей с полными данными; open дополняет клиент. complete=false: сумм нет, нуль не выдумываем.
export type StageTiming = {
  started: boolean
  complete: boolean
  ms?: Record<StageTimeKind, number>
  open?: { kind: StageTimeKind; sinceMs: number }
}

// Сломанная форма это undefined; стартовавшая без числовых сумм неполная.
export function parseStageTiming(raw: unknown): StageTiming | undefined {
  if (raw === null || typeof raw !== 'object') return undefined
  const obj = raw as Record<string, unknown>
  if (typeof obj.started !== 'boolean' || typeof obj.complete !== 'boolean') return undefined
  if (!obj.started) return { started: false, complete: obj.complete }
  if (!obj.complete) return { started: true, complete: false }

  const ms = {} as Record<StageTimeKind, number>
  for (const kind of STAGE_TIME_KINDS) {
    const value = obj[`${kind}_ms`]
    if (typeof value !== 'number' || !Number.isFinite(value) || value < 0) return { started: true, complete: false }
    ms[kind] = value
  }
  return { started: true, complete: true, ms, open: parseStageTimeOpen(obj.open) }
}

function parseStageTimeOpen(raw: unknown): StageTiming['open'] {
  if (raw === null || typeof raw !== 'object') return undefined
  const obj = raw as Record<string, unknown>
  const kind = (STAGE_TIME_KINDS as readonly unknown[]).includes(obj.kind) ? (obj.kind as StageTimeKind) : null
  const sinceMs = typeof obj.since === 'string' ? Date.parse(obj.since) : NaN
  if (kind === null || Number.isNaN(sinceMs)) return undefined
  return { kind, sinceMs }
}

// verify_result даёт verdict, иначе 'error'.
export type StageVerify = {
  step: number
  command: string
  // All absent for a legacy run or an older server.
  kind?: string
  name?: string
  commandName?: string
  phase: 'running' | 'pass' | 'accepted_stalemate' | 'needs_changes' | 'inconclusive' | 'error'
}

export const STAGE_STATUS_LABELS: Record<StageStatus, string> = {
  pending: 'Pending',
  planning: 'Planning',
  awaiting_approval: 'Awaiting approval',
  revising: 'Revising',
  ready: 'Ready',
  running: 'Running',
  done: 'Done',
  failed: 'Failed',
  retrying: 'Retrying',
  paused: 'Paused',
  awaiting_user_input: 'Awaiting reply',
  hook_failed: 'Hook failed',
  // Помощник ещё работает или нужен человек: различает awaitingAssistantsBlocked.
  awaiting_assistants: 'Awaiting helpers',
  // Machine work unless preCompletionBlocked.
  awaiting_pre_completion: 'Pre-completion review',
  // Resumes when the colleague replies, not a human decision.
  awaiting_peer: 'Awaiting colleague',
  // Машинное ожидание, не решение человека.
  awaiting_quota: 'Usage limit',
}

// В работе либо ждёт решения человека.
export const ACTIVE_STAGE_STATUSES: ReadonlySet<StageStatus> = new Set([
  'running',
  'planning',
  'revising',
  'retrying',
  'paused',
  'awaiting_user_input',
  'awaiting_approval',
  'hook_failed',
  'awaiting_assistants',
  'awaiting_pre_completion',
  'awaiting_peer',
  'awaiting_quota',
])


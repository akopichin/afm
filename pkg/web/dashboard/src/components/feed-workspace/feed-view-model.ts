import type { AfmEvent, StageStatus } from '../../types'
import type { MeshMessage } from '../../api/mesh-client'
import { stepTooltip, type ExecutorLabel } from '../../lib/executor-label'
import { presentVerifyStep } from '../../lib/verify-step'
import { NO_SCOPE_NAMES, noticeText, type BudgetScopeNames } from '../../lib/budget-format'
import { parseBudgetNotice } from '../../types/budget'

// Семантическая презентация ленты: каждое РЕАЛЬНОЕ событие из events.jsonl превращается в FeedItem с
// ролью, тоном и текстом.

export type FeedActor = 'agent' | 'user' | 'system'
export type FeedTone = 'neutral' | 'success' | 'warning' | 'danger' | 'accent'
export type FeedItemKind = 'tool' | 'script' | 'status' | 'success' | 'message' | 'dialog'

export type FeedItem = {
  key: string
  stageId: string
  actor: FeedActor
  authorLabel?: string
  side: 'left' | 'right' // user → right, agent/system → left
  tone: FeedTone
  kind: FeedItemKind
  text: string
  gap: string // статичная длительность: разница с предыдущим событием ленты
  ts: number // время события (ms; NaN — нет валидного timestamp), для слияния с беседами стадии
  firstEvent?: boolean // только первая отображаемая запись ленты; 0s бывает и у последующих событий
  mono: boolean // tool/script/auto-answer — компактная mono-строка dialog_question/dialog_answer: координаты вопроса
  // диалога для последующего перехода к нему.
  phase?: string
  id?: string
  navigable?: boolean
  // markdown — рендерить text как markdown, а не как сырую строку. Выставляется ТОЛЬКО для нарратива
  // агента (agent_action tool="text"): источник события знает его семантику.
  markdown?: boolean
  // reportVerificationId — id verify-прохода, только у verify_result-строк, для которых событие несло
  // непустой report_path.
  reportVerificationId?: string
  // meshMessageId — a discussion_message row's message id: the row is dropped where the same post is shown as
  // its mirrored conversation bubble (buildFeedTimeline), so the post is not shown twice.
  meshMessageId?: string
  // title — the row's technical details (a Verify step's number and raw command). executor — a named AI step's
  // executor, shown as a badge beside the text.
  title?: string
  executor?: ExecutorLabel
  // budgetScope — область budget_*-notice; budgetEditable — у notice есть кнопка «Edit budget» (предупреждение и лимит).
  budgetScope?: string
  budgetEditable?: boolean
}

// FeedGroup — последовательные items одной стороны и стадии, слитые визуально в
// один «пузырь» с общей шапкой (стадия + актор). Группировка чисто визуальная.
export type FeedGroup = {
  key: string
  side: 'left' | 'right'
  stageId: string
  actor: FeedActor
  authorLabel?: string
  items: FeedItem[]
}

function statusTone(status: string): FeedTone {
  switch (status as StageStatus) {
    case 'done':
    case 'ready':
      return 'success'
    case 'failed':
    case 'hook_failed':
      return 'danger'
    case 'retrying':
    case 'paused':
    case 'awaiting_quota':
    case 'awaiting_pre_completion':
      return 'warning'
    case 'awaiting_approval':
    case 'awaiting_user_input':
      return 'accent'
    default:
      return 'neutral'
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object'
}

function str(value: unknown): string {
  if (typeof value === 'string') return value
  if (value === null || value === undefined) return ''
  return String(value)
}

function extractStatusString(data: unknown): string {
  if (typeof data === 'string') return data
  if (isRecord(data) && typeof data.status === 'string') return data.status
  return ''
}

// codeFence uses max(3, longestBacktickRun + 1) so untrusted stderr cannot close its Markdown block.
function codeFence(content: string): string {
  const runs = content.match(/`+/g)
  const longest = runs === null ? 0 : Math.max(...runs.map((r) => r.length))
  return '`'.repeat(Math.max(3, longest + 1))
}

// neutralizeMarkers inserts a zero-width space after '[AFM' so untrusted stderr cannot trigger image/file
// fetches.
function neutralizeMarkers(s: string): string {
  return s.replaceAll('[AFM image:', '[AFM​ image:').replaceAll('[AFM file:', '[AFM​ file:')
}

type Mapped = {
  actor: FeedActor
  tone: FeedTone
  kind: FeedItemKind
  text: string
  mono: boolean
  phase?: string
  id?: string
  navigable?: boolean
  markdown?: boolean
  reportVerificationId?: string
  // dedupeId — переопределяет стандартный ключ дедупликации там, где событие несёт свой собственный
  // стабильный идентификатор надёжнее timestamp.
  dedupeId?: string
  meshMessageId?: string
  title?: string
  executor?: ExecutorLabel
  budgetScope?: string
  budgetEditable?: boolean
  // once — событие-эпизод: повтор того же dedupeId (история и WS отдали одну копию) не получает второй строки.
  once?: boolean
}

// preCompletionDecisionRow — the tone and text of a round's decision; an unknown decision stays readable.
function preCompletionDecisionRow(decision: string, obj: Record<string, unknown>): Pick<Mapped, 'tone' | 'text'> {
  const reason = str(obj.reason)
  switch (decision) {
    case 'verify':
      return { tone: 'success', text: 'Pre-completion review accepted, verify next' }
    case 'correct':
      return { tone: 'warning', text: `Pre-completion review requested changes · correction ${str(obj.correction_count)} sent to the stage agent · ${str(obj.feedback)}` }
    case 'fail':
      return { tone: 'danger', text: `Pre-completion review: correction budget spent · stage failed${reason !== '' ? `: ${reason}` : ''}` }
    case 'needs_decision':
      return { tone: 'warning', text: `Pre-completion review needs your decision${reason !== '' ? `: ${reason}` : ''}` }
    default:
      return { tone: 'neutral', text: `Pre-completion review decision: ${decision}` }
  }
}

// mapEvent — единственная точка соответствия «тип события → презентация».
// null — событие сознательно не рендерится в ленте (см. ask_user/user_answered ниже).
function mapEvent(event: AfmEvent, unknownPrefix: string | undefined, budgetNames: BudgetScopeNames): Mapped | null {
  const data = event.payload
  const obj = isRecord(data) ? data : {}

  switch (event.type) {
    case 'stage_status_changed': {
      const s = extractStatusString(data)
      return { actor: 'system', tone: statusTone(s), kind: 'status', text: `→ ${s}`, mono: false }
    }
    case 'agent_completed':
      return { actor: 'agent', tone: 'success', kind: 'success', text: `agent ${str(data)} completed`, mono: false }
    case 'agent_action': {
      const tool = str(obj.tool)
      const detail = str(obj.detail)
      // Нарратив агента — чистая проза без "text:"-префикса и без mono: это сообщение агента, а не вызов
      // инструмента.
      if (tool === 'text') {
        return { actor: 'agent', tone: 'neutral', kind: 'message', text: detail, mono: false, markdown: true }
      }
      return { actor: 'agent', tone: 'neutral', kind: 'tool', text: `${tool}${detail !== '' ? `: ${detail}` : ''}`, mono: true }
    }
    case 'script_output': {
      // stream различает stdout/stderr: stderr — тревожная mono-строка, как и обычный tool-вызов, но с
      // явной пометкой ":stderr", чтобы отличить от stdout в общей ленте script-стадии.
      const stream = str(obj.stream)
      if (stream === 'stderr') {
        return { actor: 'agent', tone: 'warning', kind: 'script', text: `[${str(obj.hook)}:stderr] ${str(obj.line)}`, mono: true }
      }
      return { actor: 'agent', tone: 'neutral', kind: 'script', text: `[${str(obj.hook)}] ${str(obj.line)}`, mono: true }
    }
    case 'script_failed': {
      // Итоговый сбой script-стадии: error — короткая причина, stderr_tail — хвост stderr для диагностики.
      const error = neutralizeMarkers(str(obj.error))
      const tail = neutralizeMarkers(str(obj.stderr_tail))
      const fence = codeFence(tail)
      return {
        actor: 'system',
        tone: 'danger',
        kind: 'status',
        markdown: true,
        mono: false,
        text: tail !== '' ? `**script failed:** ${error}\n\n${fence}\n${tail}\n${fence}` : `**script failed:** ${error}`,
      }
    }
    case 'hook_failed': {
      // stderr_tail: фенс-код-блок только когда хвост реально есть; без хвоста — прежняя plain-строка БЕЗ
      // markdown-рендера.
      const error = neutralizeMarkers(str(obj.error))
      const tail = neutralizeMarkers(str(obj.stderr_tail))
      const base = `${str(obj.hook)}-hook failed: ${error}`
      if (tail === '') {
        return { actor: 'system', tone: 'danger', kind: 'status', text: base, mono: false }
      }
      const fence = codeFence(tail)
      return {
        actor: 'system',
        tone: 'danger',
        kind: 'status',
        markdown: true,
        mono: false,
        text: `${base}\n\n${fence}\n${tail}\n${fence}`,
      }
    }
    case 'hook_resolved':
      return { actor: 'system', tone: 'success', kind: 'status', text: `${str(obj.hook)}-hook ${str(obj.resolution)}`, mono: false }
    case 'lifecycle_hook_failed':
      // Финальный сбой lifecycle хука — чисто информационное предупреждение: FSM/стадию/ран оно не
      // трогает, поэтому tone 'warning', а не 'danger', как у блокирующего hook_failed выше.
      return { actor: 'system', tone: 'warning', kind: 'status', text: `lifecycle hook ${str(obj.hook_id)} failed: ${str(obj.error)}`, mono: false }
    case 'quota_wait':
    case 'quota_reset':
    case 'quota_warning':
      return mapQuotaNotice(event.type, obj)
    case 'budget_warning':
    case 'budget_limit_reached':
    case 'budget_updated':
    case 'budget_resumed':
      return mapBudgetNotice(event.type, data, budgetNames)
    case 'team_warning':
      // The flow's team: declaration could not be applied as written for one member (a durable run-level notice,
      // pkg/orchestrator/team.go) — the run goes on, so a warning, not an error.
      return { actor: 'system', tone: 'warning', kind: 'status', text: `team member ${str(obj.member_id)}: ${str(obj.message)}`, mono: false }
    case 'stage_pack_changed':
      // afm continued the run on a pack stage that changed since it started; the whole sentence comes from afm.
      return { actor: 'system', tone: 'warning', kind: 'status', text: str(obj.message), mono: false }
    case 'verify_started':
    case 'verify_result':
    case 'verify_retry':
    case 'verify_tree_modified':
      // Verify-события наблюдательные: рендерятся строкой в ленте (mapVerifyEvent), но не меняют FSM-статус стадии.
      return mapVerifyEvent(event.type, obj, unknownPrefix)
    case 'approved':
      return { actor: 'user', tone: 'success', kind: 'message', text: 'approved', mono: false }
    case 'revised':
      return { actor: 'user', tone: 'warning', kind: 'message', text: `revisions: ${str(data)}`, mono: false }
    case 'retry_scheduled':
      return { actor: 'system', tone: 'warning', kind: 'status', text: `retry: ${str(data)}`, mono: false }
    case 'retry_exhausted':
      return { actor: 'system', tone: 'danger', kind: 'status', text: 'no retries left', mono: false }
    case 'manual_retry':
      return { actor: 'system', tone: 'warning', kind: 'status', text: 'manual retry', mono: false }
    case 'ask_user':
    case 'user_answered':
      // Вытеснены dialog_question/dialog_answer (несут реальный текст вопроса/ ответа) — эти события
      // больше не рендерим, чтобы не дублировать их пустой заглушкой в ленте.
      return null
    case 'dialog_question': {
      const title = str(obj.title)
      return {
        actor: 'agent',
        tone: 'accent',
        kind: 'dialog',
        text: title !== '' ? title : 'question',
        mono: false,
        navigable: true,
        phase: str(obj.phase),
        id: str(obj.id),
      }
    }
    case 'dialog_answer': {
      const title = str(obj.title)
      return {
        actor: 'user',
        tone: 'accent',
        kind: 'message',
        text: title !== '' ? title : 'reply',
        mono: false,
        navigable: true,
        phase: str(obj.phase),
        id: str(obj.id),
      }
    }
    case 'agent_note':
      // Заметка агенту — справа своим текстом, как ответ на вопрос, но НЕ кликабельна: это доставленный
      // юзером текст, а не переход к диалогу.
      return { actor: 'user', tone: 'neutral', kind: 'message', text: str(obj.text), mono: false }
    case 'auto_answered': {
      // Реальный авто-ответ на вопрос диалога несёт dialog:true. Текст несёт сам ответ, чтобы строку можно
      // было отличить от вопроса.
      if (obj.dialog === true) {
        const answer = str(obj.answer)
        const title = str(obj.question_title)
        const body = answer !== '' ? answer : title !== '' ? title : 'auto-answered'
        return {
          actor: 'system',
          tone: 'accent',
          kind: 'dialog',
          text: `⚙ ${body}`,
          mono: false,
          navigable: true,
          phase: str(obj.phase),
          id: str(obj.id),
        }
      }
      // Legacy/repair авто-ответ (без dialog-флага, напр. "⚙️ …"-прогресс
      // ремонта битого question.json) — прежняя не навигируемая mono-строка.
      return { actor: 'system', tone: 'neutral', kind: 'dialog', text: `auto-answered ${str(obj.id)}: ${str(obj.answer)}`, mono: true }
    }
    case 'helper_result_repaired': {
      // A helper answer needed mechanical repair (markdown fence/surrounding prose) before it could be
      // strictly decoded — observational only, the task's own verdict is unaffected.
      const taskId = str(obj.task_id)
      return {
        actor: 'system',
        tone: 'warning',
        kind: 'status',
        text: `Helper task ${taskId}'s answer needed mechanical repair`,
        mono: false,
        dedupeId: `helper:${taskId}:repaired`,
      }
    }
    case 'pre_completion_round': {
      const round = str(obj.round)
      const helpers = Array.isArray(obj.tasks) ? obj.tasks.length : 0
      const text = `Pre-completion review ${round} started · ${helpers} ${helpers === 1 ? 'helper' : 'helpers'}`
      return { actor: 'system', tone: 'neutral', kind: 'status', text, mono: false, dedupeId: `pre-completion:${round}:opened`, once: true }
    }
    case 'pre_completion_decision': {
      const round = str(obj.round)
      const decision = str(obj.decision)
      return { ...preCompletionDecisionRow(decision, obj), actor: 'system', kind: 'status', mono: false, dedupeId: `pre-completion:${round}:${decision}`, once: true }
    }
    case 'helper_tree_modified': {
      // The working tree changed while a helper's turn ran — observational only. Anybody may have changed it
      // (the stage agent works in the same tree), so the line says when, not who.
      const agent = str(obj.agent) !== '' ? str(obj.agent) : str(obj.task_id)
      return { actor: 'system', tone: 'warning', kind: 'status', text: `The working tree changed during ${agent}'s turn`, mono: false }
    }
    case 'context_warning':
      return { actor: 'system', tone: 'warning', kind: 'status', text: `context warning: ${str(data)}`, mono: false }
    case 'mesh_participant':
      // Agent Mesh (T7.2): a participant (stage/helper/user/side-agent) became a member of the mesh roster —
      // observational only, fires every time a thread opens naming them, not just on first add.
      return { actor: 'system', tone: 'neutral', kind: 'status', text: `${str(obj.participant_id)} joined the mesh`, mono: false }
    case 'mesh_thread': {
      // Legacy opening notices have a title (possibly empty) and no action marker.
      if (str(obj.status) === 'closed') {
        return { actor: 'system', tone: 'neutral', kind: 'status', text: `thread ${str(obj.thread_id)} closed`, mono: false }
      }
      if (str(obj.action) === 'title_updated') {
        const title = str(obj.title)
        const text = title !== '' ? `thread ${str(obj.thread_id)} renamed: ${title}` : `thread ${str(obj.thread_id)} title cleared`
        return { actor: 'system', tone: 'neutral', kind: 'status', text, mono: false }
      }
      const title = str(obj.title)
      const text = title !== '' ? `thread opened: ${title}` : `thread ${str(obj.thread_id)} opened`
      return { actor: 'system', tone: 'neutral', kind: 'status', text, mono: false }
    }
    case 'mesh_message': {
      // sender_id is the fixed human participant id ("user") for a human-authored message — everything else
      // (a stage, a helper, a side agent) renders on the agent side, same convention as agent_action/agent_note.
      const senderId = str(obj.sender_id)
      const actor: FeedActor = senderId === 'user' ? 'user' : 'agent'
      return {
        actor,
        tone: 'neutral',
        kind: 'message',
        text: `${senderId} sent a ${str(obj.kind)} in thread ${str(obj.thread_id)}`,
        mono: false,
        dedupeId: `mesh:message:${str(obj.message_id)}`,
      }
    }
    case 'mesh_receipt': {
      // Delivery and terminal undeliverable notices share this event type. A receipt can re-fire for the
      // same (message, recipient) pair on retry, hence the composite dedupeId instead of timestamp.
      const status = str(obj.status)
      const text =
        status === 'acknowledged'
          ? `${str(obj.participant_id)} acknowledged message ${str(obj.message_id)}`
          : status === 'delivered'
            ? `message ${str(obj.message_id)} delivered to ${str(obj.participant_id)}`
            : `message ${str(obj.message_id)} ${status} for ${str(obj.participant_id)}`
      return {
        actor: 'system',
        tone: status === 'undeliverable' ? 'warning' : 'neutral',
        kind: 'status',
        text,
        mono: false,
        dedupeId: `mesh:receipt:${str(obj.message_id)}:${str(obj.participant_id)}:${status}`,
      }
    }
    case 'mesh_wait': {
      // Registration carries waiter_id (no status yet); resolution/cancellation carries status (agentcomm
      // WaitReady "ready" or WaitCancelled "cancelled") and no waiter_id.
      if (obj.waiter_id !== undefined) {
        return { actor: 'system', tone: 'neutral', kind: 'status', text: `${str(obj.waiter_id)} is waiting`, mono: false }
      }
      const status = str(obj.status)
      const tone: FeedTone = status === 'cancelled' ? 'warning' : 'neutral'
      const outcome = status === 'ready' ? 'resolved' : status
      return { actor: 'system', tone, kind: 'status', text: `wait ${str(obj.wait_id)} ${outcome}`, mono: false }
    }
    case 'discussion_message': {
      // A post in the stage's conversation with its agent. The stage feed shows it as a conversation bubble (its
      // mesh mirror, or the post itself from the stage's log) and drops this row then (buildFeedTimeline); the
      // row stays in read-only activity views and before the stage's log was read.
      const author = str(obj.author_kind) === 'human' ? 'You' : str(obj.author_id)
      const messageId = str(obj.message_id)
      return {
        actor: 'system',
        tone: 'neutral',
        kind: 'status',
        text: `${author} posted in the stage conversation`,
        mono: false,
        dedupeId: `discussion:${messageId}`,
        meshMessageId: messageId,
      }
    }
    case 'mesh_board':
      // Publish() payload: key, author_id, status — a free-form board status string (e.g. "ready").
      return {
        actor: 'system',
        tone: 'neutral',
        kind: 'status',
        text: `${str(obj.author_id)} published ${str(obj.key)}: ${str(obj.status)}`,
        mono: false,
      }
    default:
      return { actor: 'system', tone: 'neutral', kind: 'status', text: event.type, mono: false }
  }
}

// formatUtcMinute — «2026-10-23 17:02 UTC»: лента не знает зону хоста, поэтому время в notice подписано явной
// зоной, а не серверным «HH:MM». Невалидное значение — пустая строка (времени нет).
function formatUtcMinute(iso: string): string {
  const date = new Date(iso)
  return iso !== '' && Number.isFinite(date.getTime()) ? `${date.toISOString().slice(0, 16).replace('T', ' ')} UTC` : ''
}

// quotaWaitFallback — текст quota_wait, когда сервер не прислал message. Неожидаемый лимит (pause_reason) —
// это пауза, а не ожидание: до reset_at афм сам не продолжит.
function quotaWaitFallback(obj: Record<string, unknown>): string {
  switch (str(obj.pause_reason)) {
    case 'exceeds_max_wait': {
      const resetAt = formatUtcMinute(str(obj.reset_at))
      return `reset${resetAt !== '' ? ` at ${resetAt}` : ''} is later than max_wait; paused`
    }
    case 'no_reset':
      return 'no reset time to wait for; paused'
    case 'max_waits':
      return 'too many consecutive refusals; paused'
  }
  const until = formatUtcMinute(str(obj.until))
  if (until === '') return 'reset time unknown'
  return str(obj.source) === 'probe' ? `next check at ${until}` : `waiting until ${until}`
}

// mapQuotaNotice — notices ожидания лимита подписки (quota_wait/quota_reset/quota_warning). Текст целиком
// строит сервер (data.message, время в явном UTC; тот же текст у lifecycle-хуков и `afm check`) — здесь он
// показывается как есть, без второго префикса; fallback нужен только когда message нет. У helper-notice вместо
// stage_id — task_id, поэтому задача называется явно.
function mapQuotaNotice(type: 'quota_wait' | 'quota_reset' | 'quota_warning', obj: Record<string, unknown>): Mapped {
  const scope = [str(obj.provider), str(obj.window)].filter((part) => part !== '').join(', ')
  const subject = scope !== '' ? ` (${scope})` : ''
  const taskId = str(obj.stage_id) === '' ? str(obj.task_id) : ''
  const lead = (text: string) => (taskId !== '' ? `Helper task ${taskId}: ${text.charAt(0).toLowerCase()}${text.slice(1)}` : text)

  const message = str(obj.message)
  const fallback = {
    quota_wait: `Usage limit reached${subject} — ${quotaWaitFallback(obj)}`,
    quota_reset: `Usage limit${subject}: the wait is over`,
    quota_warning: `Usage limit${subject}: the provider says the limit is close`,
  }[type]
  const tone = type === 'quota_reset' ? 'neutral' : 'warning'
  return { actor: 'system', tone, kind: 'status', text: lead(message !== '' ? message : fallback), mono: false }
}

// mapBudgetNotice — notices бюджета: предупреждение и лимит несут кнопку редактирования, изменение и продолжение — нет.
// Один notice на порог, метрику и ревизию: ключ строки переживает reload-replay.
function mapBudgetNotice(type: string, data: unknown, names: BudgetScopeNames): Mapped | null {
  const notice = parseBudgetNotice(type, data)
  if (notice === null) return null
  const { text, tone, editable } = noticeText(notice, names)
  const episode = notice.kind === 'warning' || notice.kind === 'limit_reached'
  return {
    actor: 'system',
    tone,
    kind: 'status',
    text,
    mono: false,
    dedupeId: episode ? `budget:${notice.kind}:${notice.scope}:${notice.metric ?? ''}:${notice.revision}` : undefined,
    once: episode,
    budgetScope: notice.scope,
    budgetEditable: editable,
  }
}

// mapVerifyEvent — презентация AI-verify наблюдательных событий. Именованный шаг показывается своим именем
// (у AI-шага исполнитель — отдельным бейджем), безымянный — как раньше: с номером и командой/исполнителем.
function mapVerifyEvent(
  type: 'verify_started' | 'verify_result' | 'verify_retry' | 'verify_tree_modified',
  obj: Record<string, unknown>,
  unknownPrefix: string | undefined,
): Mapped {
  const step = typeof obj.step === 'number' ? obj.step : Number(str(obj.step))
  const verificationId = str(obj.verification_id)
  const dedupeId = `verify:${verificationId}:${step}:${type}`
  const { subject, named, executor } = presentVerifyStep(
    { step, command: str(obj.command), kind: str(obj.kind), name: str(obj.name), commandName: str(obj.command_name) },
    unknownPrefix,
  )
  // The number moves into the tooltip for a named step; an unnamed one keeps it in the text.
  const stepTag = named ? '' : ` (step ${step})`
  const row = (tone: FeedTone, kind: FeedItemKind, text: string, extra: Partial<Mapped> = {}): Mapped => ({
    actor: 'system',
    tone,
    kind,
    text,
    mono: false,
    dedupeId,
    title: stepTooltip(step, str(obj.command)),
    executor: named && executor !== null && executor.label !== '' ? executor : undefined,
    ...extra,
  })

  if (type === 'verify_started') {
    return row('neutral', 'status', named ? subject : `Verify step ${step} · ${subject}`)
  }

  if (type === 'verify_retry') {
    // Транзиентный инфра-сбой verify-процесса, повторяемый после backoff: attempt нумерует повторную
    // попытку запуска; dedupeId несёт attempt, чтобы разные попытки были отдельными строками, а повтор
    // одной — не дублировался при reload-replay.
    const attempt = typeof obj.attempt === 'number' ? obj.attempt : Number(str(obj.attempt))
    return row('warning', 'status', `Verify retry ${attempt}${stepTag} · ${subject}: ${str(obj.reason)}`, {
      dedupeId: `verify:${verificationId}:${step}:retry:${attempt}`,
    })
  }

  if (type === 'verify_tree_modified') {
    // Ридонли-верифаер изменил рабочее дерево — это сбой изоляции самого верификатора, не вердикт по коду
    // автора; в отличие от retry здесь нет поля вроде attempt, различающего повторы, поэтому suffix —
    // фиксированный короткий `tree-modified` вместо `type`, просто для читаемости ключа.
    return row('warning', 'status', `${named ? 'Verify' : `Verify step ${step}`} · ${subject} modified the working tree (verifier must be read-only)`, {
      dedupeId: `verify:${verificationId}:${step}:tree-modified`,
    })
  }

  const reason = str(obj.reason)
  const verdict = str(obj.verdict)
  const execError = str(obj.exec_error)
  const reportVerificationId = str(obj.report_path) !== '' ? verificationId : undefined
  const outcome = (label: string): string => `${label}${stepTag} · ${subject}: ${reason}`

  if (verdict === 'pass') {
    return row('success', 'success', outcome('Verify passed'), { reportVerificationId })
  }
  if (verdict === 'accepted_stalemate') {
    // Синтезированный afm вердикт: стадия принята, потому что автор перестал менять дерево в ответ на
    // повторные отклонения.
    return row('success', 'success', outcome('Verify accepted'))
  }
  if (verdict === 'needs_changes') {
    return row('warning', 'status', outcome('Verify needs changes'), { reportVerificationId })
  }
  if (verdict === 'inconclusive') {
    return row('warning', 'status', outcome('Verify inconclusive'))
  }
  if (execError === 'interrupted') {
    return row('danger', 'status', outcome('Verify interrupted'))
  }
  // "exec_failure" или неизвестное значение — тоже ошибка ИСПОЛНЕНИЯ, не
  // рейтинг кода: тот же тон, тот же текстовый регистр.
  return row('danger', 'status', outcome('Verify execution error'))
}

// Статичная длительность строки: разница между этим событием и предыдущим в ленте по порядку отображения.
// Нет предыдущего — 0s; невалидный timestamp текущего события — em dash.
export function formatEventGap(tsMs: number, prevTsMs: number): string {
  if (!Number.isFinite(tsMs)) return '—'
  if (!Number.isFinite(prevTsMs)) return '0s'
  const diffSec = Math.max(0, Math.floor((tsMs - prevTsMs) / 1000))
  if (diffSec < 60) return `${diffSec}s`
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)}m`
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)}h`
  return `${Math.floor(diffSec / 86400)}d`
}

// itemKeyBase — ключ события без суффикса повтора: у live-события без seq это номер приёма, а не позиция, которая
// сдвигается при вытеснении головы ленты.
function itemKeyBase(event: AfmEvent, dedupeId: string | undefined): string {
  if (event.seq !== undefined) return `seq:${event.seq}`
  if (dedupeId !== undefined) return dedupeId
  if (event.receipt !== undefined) return `live:${event.receipt}`
  return `${event.timestamp}|${event.type}|${event.stageId}`
}

// toFeedItems — события → FeedItem[] с уникальными стабильными ключами.
export function toFeedItems(events: AfmEvent[], unknownPrefix?: string, budgetNames: BudgetScopeNames = NO_SCOPE_NAMES): FeedItem[] {
  const counts = new Map<string, number>()
  const seenOnce = new Set<string>()
  const items: FeedItem[] = []

  events.forEach((event) => {
    const m = mapEvent(event, unknownPrefix, budgetNames)
    if (m === null) return // ask_user/user_answered — не рендерим (см. mapEvent)

    const base = itemKeyBase(event, m.dedupeId)
    if (m.once === true) {
      if (seenOnce.has(base)) return
      seenOnce.add(base)
    }
    const n = counts.get(base) ?? 0
    counts.set(base, n + 1)
    const key = n === 0 ? base : `${base}#${n}`

    const ts = Date.parse(event.timestamp)
    const prevTs = items[items.length - 1]?.ts ?? NaN
    items.push({
      key,
      stageId: event.stageId,
      actor: m.actor,
      side: m.actor === 'user' ? 'right' : 'left',
      tone: m.tone,
      kind: m.kind,
      text: m.text,
      gap: formatEventGap(ts, prevTs),
      ts,
      firstEvent: items.length === 0,
      mono: m.mono,
      phase: m.phase,
      id: m.id,
      navigable: m.navigable,
      markdown: m.markdown,
      reportVerificationId: m.reportVerificationId,
      meshMessageId: m.meshMessageId,
      title: m.title,
      executor: m.executor,
      budgetScope: m.budgetScope,
      budgetEditable: m.budgetEditable,
    })
  })

  return items
}

// isAgentMessage — нарратив агента (markdown-сообщение): у каждого своя строка автора.
function isAgentMessage(item: FeedItem): boolean {
  return item.actor === 'agent' && item.kind === 'message' && item.markdown === true
}

// groupFeedItems сливает подряд идущие items одной стороны и стадии в один FeedGroup. Разрыв (новый
// пузырь) — при смене стороны/стадии/актора и перед каждым новым сообщением агента.
export function groupFeedItems(items: FeedItem[]): FeedGroup[] {
  const groups: FeedGroup[] = []
  for (const item of items) {
    const last = groups[groups.length - 1]
    if (last && !isAgentMessage(item) && last.side === item.side && last.stageId === item.stageId && last.actor === item.actor && last.authorLabel === item.authorLabel) {
      last.items.push(item)
    } else {
      groups.push({ key: item.key, side: item.side, stageId: item.stageId, actor: item.actor, authorLabel: item.authorLabel, items: [item] })
    }
  }
  return groups
}

// FeedRow — строка пузыря: обычный item или подряд идущие вызовы инструментов, свёрнутые в одну полосу.
export type FeedRow = { kind: 'item'; item: FeedItem } | { kind: 'tools'; key: string; items: FeedItem[] }

// groupToolRuns сворачивает подряд идущие tool-items пузыря в один ряд. Любой другой item разрывает серию;
// ключ серии — ключ её первого вызова, поэтому дозапись нового вызова не пересоздаёт уже показанный ряд.
export function groupToolRuns(items: FeedItem[]): FeedRow[] {
  const rows: FeedRow[] = []
  for (const item of items) {
    const last = rows[rows.length - 1]
    if (item.kind !== 'tool') {
      rows.push({ kind: 'item', item })
    } else if (last?.kind === 'tools') {
      last.items.push(item)
    } else {
      rows.push({ kind: 'tools', key: `tools:${item.key}`, items: [item] })
    }
  }
  return rows
}

// toolCall разбирает text tool-item «name: detail» (его строят и лента стадии, и лента side-agent).
export function toolCall(item: FeedItem): { name: string; detail: string } {
  const split = item.text.indexOf(': ')
  return split < 0 ? { name: item.text, detail: '' } : { name: item.text.slice(0, split), detail: item.text.slice(split + 2) }
}

const MAX_SUMMARY_TOOL_NAMES = 4

// toolRunSummary — подпись свёрнутой серии: число вызовов, его слово («tool calls») и перечень различных имён
// инструментов. Число отдельно, чтобы его можно было анимировать.
export function toolRunSummary(items: FeedItem[]): { count: number; label: string; names: string } {
  const distinct = [...new Set(items.map((item) => toolCall(item).name.toLowerCase()).filter((name) => name !== ''))]
  const shown = distinct.slice(0, MAX_SUMMARY_TOOL_NAMES).join(', ')
  return {
    count: items.length,
    label: items.length === 1 ? 'tool call' : 'tool calls',
    names: distinct.length > MAX_SUMMARY_TOOL_NAMES ? `${shown}…` : shown,
  }
}

// FeedFilter — фильтр ленты стадии: всё, только беседы, только работа автора (события стадии).
export type FeedFilter = 'all' | 'conversations' | 'author'

// FeedTimelineEntry — строка ленты стадии: пузырь событий автора или подряд идущие сообщения бесед.
export type FeedTimelineEntry =
  | { kind: 'group'; key: string; group: FeedGroup }
  | { kind: 'conversation'; key: string; messages: MeshMessage[] }

// isForYou — сообщение адресовано человеку: оно видно при любом фильтре.
export function isForYou(m: MeshMessage): boolean {
  return m.recipient_ids.includes('user')
}

// buildFeedTimeline сливает события стадии и сообщения её бесед по времени (при равенстве событие раньше) и
// применяет фильтр. Подряд идущие события группируются как обычно, подряд идущие сообщения — в один блок.
// Строка discussion_message, чей пост показан пузырём беседы, опускается: один пост — одна строка.
export function buildFeedTimeline(items: FeedItem[], messages: MeshMessage[], filter: FeedFilter): FeedTimelineEntry[] {
  const shownMessages = filter === 'author' ? messages.filter(isForYou) : messages
  const mirrored = new Set(shownMessages.map((m) => m.id))
  const shownItems = filter === 'conversations' ? [] : items.filter((it) => it.meshMessageId === undefined || !mirrored.has(it.meshMessageId))
  const entries: FeedTimelineEntry[] = []
  let run: FeedItem[] = []
  const flushItems = () => {
    for (const group of groupFeedItems(run)) entries.push({ kind: 'group', key: group.key, group })
    run = []
  }
  const pushMessage = (m: MeshMessage) => {
    flushItems()
    const last = entries[entries.length - 1]
    if (last?.kind === 'conversation') last.messages.push(m)
    else entries.push({ kind: 'conversation', key: `conversation:${m.id}`, messages: [m] })
  }
  let i = 0
  for (const m of shownMessages) {
    const ts = Date.parse(m.created_at)
    while (i < shownItems.length && !(ts < (shownItems[i] as FeedItem).ts)) run.push(shownItems[i++] as FeedItem)
    pushMessage(m)
  }
  run.push(...shownItems.slice(i))
  flushItems()
  return entries
}

// feedFilterCounts — how many rows each filter shows: counted from the timeline that filter builds, so a chip
// never promises more (or fewer) rows than the feed then shows.
export function feedFilterCounts(items: FeedItem[], messages: MeshMessage[]): Record<FeedFilter, number> {
  const count = (filter: FeedFilter) =>
    buildFeedTimeline(items, messages, filter).reduce((n, e) => n + (e.kind === 'group' ? e.group.items.length : e.messages.length), 0)
  return { all: count('all'), conversations: count('conversations'), author: count('author') }
}

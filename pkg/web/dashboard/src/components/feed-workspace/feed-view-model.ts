import type { AfmEvent, StageStatus } from '../../types'
import type { MeshMessage } from '../../api/mesh-client'
import { stepTooltip, type ExecutorLabel } from '../../lib/executor-label'
import { presentVerifyStep } from '../../lib/verify-step'
import { NO_SCOPE_NAMES, noticeText, type BudgetScopeNames } from '../../lib/budget-format'
import { parseBudgetNotice } from '../../types/budget'
import { actionId } from '../../hooks/use-event-feed'

// Каждое реальное событие из events.jsonl превращается в FeedItem.

export type FeedActor = 'agent' | 'user' | 'system'
export type FeedTone = 'neutral' | 'success' | 'warning' | 'danger' | 'accent'
export type FeedItemKind = 'tool' | 'script' | 'status' | 'success' | 'message' | 'dialog'

export type FeedItem = {
  key: string
  stageId: string
  actor: FeedActor
  authorLabel?: string
  side: 'left' | 'right'
  tone: FeedTone
  kind: FeedItemKind
  text: string
  gap: string // разница с предыдущим событием ленты
  ts: number // ms; NaN — нет валидного timestamp
  firstEvent?: boolean // только первая отображаемая запись; 0s бывает и у следующих
  mono: boolean // tool/script/auto-answer
  // Координаты вопроса диалога для перехода.
  phase?: string
  id?: string
  navigable?: boolean
  // Только для нарратива агента (agent_action tool="text").
  markdown?: boolean
  // Только у verify_result с непустым report_path.
  reportVerificationId?: string
  // The row is dropped where the same post shows as a conversation bubble.
  meshMessageId?: string
  // title: step number and raw command. executor: badge of a named AI step.
  title?: string
  executor?: ExecutorLabel
  // budgetEditable: у notice есть кнопка «Edit budget».
  budgetScope?: string
  budgetEditable?: boolean
}

// Группировка чисто визуальная.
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

// A longer fence, so untrusted stderr cannot close its Markdown block.
function codeFence(content: string): string {
  const runs = content.match(/`+/g)
  const longest = runs === null ? 0 : Math.max(...runs.map((r) => r.length))
  return '`'.repeat(Math.max(3, longest + 1))
}

// Zero-width space after '[AFM', so untrusted stderr cannot trigger image/file fetches.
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
  // Собственный стабильный идентификатор события надёжнее timestamp.
  dedupeId?: string
  meshMessageId?: string
  title?: string
  executor?: ExecutorLabel
  budgetScope?: string
  budgetEditable?: boolean
  // Событие-эпизод: копии из истории и WS дают одну строку.
  once?: boolean
}

// An unknown decision stays readable.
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

// null — событие намеренно не рендерится.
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
      // Это сообщение агента, а не вызов инструмента.
      if (tool === 'text') {
        return { actor: 'agent', tone: 'neutral', kind: 'message', text: detail, mono: false, markdown: true }
      }
      return { actor: 'agent', tone: 'neutral', kind: 'tool', text: `${tool}${detail !== '' ? `: ${detail}` : ''}`, mono: true }
    }
    case 'script_output': {
      // stderr помечается ":stderr".
      const stream = str(obj.stream)
      if (stream === 'stderr') {
        return { actor: 'agent', tone: 'warning', kind: 'script', text: `[${str(obj.hook)}:stderr] ${str(obj.line)}`, mono: true }
      }
      return { actor: 'agent', tone: 'neutral', kind: 'script', text: `[${str(obj.hook)}] ${str(obj.line)}`, mono: true }
    }
    case 'script_failed': {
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
      // Без stderr_tail — plain-строка без markdown.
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
      // Lifecycle-хук не трогает стадию и ран, поэтому warning, а не danger.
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
      // The run goes on, so a warning.
      return { actor: 'system', tone: 'warning', kind: 'status', text: `team member ${str(obj.member_id)}: ${str(obj.message)}`, mono: false }
    case 'stage_pack_changed':
      // The whole sentence comes from afm.
      return { actor: 'system', tone: 'warning', kind: 'status', text: str(obj.message), mono: false }
    case 'verify_started':
    case 'verify_result':
    case 'verify_retry':
    case 'verify_tree_modified':
      // Verify-события не меняют статус стадии.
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
      // dialog_question/dialog_answer несут реальный текст: пустые дубли не рендерим.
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
      // Не кликабельна: это доставленный текст, а не переход к диалогу.
      return { actor: 'user', tone: 'neutral', kind: 'message', text: str(obj.text), mono: false }
    case 'auto_answered': {
      // Реальный авто-ответ несёт dialog:true.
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
      // Авто-ответ без dialog-флага (например, прогресс ремонта question.json) не навигируем.
      return { actor: 'system', tone: 'neutral', kind: 'dialog', text: `auto-answered ${str(obj.id)}: ${str(obj.answer)}`, mono: true }
    }
    case 'helper_result_repaired': {
      // Observational only: the task's verdict is unaffected.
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
      // Anybody may have changed the shared tree, so the line says when, not who.
      const agent = str(obj.agent) !== '' ? str(obj.agent) : str(obj.task_id)
      return { actor: 'system', tone: 'warning', kind: 'status', text: `The working tree changed during ${agent}'s turn`, mono: false }
    }
    case 'context_warning':
      return { actor: 'system', tone: 'warning', kind: 'status', text: `context warning: ${str(data)}`, mono: false }
    case 'mesh_participant':
      // Fires every time a thread opens naming them, not only on first add.
      return { actor: 'system', tone: 'neutral', kind: 'status', text: `${str(obj.participant_id)} joined the mesh`, mono: false }
    case 'mesh_thread': {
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
      // "user" is the fixed human participant id; everything else renders on the agent side.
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
      // A receipt can re-fire for the same (message, recipient) pair, hence the composite dedupeId.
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
      // Registration has waiter_id; resolution or cancellation has status ("ready"/"cancelled") and no waiter_id.
      if (obj.waiter_id !== undefined) {
        return { actor: 'system', tone: 'neutral', kind: 'status', text: `${str(obj.waiter_id)} is waiting`, mono: false }
      }
      const status = str(obj.status)
      const tone: FeedTone = status === 'cancelled' ? 'warning' : 'neutral'
      const outcome = status === 'ready' ? 'resolved' : status
      return { actor: 'system', tone, kind: 'status', text: `wait ${str(obj.wait_id)} ${outcome}`, mono: false }
    }
    case 'discussion_message': {
      // The stage feed drops this row once it shows the post as a conversation bubble.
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
      // status is a free-form board status string.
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

// Лента не знает зону хоста, поэтому время подписано явной зоной. Невалидное — пустая строка.
function formatUtcMinute(iso: string): string {
  const date = new Date(iso)
  return iso !== '' && Number.isFinite(date.getTime()) ? `${date.toISOString().slice(0, 16).replace('T', ' ')} UTC` : ''
}

// Неожидаемый лимит (pause_reason) — пауза: сам afm до reset_at не продолжит.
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

// Текст строит сервер (тот же у lifecycle-хуков и `afm check`). У helper-notice вместо stage_id — task_id.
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

// Один notice на порог, метрику и ревизию: ключ переживает reload-replay.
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
    // dedupeId несёт attempt: попытки — разные строки, reload-replay не дублирует.
    const attempt = typeof obj.attempt === 'number' ? obj.attempt : Number(str(obj.attempt))
    return row('warning', 'status', `Verify retry ${attempt}${stepTag} · ${subject}: ${str(obj.reason)}`, {
      dedupeId: `verify:${verificationId}:${step}:retry:${attempt}`,
    })
  }

  if (type === 'verify_tree_modified') {
    // Сбой изоляции верификатора, а не вердикт по коду.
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
    // Принято: автор перестал менять дерево в ответ на отклонения.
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
  // Неизвестное значение — тоже ошибка исполнения, а не оценка кода.
  return row('danger', 'status', outcome('Verify execution error'))
}

// Нет предыдущего — 0s; невалидный timestamp — em dash.
export function formatEventGap(tsMs: number, prevTsMs: number): string {
  if (!Number.isFinite(tsMs)) return '—'
  if (!Number.isFinite(prevTsMs)) return '0s'
  const diffSec = Math.max(0, Math.floor((tsMs - prevTsMs) / 1000))
  if (diffSec < 60) return `${diffSec}s`
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)}m`
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)}h`
  return `${Math.floor(diffSec / 86400)}d`
}

// Ключ не меняется, когда live-событие заменяет копия из истории и когда старые события вытесняются.
function itemKeyBase(event: AfmEvent, dedupeId: string | undefined): string {
  if (event.seq !== undefined) return `seq:${event.seq}`
  if (dedupeId !== undefined) return dedupeId
  const id = actionId(event)
  if (id !== undefined) return `${event.type}|${event.stageId}|${id}`
  if (event.receipt !== undefined) return `live:${event.receipt}`
  return `${event.timestamp}|${event.type}|${event.stageId}`
}

export function toFeedItems(events: AfmEvent[], unknownPrefix?: string, budgetNames: BudgetScopeNames = NO_SCOPE_NAMES): FeedItem[] {
  const counts = new Map<string, number>()
  const seenOnce = new Set<string>()
  const items: FeedItem[] = []

  events.forEach((event) => {
    const m = mapEvent(event, unknownPrefix, budgetNames)
    if (m === null) return // не рендерим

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

function isAgentMessage(item: FeedItem): boolean {
  return item.actor === 'agent' && item.kind === 'message' && item.markdown === true
}

// Разрыв при смене стороны, стадии, актора и перед каждым новым сообщением агента.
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

export type FeedRow = { kind: 'item'; item: FeedItem } | { kind: 'tools'; key: string; items: FeedItem[] }

// Ключ серии — ключ первого вызова: дозапись не пересоздаёт ряд.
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

export function toolCall(item: FeedItem): { name: string; detail: string } {
  const split = item.text.indexOf(': ')
  return split < 0 ? { name: item.text, detail: '' } : { name: item.text.slice(0, split), detail: item.text.slice(split + 2) }
}

const MAX_SUMMARY_TOOL_NAMES = 4

// Число отдельно, чтобы его анимировать.
export function toolRunSummary(items: FeedItem[]): { count: number; label: string; names: string } {
  const distinct = [...new Set(items.map((item) => toolCall(item).name.toLowerCase()).filter((name) => name !== ''))]
  const shown = distinct.slice(0, MAX_SUMMARY_TOOL_NAMES).join(', ')
  return {
    count: items.length,
    label: items.length === 1 ? 'tool call' : 'tool calls',
    names: distinct.length > MAX_SUMMARY_TOOL_NAMES ? `${shown}…` : shown,
  }
}

export type FeedFilter = 'all' | 'conversations' | 'author'

export type FeedTimelineEntry =
  | { kind: 'group'; key: string; group: FeedGroup }
  | { kind: 'conversation'; key: string; messages: MeshMessage[] }

// Видно при любом фильтре.
export function isForYou(m: MeshMessage): boolean {
  return m.recipient_ids.includes('user')
}

// При равном времени событие раньше. discussion_message с пузырём беседы опускается.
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

// Counted from the same timeline the filter builds, so chip and feed agree.
export function feedFilterCounts(items: FeedItem[], messages: MeshMessage[]): Record<FeedFilter, number> {
  const count = (filter: FeedFilter) =>
    buildFeedTimeline(items, messages, filter).reduce((n, e) => n + (e.kind === 'group' ? e.group.items.length : e.messages.length), 0)
  return { all: count('all'), conversations: count('conversations'), author: count('author') }
}

import { Fragment, useEffect, useId, useRef, useState, type ReactElement } from 'react'
import { STAGE_STATUS_LABELS, isGateBlocked, runsNoAgent, type Stage, type StageVerify } from '../../types'
import type { AccountingState, Coverage } from '../../types/cost'
import { attentionKindFor } from '../../hooks/use-attention'
import { formatStageDuration, type StageTimes } from '../../lib/stage-timing'
import { rawCommandTooltipsEnabled, useUnknownCommandName } from '../../lib/executor-label'
import { presentVerifyStep } from '../../lib/verify-step'
import type { StageAssistantsSummary } from '../../hooks/use-stage-assistants'
import { AssistantTaskRow } from '../assistants'
import { QuotaCountdown } from './QuotaCountdown'
import { StageBudgetBadge } from '../budget-dialog/StageBudgetBadge'
import { StageOrbit, isOrbitVisible } from '../stage-orbit'

type StagesListProps = {
  stages: Stage[]
  times?: StageTimes
  selectedStageId: string | null
  onSelect: (stageId: string) => void
  // capabilities.add_stage; диалогом владеет App.
  canAddStage?: boolean
  onAddStage?: () => void
  progressDone?: number
  progressTotal?: number
  accounting: AccountingState
  version?: string
  // From useStageAssistants' own poll, not /api/status (kept slim); no id means no data or capability off.
  assistants?: Record<string, StageAssistantsSummary>
  selectedTaskId?: string | null
  onSelectTask?: (stageId: string, taskId: string) => void
  // Пока /api/status устарел, счётчик ожидания лимита замирает.
  statusAvailable?: boolean
  collaborationEnabled?: boolean
  // Смена рана пересоздаёт орбиты, чтобы открытое состояние не переехало.
  runEpoch?: number
}

// Один нейтральный глиф: цвет несёт data-phase, полный текст в title.
function verifyPhaseLabel(phase: StageVerify['phase']): string {
  switch (phase) {
    case 'running':
      return 'in progress'
    case 'pass':
      return 'passed'
    case 'accepted_stalemate':
      return 'accepted (stalemate)'
    case 'needs_changes':
      return 'needs changes'
    case 'inconclusive':
      return 'inconclusive'
    case 'error':
      return 'execution error'
  }
}

// A legacy check keeps its step number and shows the command (shell, unless a skin hides it) or the executor (AI).
function verifyBadgeTitle(verify: StageVerify, unknownPrefix: string): string {
  const { subject, named, executor } = presentVerifyStep(verify, unknownPrefix)
  const isRawCommand = !named && executor === null
  const shownSubject = isRawCommand && !rawCommandTooltipsEnabled() ? '' : subject
  const what = named ? ['AI verify', subject, executor?.label] : [`AI verify step ${verify.step}`, shownSubject]
  return `${what.filter((part) => part !== undefined && part !== '').join(' · ')}: ${verifyPhaseLabel(verify.phase)}`
}

// An interrupted verify leaves `running` durable: on any other stage status the badge is stale.
function isStaleRunningVerify(status: Stage['status'], phase: StageVerify['phase']): boolean {
  return status !== 'running' && phase === 'running'
}

function progressState(status: Stage['status']): 'done' | 'active' | '' {
  if (status === 'done') return 'done'
  return status === 'running' || status === 'planning' || status === 'revising' || status === 'retrying' ? 'active' : ''
}

// Статусы, где агент работает прямо сейчас, а не ждёт человека или backoff.
const COST_PENDING_STATUSES: ReadonlySet<Stage['status']> = new Set(['planning', 'running', 'revising'])

function costA11yText(displayCost: string, coverage: Coverage): string {
  if (coverage === 'none') return 'Estimated cost unavailable'
  const suffix = coverage === 'partial' ? ', partial pricing coverage' : ''
  return `Estimated cost ${displayCost}${suffix}`
}

function railCost(stage: Stage, accounting: AccountingState): { text: string; a11y: string; pending?: boolean } | null {
  if (!(accounting.supported && accounting.showMoney)) return null
  if (stage.cost != null) {
    return { text: stage.cost.displayCost, a11y: costA11yText(stage.cost.displayCost, stage.cost.coverage) }
  }
  const canEstimate = !stage.isScript && accounting.supported && accounting.health === 'ok' && COST_PENDING_STATUSES.has(stage.status)
  if (!canEstimate) return null
  return { text: '', a11y: 'Estimated cost pending', pending: true }
}

// Остальные статусы сервер отвергает (orchestrator.Attach).
export function canAttachHelper(stage: Stage, collaborationEnabled: boolean): boolean {
  return collaborationEnabled && !runsNoAgent(stage) && stage.status !== 'done' && stage.status !== 'failed'
}

export function StagesList({
  stages, times, selectedStageId, onSelect, progressDone, progressTotal, accounting,
  version, assistants, selectedTaskId, onSelectTask, canAddStage = false, onAddStage, statusAvailable = true,
  collaborationEnabled = false, runEpoch = 0,
}: StagesListProps): ReactElement {
  // useId нельзя звать внутри map: одна база плюс индекс.
  const costIdBase = useId()
  const unknownPrefix = useUnknownCommandName()
  const prevStatus = useRef<Record<string, string>>({})
  const timers = useRef<Record<string, number>>({})
  const [justDone, setJustDone] = useState<Set<string>>(new Set())
  useEffect(() => {
    const newly: string[] = []
    for (const stage of stages) {
      const prev = prevStatus.current[stage.id]
      if (prev !== undefined && prev !== 'done' && stage.status === 'done') {
        newly.push(stage.id)
      }
      prevStatus.current[stage.id] = stage.status
    }
    if (newly.length === 0) return

    setJustDone((prev) => {
      const next = new Set(prev)
      newly.forEach((id) => next.add(id))
      return next
    })
    // Таймер на стадию: повторный эффект от поллинга не должен отменить чужую очистку.
    newly.forEach((id) => {
      if (timers.current[id] !== undefined) window.clearTimeout(timers.current[id])
      timers.current[id] = window.setTimeout(() => {
        delete timers.current[id]
        setJustDone((prev) => {
          const next = new Set(prev)
          next.delete(id)
          return next
        })
      }, 700)
    })
  }, [stages])

  useEffect(() => {
    const t = timers.current
    return () => {
      Object.values(t).forEach((id) => window.clearTimeout(id))
    }
  }, [])

  // Один Set для стадий и задач (по task_id): глубина не ограничена.
  const [expandedBranches, setExpandedBranches] = useState<Set<string>>(new Set())
  // Авто-разворот один раз: иначе ручное сворачивание откатывалось бы каждым поллингом.
  const autoExpandedStages = useRef<Set<string>>(new Set())
  useEffect(() => {
    if (assistants === undefined) return
    const newlySeen = Object.entries(assistants).filter(
      ([stageId, summary]) => summary.count > 0 && !autoExpandedStages.current.has(stageId),
    )
    if (newlySeen.length === 0) return
    newlySeen.forEach(([stageId]) => autoExpandedStages.current.add(stageId))
    setExpandedBranches((prev) => {
      const next = new Set(prev)
      newlySeen.forEach(([stageId]) => next.add(stageId))
      return next
    })
  }, [assistants])

  function toggleBranch(id: string): void {
    setExpandedBranches((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  return (
    <aside id="stages-panel">
      <div className="rail-head">
        <h2>Stages</h2>
        {progressTotal !== undefined && progressTotal > 0 && (
          <span id="progress-text" className="rail-progress-text">{progressDone ?? 0} of {progressTotal} done</span>
        )}
      </div>
      {progressTotal !== undefined && progressTotal > 0 && (
        <div className="rail-progress" role="img" aria-label={`${progressDone ?? 0} of ${progressTotal} stages done`}>
          {stages.map((stage) => (
            <span key={stage.id} className="rail-progress-seg" data-state={progressState(stage.status)} />
          ))}
        </div>
      )}
      <div className="stages-scroll">
        <ul id="stages-list" className="stages-list">
        {stages.map((stage, index) => {
          // null: пустой рейл. costId есть только пока есть что описывать, иначе aria-describedby в никуда.
          const time = formatStageDuration(times?.byStage.get(stage.id)?.timeSec ?? null)
          const timeId = `${costIdBase}-time-${index}`
          const timeDescription = times?.incompleteIds.has(stage.id) ? 'Stage time unavailable: incomplete timing' : `Stage time ${time}`
          const cost = railCost(stage, accounting)
          const costId = cost !== null ? `${costIdBase}-cost-${index}` : undefined
          const summary = assistants?.[stage.id] ?? null
          const hasBranch = summary !== null && summary.count > 0
          const isExpandedBranch = hasBranch && expandedBranches.has(stage.id)
          // True only when the required gate needs a human, not while a helper is still working.
          const awaitingAssistantsBlocked = isGateBlocked(stage)
          return (
          <Fragment key={stage.id}>
          <li
            className={`stage-item${stage.id === selectedStageId ? ' active' : ''}${justDone.has(stage.id) ? ' just-done' : ''}`}
            data-stage-id={stage.id}
            data-status={stage.status}
            data-attention={attentionKindFor(stage) !== null ? 'true' : undefined}
          >
            {/* Настоящая <button> для клавиатуры; бейджи и переключатель соседи, не вложены. */}
            <button
              type="button"
              className="stage-row"
              onClick={() => onSelect(stage.id)}
              aria-describedby={[timeId, costId].filter(Boolean).join(' ')}
            >
              <span
                className="status-dot"
                data-status={stage.status}
                data-blocked={awaitingAssistantsBlocked ? 'true' : undefined}
              >
                <span className="dot-check" aria-hidden="true">
                  <svg viewBox="0 0 16 16" width="14" height="14" fill="none" stroke="currentColor" strokeWidth="2.6" strokeLinecap="round" strokeLinejoin="round">
                    <path d="M3.5 8.5 6.7 11.6 12.5 4.6" />
                  </svg>
                </span>
                <span className="dot-num" aria-hidden="true">{index + 1}</span>
              </span>
              <span className="stage-label">
                <span className="stage-name" title={stage.name !== '' ? stage.name : undefined}>{stage.id}</span>
                <span className="stage-status-line">
                  <span className="stage-status" data-status={stage.status}>{STAGE_STATUS_LABELS[stage.status]}</span>
                  <span className="stage-time" aria-hidden="true">{time}</span>
                </span>
              </span>
            </button>
            {/* Вне .stage-row, чтобы индикаторы не меняли accessible name кнопки. */}
            <span id={timeId} className="stage-time-sr">{timeDescription}</span>
            <span className="stage-actions">
            {stage.status === 'awaiting_user_input' && <span className="dialog-badge" title="Awaiting your reply">💬</span>}
            {stage.status === 'awaiting_approval' && (
              <span className="approval-badge" title="Awaiting plan approval">
                <svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
                  <circle cx="8" cy="8" r="7" fill="currentColor" />
                  <rect x="7" y="3.5" width="2" height="6" rx="1" fill="var(--surface-canvas)" />
                  <circle cx="8" cy="11.5" r="1.15" fill="var(--surface-canvas)" />
                </svg>
              </span>
            )}
            {stage.status === 'awaiting_quota' && stage.quota !== undefined && (
              <QuotaCountdown quota={stage.quota} live={statusAvailable} compact />
            )}
            {awaitingAssistantsBlocked && (
              <span className="assistants-blocked-badge" title={stage.status === 'awaiting_pre_completion' ? 'The pre-completion review needs your decision' : 'A required helper task needs your decision'}>⚠</span>
            )}
            {isOrbitVisible(stage, collaborationEnabled) && stage.declaredAssistants !== undefined && (
              <StageOrbit
                key={`${runEpoch}:${stage.id}`}
                stageId={stage.id}
                assistants={stage.declaredAssistants}
                selectedStageId={selectedStageId}
              />
            )}
            <StageBudgetBadge stageId={stage.id} />
            {stage.preNote !== '' && (
              <span className="prenote-badge" role="img" aria-label="Stage note attached" title="Stage note attached · select stage to read">📝</span>
            )}
            {stage.verify !== undefined && !isStaleRunningVerify(stage.status, stage.verify.phase) && (
              <span
                className="verify-badge"
                data-phase={stage.verify.phase}
                title={verifyBadgeTitle(stage.verify, unknownPrefix)}
              >
                🔎
              </span>
            )}
            {/* Видимая цифра aria-hidden, полная фраза в скрытом узле aria-describedby. */}
            {cost !== null && (
              <span className="stage-cost">
                {cost.pending
                  ? <span className="stage-cost-spinner" aria-hidden="true" />
                  : <span aria-hidden="true">{cost.text}</span>}
                <span id={costId} className="stage-cost-sr">{cost.a11y}</span>
              </span>
            )}
            {summary !== null && hasBranch && (
              <span className="assistant-branch-toggle-wrap">
                <button
                  type="button"
                  className="assistant-toggle"
                  aria-label={isExpandedBranch ? `Collapse helper tasks for ${stage.id}` : `Expand helper tasks for ${stage.id}`}
                  aria-expanded={isExpandedBranch}
                  onClick={(e) => {
                    e.stopPropagation()
                    toggleBranch(stage.id)
                  }}
                >
                  <span aria-hidden="true">{isExpandedBranch ? '▾' : '▸'}</span>
                  {/* Только свёрнутая ветка показывает агрегат. */}
                  {!isExpandedBranch && (
                    <span
                      className="assistant-branch-aggregate"
                      data-attention={summary.hasAttention ? 'true' : undefined}
                      title={summary.hasAttention ? `${summary.count} helper task(s), needs attention` : `${summary.count} helper task(s)`}
                    >
                      {summary.count}
                    </span>
                  )}
                </button>
              </span>
            )}
            </span>
          </li>
          {summary !== null && isExpandedBranch &&
            summary.roots.map((node) => (
              <AssistantTaskRow
                key={node.id}
                node={node}
                depth={1}
                selectedTaskId={selectedTaskId ?? null}
                expanded={expandedBranches}
                onToggleExpand={toggleBranch}
                onSelect={(taskId) => onSelectTask?.(stage.id, taskId)}
                allTasks={summary?.tasks ?? []}
              />
            ))}
          </Fragment>
          )
        })}
        </ul>
      </div>
      <div className="rail-bottom">
        {canAddStage && (
          <button type="button" className="rail-add-stage" onClick={() => onAddStage?.()} title="Add a dynamic stage">
            <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" aria-hidden="true">
              <path d="M12 5v14M5 12h14" />
            </svg>
            Add stage
          </button>
        )}
        {version !== undefined && version.trim() !== '' && <div className="rail-foot">afm {version}</div>}
      </div>
    </aside>
  )
}

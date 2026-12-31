import { useEffect, useId, useRef, useState, type ReactElement } from 'react'
import type { AccountingState, CostSummary, CoverageIssue } from '../../types/cost'
import { costReason, summarizeCoverageGroups } from '../cost-panel/coverage-summary'
import { formatTokensCompact } from '../../lib/format-tokens'
import { compactFigure, statusLevel } from '../../lib/budget-format'
import { useBudgetUi } from '../budget-dialog/budget-context'

export { costReason, summarizeCoverageGroups }

type RunMetricsProps = {
  startedAt: string
  elapsedMs: number
  // Idle: время, когда хоть одна стадия ждала пользователя; Backoff: суммарный auto-retry-backoff.
  idleMs: number
  backoffMs: number
  // Деньги здесь не считаются, только форматируются.
  runCost?: CostSummary
  coverageIssues: CoverageIssue[]
  accounting: AccountingState
  // fromPopover: App переносит фокус с кнопки ⋯ на вкладку Cost.
  onOpenCost: (fromPopover: boolean) => void
}

type Metric = { key: string; label: string; value: string }

function hasCostMarker(coverageIssues: CoverageIssue[], accounting: AccountingState): boolean {
  return coverageIssues.length > 0 || (accounting.supported && accounting.health === 'unavailable')
}

export function RunMetrics({
  startedAt,
  elapsedMs,
  idleMs,
  backoffMs,
  runCost,
  coverageIssues,
  accounting,
  onOpenCost,
}: RunMetricsProps): ReactElement {
  const hasStarted = startedAt !== ''
  const metrics: Metric[] = [
    { key: 'started', label: 'Started', value: formatClock(startedAt) },
    { key: 'elapsed', label: 'Elapsed', value: hasStarted ? formatDuration(elapsedMs) : '--' },
    { key: 'idle', label: 'Idle', value: hasStarted ? formatDuration(idleMs) : '--' },
    { key: 'backoff', label: 'Backoff', value: hasStarted ? formatDuration(backoffMs) : '--' },
  ]

  const showTokens = accounting.supported
  const showCost = accounting.supported && accounting.showMoney
  // Без тайла Est. cost в DOM не должно оставаться текста про цену.
  const costMarker = showCost && hasCostMarker(coverageIssues, accounting)
  const costReasonText = costMarker ? costReason(coverageIssues, accounting) : ''
  const costValue = runCost?.displayCost ?? '—'
  const tokensValue = runCost !== undefined ? formatTokensCompact(runCost.totalTokens) : '—'
  const costReasonId = useId()

  // Только при лимите или удержании; лимит задаётся из списка Budgets во вкладке Cost.
  const { views, openDialog } = useBudgetUi()
  const runBudget = views.get('run')
  const budgetShown = runBudget !== undefined && (runBudget.effective !== null || runBudget.hold !== null)

  // Чтобы вторичные метрики не пропадали на узкой шапке.
  const [moreOpen, setMoreOpen] = useState(false)
  const rootRef = useRef<HTMLDivElement>(null)
  const moreButtonRef = useRef<HTMLButtonElement>(null)

  useEffect(() => {
    const mq = window.matchMedia('(min-width: 1280px)')
    const update = (): void => { if (mq.matches) setMoreOpen(false) }
    update()
    mq.addEventListener('change', update)
    return () => mq.removeEventListener('change', update)
  }, [])

  useEffect(() => {
    if (!moreOpen) return
    function onDocDown(e: MouseEvent): void {
      if (rootRef.current !== null && !rootRef.current.contains(e.target as Node)) setMoreOpen(false)
    }
    function onKey(e: KeyboardEvent): void {
      if (e.key === 'Escape') setMoreOpen(false)
    }
    document.addEventListener('mousedown', onDocDown)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('mousedown', onDocDown)
      document.removeEventListener('keydown', onKey)
    }
  }, [moreOpen])

  // Фокус на «⋯»: дальше на вкладку Cost его переносит onOpenCost.
  function handleCostActivate(fromPopover: boolean): void {
    if (fromPopover) {
      setMoreOpen(false)
      moreButtonRef.current?.focus()
    }
    onOpenCost(fromPopover)
  }

  function renderMetric(m: Metric, withId: boolean): ReactElement {
    return (
      <div className="metric" data-metric={m.key} key={m.key}>
        <span className="metric-label">{m.label}</span>
        <span id={withId ? (m.key === 'started' ? 'started-at' : m.key) : undefined} className="metric-value">{m.value}</span>
      </div>
    )
  }

  // Нативный title не поддерживает фокус, поэтому причина видна на hover и focus.
  function renderCostMetric(fromPopover: boolean): ReactElement {
    return (
      <button
        type="button"
        className="metric metric-cost"
        data-metric="cost"
        key="cost"
        onClick={() => handleCostActivate(fromPopover)}
        aria-describedby={costMarker ? costReasonId : undefined}
        data-tooltip={costMarker ? costReasonText : undefined}
      >
        {costMarker && <span className="metric-marker" aria-hidden="true" />}
        <span className="metric-label">Est. cost</span>
        <span id={fromPopover ? undefined : 'cost'} className="metric-value">{costValue}{chevron()}</span>
      </button>
    )
  }

  // Худшая метрика лимита рана; маркер с 80% и при удержании.
  function renderBudgetMetric(fromPopover: boolean): ReactElement | null {
    if (runBudget === undefined || !budgetShown) return null
    const level = statusLevel(runBudget)
    const value = runBudget.hold !== null ? 'Stopped' : compactFigure(runBudget) ?? '—'
    return (
      <button
        type="button"
        className="metric metric-budget"
        data-metric="budget"
        data-level={level}
        key="budget"
        aria-label={`Run budget: ${value}. Open budget`}
        onClick={(e) => {
          if (fromPopover) setMoreOpen(false)
          openDialog('run', e.currentTarget)
        }}
      >
        {level !== 'ok' && <span className="metric-marker" aria-hidden="true" />}
        <span className="metric-label">Budget</span>
        <span id={fromPopover ? undefined : 'run-budget'} className="metric-value">{value}{chevron()}</span>
      </button>
    )
  }

  function renderTokensMetric(fromPopover: boolean): ReactElement {
    return (
      <button
        type="button"
        className="metric metric-tokens"
        data-metric="tokens"
        key="tokens"
        onClick={() => handleCostActivate(fromPopover)}
      >
        <span className="metric-label">Est. tokens</span>
        <span id={fromPopover ? undefined : 'est-tokens'} className="metric-value">{tokensValue}{chevron()}</span>
      </button>
    )
  }

  return (
    <div className="run-metrics" role="group" aria-label="Run metrics" ref={rootRef}>
      {metrics.map((m) => renderMetric(m, true))}
      {showTokens && renderTokensMetric(false)}
      {showCost && renderCostMetric(false)}
      {renderBudgetMetric(false)}
      <button
        type="button"
        className="metrics-more"
        aria-label="Show all run metrics"
        aria-expanded={moreOpen}
        onClick={() => setMoreOpen((open) => !open)}
        ref={moreButtonRef}
      >
        ⋯
      </button>
      {moreOpen && (
        <div className="metrics-popover" role="group" aria-label="All run metrics">
          {metrics.map((m) => renderMetric(m, false))}
          {showTokens && renderTokensMetric(true)}
          {showCost && renderCostMetric(true)}
          {renderBudgetMetric(true)}
        </div>
      )}
      {/* Оба рендера тайла ссылаются на этот узел через aria-describedby. */}
      {costMarker && (
        <span id={costReasonId} className="metric-cost-reason">{costReasonText}</span>
      )}
    </div>
  )
}

function formatClock(startedAt: string): string {
  if (startedAt === '') return '--'
  const parsed = new Date(startedAt)
  if (Number.isNaN(parsed.getTime())) return '--'
  return [parsed.getHours(), parsed.getMinutes(), parsed.getSeconds()].map(pad).join(':')
}

function formatDuration(ms: number): string {
  const sec = Math.floor(ms / 1000)
  const hours = Math.floor(sec / 3600)
  const minutes = Math.floor((sec % 3600) / 60)
  const seconds = sec % 60
  if (hours > 0) return `${hours}:${pad(minutes)}:${pad(seconds)}`
  return `${pad(minutes)}:${pad(seconds)}`
}

function pad(value: number): string {
  return value < 10 ? `0${value}` : String(value)
}

function chevron(): ReactElement {
  return (
    <svg viewBox="0 0 24 24" width="13" height="13" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="m9 5 7 7-7 7" />
    </svg>
  )
}

import { useEffect, useRef, useState, type ReactElement, type SyntheticEvent } from 'react'
import {
  cancelAssistantTask,
  continueAssistantTask,
  getAssistantTaskEvents,
  getAssistantTaskRaw,
  pauseAssistantTask,
  resetUsageLimit,
  waiveAssistantTask,
  type AssistantEventWire,
} from '../../api/run-client'
import {
  ASSISTANT_TASK_TERMINAL,
  assistantTaskStatusLabel,
  buildBreadcrumbChain,
  parseAssistantResult,
  verdictGlyph,
  verdictLabel,
  type AssistantResult,
  type AssistantTask,
} from '../../types/assistant-task'
import type { AssistantActivityEntry } from '../../types/assistant-activity'
import { latestAction, useAssistantActivity } from '../../hooks/use-assistant-activity'
import { AssistantBreadcrumb } from './AssistantBreadcrumb'
import { AssistantActivityEmpty } from './AssistantActivityEmpty'
import { AssistantActivityFeed } from './AssistantActivityFeed'
import { AssistantActivityStatus } from './AssistantActivityStatus'
import { MarkdownRenderer } from '../plan-panel'
import { QuotaCountdown } from '../stages-list/QuotaCountdown'

const POLL_INTERVAL_MS = 3000
// latestResult only needs the recent events, so memory stays bounded.
const MAX_ACCUMULATED_EVENTS = 2000

function latestResult(events: AssistantEventWire[]): AssistantResult | null {
  for (let i = events.length - 1; i >= 0; i--) {
    // The verdict is optional, so the type keeps out other events with a summary.
    if (events[i]?.type !== 'task_result') continue
    const parsed = parseAssistantResult(events[i]?.data)
    if (parsed !== null) return parsed
  }
  return null
}

export function useTaskResult(taskId: string | null): AssistantResult | null {
  const [result, setResult] = useState<AssistantResult | null>(null)
  const seq = useRef(0)

  useEffect(() => {
    setResult(null)
    if (taskId === null) return

    const mySeq = ++seq.current
    let cancelled = false
    // Only new pages are fetched, so poll cost does not grow with task age.
    let cursor = 0
    let accumulated: AssistantEventWire[] = []

    const drainOnce = async (): Promise<void> => {
      for (;;) {
        const page = await getAssistantTaskEvents(taskId, cursor)
        if (cancelled || seq.current !== mySeq) return
        if (page.events.length > 0) {
          accumulated = accumulated.concat(page.events).slice(-MAX_ACCUMULATED_EVENTS)
          setResult(latestResult(accumulated))
        }
        cursor = page.nextCursor
        if (!page.hasMore) return
      }
    }

    const load = (): void => {
      drainOnce().catch(() => {
        /* Cursor advances only after a successful page, so the next tick retries the same one. */
      })
    }

    load()
    const timer = setInterval(load, POLL_INTERVAL_MS)
    return () => {
      cancelled = true
      clearInterval(timer)
    }
  }, [taskId])

  return result
}

type AssistantTaskViewProps = {
  task: AssistantTask | null
  // The stage's flat task list, only for the breadcrumb.
  allTasks?: AssistantTask[]
  // null: unknown or collaboration off, no "of N".
  maxDepth?: number | null
  // runId keys history and drops late answers after a run switch.
  runId?: string
  liveActivity?: AssistantActivityEntry[]
  connected?: boolean
}

const NO_LIVE_ACTIVITY: AssistantActivityEntry[] = []

// The result uses the shared safe Markdown renderer, never a second dangerouslySetInnerHTML.
export function AssistantTaskView({
  task,
  allTasks,
  maxDepth = null,
  runId = '',
  liveActivity = NO_LIVE_ACTIVITY,
  connected = true,
}: AssistantTaskViewProps): ReactElement {
  const result = useTaskResult(task?.id ?? null)
  const isTerminal = task !== null && ASSISTANT_TASK_TERMINAL.has(task.status)
  const activity = useAssistantActivity(task?.id ?? null, runId, liveActivity, connected, isTerminal, task?.status === 'running', task?.turn)

  if (task === null) {
    return (
      <div className="assistant-task-view">
        <div className="assistant-task-view-empty empty-hint">Select a helper task to see its feed</div>
      </div>
    )
  }

  const label = assistantTaskStatusLabel(task)
  const isError = task.status === 'failed' || task.status === 'cancelled'
  const title = task.title !== '' ? task.title : task.profileId
  const chain = buildBreadcrumbChain(allTasks ?? [task], task.id)
  // Watcher info is shown only here.
  const isWatcher = task.trigger === 'checkpoints' || task.trigger === 'on_completion'

  return (
    <div className="assistant-task-view">
      <AssistantBreadcrumb chain={chain} maxDepth={maxDepth} />
      <div className="assistant-task-view-header">
        <span className="assistant-task-view-title">{title}</span>
        {/* Text, not just color. */}
        <span className="assistant-task-view-mode" data-mode={task.mode}>
          {task.mode === 'required' ? 'Required' : 'Advisory'}
        </span>
        <span className="assistant-task-view-status" data-status={task.status}>{label}</span>
      </div>
      {task.status === 'queued' && task.quota !== undefined && <QuotaCountdown quota={task.quota} />}
      <TaskActions task={task} passed={resultPassed(task, result)} />
      {isWatcher && (
        <div className="assistant-task-view-watch" data-trigger={task.trigger}>
          <span className="assistant-task-view-watch-trigger">
            {task.trigger === 'on_completion' ? 'Watches: on completion' : 'Watches: checkpoints'}
          </span>
          <span className="assistant-task-view-watch-passes">
            {task.watchPasses !== null ? `Passes: ${task.watchPasses}` : 'Passes: 0'}
          </span>
          {task.watchLastCheckpointSeq !== null && (
            <span className="assistant-task-view-watch-checkpoint">Last checkpoint: #{task.watchLastCheckpointSeq}</span>
          )}
        </div>
      )}

      {task.trigger === 'on_message' && <OnMessageBlock task={task} />}

      {task.trigger === 'pre_completion' && (
        <div className="assistant-task-view-watch" data-trigger="pre_completion">
          <span className="assistant-task-view-watch-trigger">Reviews before verify</span>
        </div>
      )}

      <AssistantActivityStatus
        last={latestAction(activity.entries)}
        connected={connected}
        refreshFailing={activity.refreshFailing}
        running={task.status === 'running'}
        terminal={isTerminal}
        onRetry={activity.retry}
      />
      {/* key: the view is not remounted on a task switch, and scroll must not carry over. */}
      <AssistantActivityFeed
        key={`${runId}:${task.id}`}
        activity={activity}
        empty={<AssistantActivityEmpty status={activity.status} taskStatus={task.status} terminal={isTerminal} onRetry={activity.retry} />}
      >
        <TaskOutcome task={task} result={result} isError={isError} isTerminal={isTerminal} />
      </AssistantActivityFeed>
    </div>
  )
}

// Закрывает ли pass гейт Waive. У on_message упавший запрос не пишет task_result: старый pass не в счёт после
// нового запроса или failed. У pre_completion pass прошлого раунда не действует, пока задача не completed.
function resultPassed(task: AssistantTask, result: AssistantResult | null): boolean {
  if (result?.verdict !== 'pass') return false
  if (task.trigger === 'pre_completion') return task.status === 'completed'
  if (task.trigger !== 'on_message') return true
  const newerRequest = task.activeRequestId !== undefined || (task.queuedRequests ?? 0) > 0
  return !newerRequest && task.lastOutcome !== 'failed' && result.requestId === task.lastRequestId
}

// Исход failed виден текстом и значком, не только цветом.
function OnMessageBlock({ task }: { task: AssistantTask }): ReactElement {
  const failed = task.lastOutcome === 'failed'
  return (
    <div className="assistant-task-view-watch assistant-task-view-on-message" data-trigger="on_message">
      <span className="assistant-task-view-watch-trigger">On message</span>
      {task.activeRequestId !== undefined && (
        <span className="assistant-task-view-active-request">
          {`Active request: ${task.activeRequestId}${task.turn !== undefined ? ` · turn ${task.turn}` : ''}`}
        </span>
      )}
      <span className="assistant-task-view-queued-requests">{`Queued requests: ${task.queuedRequests ?? 0}`}</span>
      {task.lastRequestId !== undefined && (
        <span className="assistant-task-view-last-request" data-outcome={task.lastOutcome}>
          {failed && <span aria-hidden="true">⚠ </span>}
          {`Last request: ${task.lastRequestId}${task.lastOutcome !== undefined ? ` · ${task.lastOutcome === 'failed' ? 'failed' : 'answered'}` : ''}`}
        </span>
      )}
    </div>
  )
}

// A running helper has no outcome yet.
function TaskOutcome({ task, result, isError, isTerminal }: { task: AssistantTask; result: AssistantResult | null; isError: boolean; isTerminal: boolean }): ReactElement | null {
  return isError ? (
    <div className="assistant-task-view-error" role="alert">
      <span className="assistant-task-view-error-icon" aria-hidden="true">⚠</span>
      <div>
        <span>
          {task.statusReason !== ''
            ? task.statusReason
            : task.status === 'cancelled'
              ? 'This helper task was cancelled.'
              : 'This helper task failed.'}
        </span>
        {/* key: without it the previous task's raw answer survives a task switch. */}
        {task.statusReason.includes('protocol_error') && <RawAnswerExpander key={task.id} taskId={task.id} />}
      </div>
    </div>
  ) : result !== null ? (
    <div className="assistant-task-result">
      {result.requestId !== undefined && <ResultRequestLabel task={task} result={result} />}
      {/* Text and icon, never color alone. */}
      {(result.verdict !== undefined || result.repaired) && (
        <div className="assistant-task-verdict" data-verdict={result.verdict}>
          {result.verdict !== undefined && (
            <>
              <span aria-hidden="true">{verdictGlyph(result.verdict)}</span>
              <span>{verdictLabel(result.verdict)}</span>
            </>
          )}
          {result.repaired && (
            <span className="assistant-task-repaired" title="afm repaired this answer's syntax (markdown fence/surrounding prose); the verdict is unchanged">
              repaired
            </span>
          )}
        </div>
      )}
      <MarkdownRenderer source={result.summary} />
      {result.findings.length > 0 && (
        <ul className="assistant-task-findings">
          {result.findings.map((f) => (
            <li key={f.id} className="assistant-task-finding" data-severity={f.severity}>
              <span className="assistant-task-finding-severity">{f.severity}</span>
              {f.path !== null && (
                <span className="assistant-task-finding-path">
                  {f.path}
                  {f.lineStart !== null ? `:${f.lineStart}` : ''}
                </span>
              )}
              <span className="assistant-task-finding-detail">{f.detail}</span>
            </li>
          ))}
        </ul>
      )}
      {result.evidence.length > 0 && (
        <ul className="assistant-task-findings assistant-task-evidence">
          {result.evidence.map((line, i) => (
            <li key={`${i}:${line}`} className="assistant-task-finding">
              <span className="assistant-task-finding-detail">{line}</span>
            </li>
          ))}
        </ul>
      )}
      {result.limitations !== '' && (
        <div className="assistant-task-finding assistant-task-limitations">
          <span className="assistant-task-finding-severity">limitations</span>
          <span className="assistant-task-finding-detail">{result.limitations}</span>
        </div>
      )}
    </div>
  ) : isTerminal ? (
    <div className="assistant-task-view-empty empty-hint">
      {task.statusReason !== '' ? task.statusReason : 'Completed. No detailed result was reported.'}
    </div>
  ) : task.status === 'paused' && task.statusReason !== '' ? (
    <div className="assistant-task-view-empty empty-hint">{task.statusReason}</div>
  ) : null
}

// Пока идёт следующий запрос, прежний ответ не должен выглядеть ответом на новый.
function ResultRequestLabel({ task, result }: { task: AssistantTask; result: AssistantResult }): ReactElement {
  const isPrevious = task.activeRequestId !== undefined && task.activeRequestId !== result.requestId
  return (
    <div className="assistant-task-result-request" data-previous={isPrevious}>
      <span>{`Request ${result.requestId}${result.turn !== undefined ? ` · turn ${result.turn}` : ''}`}</span>
      {isPrevious && <span className="assistant-task-result-previous">Result of a previous request</span>}
    </div>
  )
}

// Fetched only when <details> is opened; a 404 leaves the plain error alone.
function RawAnswerExpander({ taskId }: { taskId: string }): ReactElement {
  const [raw, setRaw] = useState<string | null>(null)
  const [loaded, setLoaded] = useState(false)

  function onToggle(e: SyntheticEvent<HTMLDetailsElement>): void {
    if (!e.currentTarget.open || loaded) return
    setLoaded(true)
    getAssistantTaskRaw(taskId)
      .then(setRaw)
      .catch(() => {
      })
  }

  return (
    <details className="assistant-task-raw-answer" onToggle={onToggle}>
      <summary>Show the helper&apos;s raw answer</summary>
      {raw !== null && <pre className="assistant-task-raw-answer-text">{raw}</pre>}
    </details>
  )
}

// Buttons are gated by status; the server's CAS is the final authority. Waive requires a reason.
function TaskActions({ task, passed }: { task: AssistantTask; passed: boolean }): ReactElement | null {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [waiveOpen, setWaiveOpen] = useState(false)
  const [reason, setReason] = useState('')

  const terminal = ASSISTANT_TASK_TERMINAL.has(task.status)
  // Helper на неожидаемом лимите остаётся queued под hold: ему нужен Continue, а не Pause.
  const heldByQuota = task.status === 'queued' && task.quota !== undefined && task.quota.pauseReason !== ''
  const canContinue = task.status === 'paused' || task.pausedByUser === true || heldByQuota
  const canPause = !terminal && !canContinue
  const limitProvider = task.status === 'queued' && task.pausedByUser !== true ? task.quota?.provider : undefined
  const canCancel = !terminal
  // Not gated on !terminal: needs_changes is terminal but leaves the gate open, and waiving unblocks the stage.
  const canWaive = task.mode === 'required' && !task.waived && !passed

  if (!canPause && !canContinue && !canCancel && !canWaive) return null

  function run(fn: () => Promise<void>): void {
    setBusy(true)
    setError(null)
    fn()
      .catch((e: unknown) => setError(e instanceof Error ? e.message : 'request failed'))
      .finally(() => setBusy(false))
  }

  function confirmWaive(): void {
    if (reason.trim() === '') return
    run(() => waiveAssistantTask(task.id, reason.trim()).then(() => setWaiveOpen(false)))
  }

  return (
    <div className="assistant-task-actions">
      <div className="assistant-task-actions-row">
        {canPause && (
          <button type="button" className="assistant-task-action" disabled={busy} onClick={() => run(() => pauseAssistantTask(task.id))}>
            Pause
          </button>
        )}
        {canContinue && (
          <button type="button" className="assistant-task-action" disabled={busy} onClick={() => run(() => continueAssistantTask(task.id))}>
            Continue
          </button>
        )}
        {limitProvider !== undefined && (
          <button type="button" className="assistant-task-action" disabled={busy} onClick={() => run(() => resetUsageLimit(limitProvider))}>
            Limit reset, continue
          </button>
        )}
        {canCancel && (
          <button type="button" className="assistant-task-action" disabled={busy} onClick={() => run(() => cancelAssistantTask(task.id))}>
            Cancel
          </button>
        )}
        {canWaive && !waiveOpen && (
          <button type="button" className="assistant-task-action assistant-task-action-waive" disabled={busy} onClick={() => setWaiveOpen(true)}>
            Waive…
          </button>
        )}
      </div>
      {waiveOpen && (
        <div className="assistant-task-waive">
          <textarea
            className="assistant-task-waive-reason"
            placeholder="Why are you accepting this required task not passing?"
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            rows={2}
          />
          <div className="assistant-task-actions-row">
            <button type="button" className="assistant-task-action" disabled={busy} onClick={() => { setWaiveOpen(false); setReason('') }}>
              Cancel
            </button>
            <button type="button" className="assistant-task-action assistant-task-action-waive" disabled={busy || reason.trim() === ''} onClick={confirmWaive}>
              Confirm waive
            </button>
          </div>
        </div>
      )}
      {error !== null && (
        <div className="assistant-task-actions-error" role="alert">{error}</div>
      )}
    </div>
  )
}

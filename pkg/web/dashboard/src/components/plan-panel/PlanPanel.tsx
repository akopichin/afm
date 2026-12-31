import { useEffect, useLayoutEffect, useRef, useState, type ReactElement, type ReactNode, type UIEvent } from 'react'
import {
  APPROVAL_STALE_CODE,
  FlowApiError,
  approveStage,
  approveStageExpected,
  continueStage,
  getApprovalSnapshot,
  retryHookStage,
  retryStage,
  reviseStage,
  skipHookStage,
  type ApprovalSnapshot,
} from '../../api/run-client'
import { useStageAction } from '../../hooks/use-stage-retry'
import { useMessageTimeZone } from '../../lib/message-time-zone'
import { quotaTitle, runsNoAgent, type Stage } from '../../types'
import { useComments } from '../comments/CommentProvider'
import { Maximizable } from '../layout/Maximizable'
import { PanelFrame } from '../panel-frame/PanelFrame'
import { renderMarkdown } from './markdown'
import { LineCommentedDocument, StaleComments, staleComments, type DocumentComment, type LineCommentDocumentApi } from './LineCommentedDocument'
import { LimitResetButton } from '../stages-list/LimitResetButton'
import { QuotaCountdown, quotaPausedReasonText } from '../stages-list/QuotaCountdown'

// Плана нет, а Approve/Send revision должны остаться доступны.
const EMPTY_DOC: LineCommentDocumentApi = {
  body: null,
  comments: [],
  commentCount: 0,
  activeCommentLine: null,
  hasOpenDraft: false,
}

// Отпечаток, чтобы ключ комментария не тащил весь план.
function planVersion(markdown: string): string {
  let hash = 0x811c9dc5
  for (let i = 0; i < markdown.length; i++) hash = Math.imul(hash ^ markdown.charCodeAt(i), 0x01000193)
  return `${markdown.length}:${(hash >>> 0).toString(36)}`
}

type PlanPanelProps = {
  stage: Stage | null
  attention?: boolean
  // banner рендерится первым внутри скролл-области #plan-section.
  banner?: ReactNode
  statusAvailable?: boolean
  onContinue?: () => void
  // Паузу держит бюджет: общий текст про ручную паузу не нужен.
  budgetHeld?: boolean
  // Сервер одобряет по ревизии: план из GET /approval, без capability безусловный approve.
  conditionalApproval?: boolean
}

export function PlanPanel({ stage, attention = false, banner, statusAvailable = true, onContinue, budgetHeld = false, conditionalApproval = false }: PlanPanelProps): ReactElement {
  const stageId = stage?.id ?? ''
  const { comments: allComments, acknowledge, scroll } = useComments()
  const hostZone = useMessageTimeZone()
  const [planMarkdown, setPlanMarkdown] = useState('')
  // Стадия, для которой загрузка плана завершилась: чужой план не примется за текущий после переключения.
  const [loadedStageId, setLoadedStageId] = useState<string | null>(null)
  const planLoaded = loadedStageId === stageId
  const [approval, setApproval] = useState<Pick<ApprovalSnapshot, 'runId' | 'revision'> | null>(null)
  const [planFetched, setPlanFetched] = useState(false)
  // Растёт, когда сервер отверг устаревшую ревизию: план читается заново.
  const [reloadCount, setReloadCount] = useState(0)
  const sectionRef = useRef<HTMLDivElement>(null)
  const [busy, setBusy] = useState(false)
  // stageId: ответ прошлой стадии может прийти после переключения.
  const [reviseError, setReviseError] = useState<{ stageId: string; message: string } | null>(null)
  const [approveError, setApproveError] = useState<{ stageId: string; message: string } | null>(null)
  const [clicked, setClicked] = useState<'approve' | 'revise' | null>(null)
  const action = useStageAction(stage)

  const isReview = stage?.status === 'awaiting_approval'
  const commentable = isReview && stage !== null && !stage.autoApprove
  const approveBlocked = !planFetched
  const showAutoApprovedBadge = stage !== null && stage.autoApprove && planMarkdown.trim() !== ''
  const showRetry = stage?.status === 'failed'
  const showHookFailed = stage?.status === 'hook_failed'
  const showPaused = stage?.status === 'paused'
  const showQuotaWait = stage?.status === 'awaiting_quota'
  const pausedFromQuota = showPaused && stage?.pausedFrom === 'awaiting_quota'
  const planEmpty = planMarkdown.trim() === ''
  const version = planVersion(planMarkdown)
  const staleEntries = staleComments(allComments, stageId, 'plan', { kind: 'plan', version })
  // Пока план не загружен, живые комментарии не чужие: они неотправленные и блокируют Approve.
  const staleNotice = !planLoaded ? null : planEmpty ? (
    <StaleComments entries={staleEntries} source="previous version" unsentReason="the plan could not be loaded" />
  ) : (
    <StaleComments entries={staleEntries} source="previous version" />
  )
  const unsentWithoutPlan = planLoaded && planEmpty ? staleEntries.filter((entry) => entry.text.trim() !== '').length : 0

  // По тексту плана: тот же план открывается там же, новый сверху.
  const scrollKey = `plan:${stageId}:${version}`
  useLayoutEffect(() => {
    const top = scroll.get(scrollKey)
    if (planLoaded && !planEmpty && top !== undefined && sectionRef.current !== null) sectionRef.current.scrollTop = top
  }, [planLoaded, planEmpty, scrollKey, scroll])

  function flashButton(which: 'approve' | 'revise') {
    setClicked(which)
    window.setTimeout(() => setClicked(null), 1200)
  }

  useEffect(() => {
    // stage === null: панель смонтирована ради лейаута, fetch не нужен.
    const current = stage
    if (current === null) return

    let cancelled = false

    setPlanMarkdown('')
    setLoadedStageId(null)
    setApproval(null)
    setPlanFetched(false)
    if (runsNoAgent(current)) return

    // Ревизия приходит вместе с текстом: отдельный запрос мог бы вернуть уже новую.
    async function loadApprovalSnapshot(stageId: string) {
      try {
        const snapshot = await getApprovalSnapshot(stageId)
        if (cancelled) return
        setPlanMarkdown(snapshot.planMarkdown)
        setApproval({ runId: snapshot.runId, revision: snapshot.revision })
        setPlanFetched(true)
      } catch {
        if (cancelled) return
      }
      setLoadedStageId(stageId)
    }

    async function loadPlan(stageId: string, stageDone: boolean) {
      let response: Response
      try {
        response = await fetch(`/api/stages/${encodeURIComponent(stageId)}/plan`)
      } catch {
        // Сетевая ошибка: review-действия должны остаться доступны.
        if (!cancelled) setLoadedStageId(stageId)
        return
      }

      if (cancelled) return
      if (!response.ok) {
        setLoadedStageId(stageId)
        return
      }

      const text = await response.text()
      if (cancelled) return

      const finalText = stageDone ? text.replace(/- \[ \]/g, '- [x]') : text
      setPlanMarkdown(finalText)
      setPlanFetched(true)
      setLoadedStageId(stageId)
    }

    // Причина отказа от прошлой стадии или статуса устарела.
    setReviseError(null)
    if (conditionalApproval && current.status === 'awaiting_approval' && !current.autoApprove) {
      void loadApprovalSnapshot(current.id)
    } else {
      void loadPlan(current.id, current.status === 'done')
    }

    return () => {
      cancelled = true
    }
  }, [stage?.id, stage?.status, conditionalApproval, reloadCount])

  useEffect(() => {
    setApproveError(null)
  }, [stage?.id, stage?.status])

  async function approve() {
    if (stage === null) return
    flashButton('approve')
    setBusy(true)
    setApproveError(null)
    try {
      if (!conditionalApproval) {
        await approveStage(stage.id)
      } else if (approval !== null) {
        await approveStageExpected(stage.id, approval)
      }
    } catch (err) {
      if (err instanceof FlowApiError && err.code === APPROVAL_STALE_CODE) {
        setApproveError({ stageId: stage.id, message: 'The plan changed while you were reviewing it. Review the current version before approving.' })
        setReloadCount((count) => count + 1)
      } else {
        setApproveError({ stageId: stage.id, message: `Failed to approve: ${err instanceof Error ? err.message : String(err)}` })
      }
    } finally {
      setBusy(false)
    }
  }

  async function sendRevision(comments: DocumentComment[]) {
    if (stage === null) return
    flashButton('revise')
    const feedback = buildFeedback(comments)
    if (feedback === '') return

    // acknowledge привязан к рану и снимает только отправленные ревизии.
    const sent = comments.map(({ key, revision }) => ({ key, revision }))
    setBusy(true)
    setReviseError(null)
    try {
      await reviseStage(stage.id, feedback)
      acknowledge(sent)
    } catch (err) {
      // Стадия могла уйти из awaiting_approval или отвалилась сеть: комментарии остаются.
      setReviseError({ stageId: stage.id, message: err instanceof Error ? err.message : String(err) })
    } finally {
      setBusy(false)
    }
  }

  const retry = () => action.send(retryStage)
  const retryHook = () => action.send(retryHookStage)
  const doContinue = () => onContinue !== undefined ? onContinue() : action.send(continueStage)
  const skipHook = () => action.send(skipHookStage)

  function rememberScroll(event: UIEvent<HTMLDivElement>): void {
    scroll.set(scrollKey, event.currentTarget.scrollTop)
  }

  const actionError =
    action.error === null ? null : (
      <p className="comment-error" role="alert">
        {action.error}
      </p>
    )
  const emptyHint = stage?.failureReason !== undefined
    ? <p id="failure-reason">{stage.failureReason}</p>
    : <div id="plan-empty" className={`empty-hint${!planEmpty ? ' hidden' : ''}`}>No plan yet</div>

  function renderActions(doc: LineCommentDocumentApi): ReactNode {
    return (
      <div id="actions-section" className="section">
        {reviseError !== null && reviseError.stageId === stage?.id && (
          <p className="comment-error" role="alert">
            {`Failed to send revision: ${reviseError.message}. Try again.`}
          </p>
        )}
        {approveError !== null && approveError.stageId === stage?.id && (
          <p className="comment-error" role="alert">
            {approveError.message}
          </p>
        )}
        {planLoaded && approveBlocked && (
          <div className="actions-row">
            <p className="comment-error" role="alert">
              The plan could not be loaded, so it cannot be approved.
            </p>
            <button id="btn-reload-plan" className="btn btn-retry" type="button" onClick={() => setReloadCount((count) => count + 1)}>
              <span className="btn-label">Reload plan</span>
            </button>
          </div>
        )}
        <div className="actions-bar">
          <div id="comment-hint" className="comment-hint" data-unsent={doc.commentCount > 0 ? '' : undefined}>
            {doc.comments.length === 0 && doc.commentCount > 0
              ? `${doc.commentCount} unsent ${doc.commentCount === 1 ? 'comment' : 'comments'}${planEmpty ? '' : ' from an earlier plan version'}: ${planEmpty ? 'discard' : 'dismiss'} ${doc.commentCount === 1 ? 'it' : 'them'} to approve`
              : doc.commentCount > 0
              ? `${doc.commentCount} unsent ${doc.commentCount === 1 ? 'comment' : 'comments'}: send a revision or delete ${doc.commentCount === 1 ? 'it' : 'them'} to approve`
              : 'Comment on any line, then send a revision.'}
          </div>
          <div className="actions-row">
            <button
              id="btn-revise"
              className={`btn btn-revise${clicked === 'revise' ? ' ok' : ''}`}
              type="button"
              disabled={busy || doc.comments.length === 0 || doc.activeCommentLine !== null}
              onClick={() => void sendRevision(doc.comments)}
            >
              <span className="btn-ripple" aria-hidden="true" />
              <span className="btn-label">{doc.comments.length > 0 ? `Send revision (${doc.comments.length})` : 'Request changes'}</span>
              <span className="btn-done" aria-hidden="true">✓ Sent</span>
            </button>
            <button
              id="btn-approve"
              className={`btn btn-approve${clicked === 'approve' ? ' ok' : ''}`}
              type="button"
              disabled={busy || approveBlocked || doc.commentCount > 0 || doc.activeCommentLine !== null}
              aria-describedby="comment-hint"
              onClick={approve}
            >
              <span className="btn-ripple" aria-hidden="true" />
              <span className="btn-label">
                <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                  <path d="m3.5 8.5 3 3 6-7" />
                </svg>
                Approve plan
              </span>
              <span className="btn-done" aria-hidden="true">✓ Approved</span>
            </button>
          </div>
        </div>
      </div>
    )
  }

  return (
    <Maximizable id="plan">
      <PanelFrame title="Plan" maximizeId="plan" attention={attention}>
        {commentable && !planEmpty ? (
          <LineCommentedDocument
            key={`${stageId}:${planMarkdown}`}
            text={planMarkdown}
            specialSections={false}
            stageId={stageId}
            scope={{ kind: 'plan', version }}
            bodyId="plan-content"
            bodyClassName="markdown-body line-commented"
          >
            {(doc) => (
              <>
                <div id="plan-section" className="section" ref={sectionRef} onScroll={rememberScroll}>
                  {banner}
                  {staleNotice}
                  <div className="plan-hint-row">
                    <span>Click any line to comment</span>
                    <span>Images can be pasted into a comment</span>
                  </div>
                  {doc.body}
                  {emptyHint}
                </div>
                {renderActions(doc)}
              </>
            )}
          </LineCommentedDocument>
        ) : (
          <>
            <div id="plan-section" className="section" ref={sectionRef} onScroll={rememberScroll}>
              {banner}
              {staleNotice}
              <div id="plan-content" className="markdown-body">
                {!planEmpty && <div className="md" dangerouslySetInnerHTML={{ __html: renderMarkdown(planMarkdown) }} />}
              </div>
              {emptyHint}
            </div>

            {/* План не загрузился (пустой, 404, сеть): Approve/Send revision всё равно нужны, иначе стадию не одобрить до перезагрузки. Гейт на planLoaded, чтобы панель не мигала. */}
            {commentable && planLoaded && renderActions({ ...EMPTY_DOC, commentCount: unsentWithoutPlan })}

            {showAutoApprovedBadge && (
              <div id="auto-approved-section" className="section">
                <span className="auto-approved-badge">Auto-approved</span>
              </div>
            )}

            {showRetry && (
              <div id="retry-section" className="section">
                <div className="actions-row">
                  <button id="btn-retry" className="btn btn-retry" type="button" disabled={action.locked} onClick={retry}>
                    <span className="btn-ripple" aria-hidden="true" />
                    <span className="btn-label">Retry</span>
                    <span className="btn-done" aria-hidden="true">✓</span>
                  </button>
                </div>
                {actionError}
              </div>
            )}

            {showQuotaWait && (
              <div id="quota-section" className="section">
                {stage.quota !== undefined ? <QuotaCountdown quota={stage.quota} live={statusAvailable} /> : <p className="quota-title">Usage limit</p>}
                <p className="quota-hint">
                  The stage resumes by itself when the limit resets. If you have reset the limit, press the button: every
                  stage and helper that waits for it continues now.
                </p>
                <div className="actions-row"><LimitResetButton stage={stage} /></div>
                {actionError}
              </div>
            )}

            {showPaused && (
              <div id="paused-section" className="section">
                {pausedFromQuota && <p className="quota-title">{quotaTitle(stage.quota)}</p>}
                {!budgetHeld && (
                  <p className="paused-reason">
                    {pausedFromQuota ? quotaPausedReasonText(stage.quota, hostZone, 'stage') : pausedReasonText(stage?.pausedFrom ?? '')}
                  </p>
                )}
                {pausedFromQuota && (
                  <p className="quota-hint">Continue tries once, right now, with a fresh session; if the limit is still active, the stage waits again.</p>
                )}
                <div className="actions-row">
                  <button id="btn-continue" className="btn btn-approve" type="button" disabled={action.locked} onClick={doContinue}>
                    <span className="btn-ripple" aria-hidden="true" />
                    <span className="btn-label">Continue</span>
                    <span className="btn-done" aria-hidden="true">✓</span>
                  </button>
                  {!budgetHeld && stage !== null && <LimitResetButton stage={stage} />}
                </div>
                {actionError}
              </div>
            )}

            {showHookFailed && (
              <div id="hook-failed-section" className="section">
                <div className="actions-row">
                  <button id="btn-retry-hook" className="btn btn-retry" type="button" disabled={action.locked} onClick={retryHook}>
                    <span className="btn-ripple" aria-hidden="true" />
                    <span className="btn-label">Retry</span>
                    <span className="btn-done" aria-hidden="true">✓</span>
                  </button>
                  <button id="btn-skip-hook" className="btn btn-revise" type="button" disabled={action.locked} onClick={skipHook}>
                    <span className="btn-ripple" aria-hidden="true" />
                    <span className="btn-label">Skip</span>
                    <span className="btn-done" aria-hidden="true">✓</span>
                  </button>
                </div>
                {actionError}
              </div>
            )}
          </>
        )}
      </PanelFrame>
    </Maximizable>
  )
}

function pausedReasonText(pausedFrom: Stage['pausedFrom']): string {
  switch (pausedFrom) {
    case 'pending':
      return 'This stage is paused before its first run (auto_run: false). Click Continue to start it.'
    case 'retrying':
      return 'This stage was paused while waiting to retry.'
    case 'planning':
      return 'This stage was manually paused while it was planning.'
    case 'revising':
      return 'This stage was manually paused while it was revising.'
    default:
      return 'This stage was manually paused while it was running.'
  }
}

function buildFeedback(comments: DocumentComment[]): string {
  return comments.map(({ line, text }) => `Line ${line}: ${text}`).join('\n\n')
}

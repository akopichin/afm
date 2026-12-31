import { useCallback, useEffect, useMemo, useRef, useState, type ReactElement, type ReactNode } from 'react'
import { answerDialog, cancelDialog, FlowApiError } from '../../api/run-client'
import { commentKey, type CommentAnchor } from '../comments/comment-state'
import { useComments } from '../comments/CommentProvider'
import { PasteableTextarea } from '../pasteable-textarea'
import type { Stage } from '../../types'
import { Maximizable, useMaximize } from '../layout/Maximizable'
import { PanelFrame } from '../panel-frame/PanelFrame'
import { MarkdownRenderer } from '../plan-panel'
import {
  LineCommentedDocument,
  StaleComments,
  staleComments,
  type DocumentComment,
  type DocumentScope,
  type LineCommentDocumentApi,
} from '../plan-panel/LineCommentedDocument'
import { JumpToLatestButton } from '../jump-to-latest'
import { useStickToBottom } from '../../hooks/use-stick-to-bottom'

type DialogChannelProps = {
  stage: Stage | null
  attention?: boolean
  // Прокручивается внутри #dialog-scroll; панель ответа остаётся sticky.
  banner?: ReactNode
  scrollTarget?: { stageId: string; phase: string; id: string } | null
  // Ровно один раз после применения scrollTarget.
  onTargetConsumed?: () => void
}

type DialogEntry = {
  type?: string
  phase?: string
  question?: string
  answer?: string | null
  id?: string
  options?: string[]
  text?: string
  auto_answered?: boolean
}

// id уникален только в пределах фазы.
function questionKey(e: { phase?: string; id?: string } | null | undefined): string | undefined {
  return e == null ? undefined : `${e.phase ?? ''}/${e.id ?? ''}`
}

// Сколько ждём якорь прицельного скролла.
const TARGET_GIVE_UP_MS = 4000

export function DialogChannel({ stage, attention = false, banner, scrollTarget = null, onTargetConsumed }: DialogChannelProps): ReactElement {
  const stageId = stage?.id ?? ''
  const [entries, setEntries] = useState<DialogEntry[]>([])
  // До получения диалога живые черновики нельзя выдавать за комментарии к закрытому вопросу.
  const [loadedStageId, setLoadedStageId] = useState<string | null>(null)
  const { comments: allComments, open, edit, discard, acknowledge } = useComments()
  const [selectedOption, setSelectedOption] = useState<string | null>(null)
  // Пока есть активный вопрос, история свёрнута.
  const [historyCollapsed, setHistoryCollapsed] = useState(false)

  // Черновики в CommentProvider переживают смену вкладки, стадии и вопроса.
  const [clickedSend, setClickedSend] = useState(false)
  // submitError показывает отказ POST вместо ложного Sent.
  const [submitting, setSubmitting] = useState(false)
  const [submitError, setSubmitError] = useState<string | null>(null)
  // Сверяем с ним ответ запоздалого POST.
  const submittedIdentityRef = useRef('')
  const [flash, setFlash] = useState(false)

  const feed = useStickToBottom<HTMLDivElement>()

  const { maximizedKey } = useMaximize()
  const maximized = maximizedKey === 'dialog'

  // Поколение на уровне компонента: reload — отдельная точка входа в то же состояние.
  const requestGenRef = useRef(0)
  const lastPendingKeyRef = useRef<string | undefined>(undefined)

  const currentStageIdRef = useRef<string | null>(null)

  // Выбор сбрасывается только при смене pending (phase,id), ввод переживает poll/reload.
  const applyDialog = useCallback((data: DialogEntry[]) => {
    setEntries(data)
    setLoadedStageId(currentStageIdRef.current)
    const nextKey = questionKey(findPending(data))
    if (nextKey !== lastPendingKeyRef.current) {
      lastPendingKeyRef.current = nextKey
      setSelectedOption(null)
      setHistoryCollapsed(nextKey !== undefined)
    }
  }, [])

  // Агент может дописать вопрос или ответ в любой момент.
  useEffect(() => {
    // Без стадии не гоняем пустые опросы.
    const current = stage
    if (current === null) return

    let cancelled = false

    // Смена стадии инвалидирует её запросы и ключ pending-вопроса.
    requestGenRef.current++
    lastPendingKeyRef.current = undefined
    currentStageIdRef.current = current.id

    setEntries([])
    setLoadedStageId(null)
    setSelectedOption(null)

    const refresh = (): void => {
      // Ответы опросов могут прийти не по порядку.
      const requestId = ++requestGenRef.current
      void loadDialog(current.id).then((data) => {
        if (cancelled) return
        if (requestId !== requestGenRef.current) return
        if (data === null) return // транзиентная ошибка: держим последнее успешное состояние
        applyDialog(data)
      })
    }

    refresh()
    const interval = window.setInterval(refresh, 2000)

    return () => {
      cancelled = true
      window.clearInterval(interval)
      // reload() прежней стадии не должен применять результат после переключения.
      currentStageIdRef.current = null
    }
  }, [stage?.id, applyDialog])

  const pending = useMemo(() => findPending(entries), [entries])
  submittedIdentityRef.current = `${stage?.id}|${questionKey(pending)}`
  // Ошибка и Sent относятся к конкретному вопросу.
  useEffect(() => {
    setSubmitError(null)
    setClickedSend(false)
  }, [stage?.id, questionKey(pending)])
  // Ключ (стадия, фаза, id вопроса) отделяет свободный ответ от других вопросов.
  const questionScope: Extract<DocumentScope, { kind: 'question' }> | null =
    pending === null ? null : { kind: 'question', phase: pending.phase ?? '', questionId: pending.id ?? '' }
  const answerAnchor: CommentAnchor | null =
    questionScope === null ? null : { kind: 'question', stageId, phase: questionScope.phase, questionId: questionScope.questionId, line: null }
  const answerKey = answerAnchor === null ? null : commentKey(answerAnchor)
  const answerEntry = answerKey === null ? undefined : allComments.find((entry) => entry.key === answerKey)
  const customText = answerEntry?.text ?? ''
  // hasDialog держит панель видимой, пока fetch истории не догнал сервер.
  const hasContent = stage !== null && (entries.length > 0 || stage.status === 'awaiting_user_input' || stage.hasDialog)
  const hasAnswered = entries.some((entry) => entry.answer !== null && entry.answer !== undefined)
  const jumpToBottom = feed.jumpToBottom
  const releaseStick = feed.release

  // Объявлен до эффекта автопрыжка к pending: тот читает retainedTarget, чтобы уступить.
  const [retainedTarget, setRetainedTarget] = useState<{ stageId: string; phase: string; id: string } | null>(null)
  useEffect(() => {
    if (scrollTarget !== null && stage !== null && scrollTarget.stageId === stage.id) {
      setRetainedTarget(scrollTarget)
    } else {
      setRetainedTarget(null)
    }
  }, [scrollTarget, stage?.id])

  // Через ref: очистка цели не должна перезапускать pending-эффект и стирать прицельный скролл.
  const retainedTargetRef = useRef(retainedTarget)
  retainedTargetRef.current = retainedTarget

  // Через ref: смена идентичности колбэка не должна перезапускать таймер отказа.
  const onTargetConsumedRef = useRef(onTargetConsumed)
  onTargetConsumedRef.current = onTargetConsumed

  useEffect(() => {
    if (retainedTarget === null) return
    const timeoutId = window.setTimeout(() => {
      setRetainedTarget(null)
      onTargetConsumedRef.current?.()
    }, TARGET_GIVE_UP_MS)
    return () => window.clearTimeout(timeoutId)
  }, [retainedTarget])

  // rAF: после layout, чтобы scrollHeight был финальным.
  useEffect(() => {
    if (pending === null) return
    const target = retainedTargetRef.current
    if (target !== null && !(target.phase === pending.phase && target.id === pending.id)) return
    const handle = requestAnimationFrame(() => jumpToBottom())
    return () => cancelAnimationFrame(handle)
  }, [questionKey(pending), jumpToBottom])

  useEffect(() => {
    if (pending === null) return
    setFlash(true)
    const t = window.setTimeout(() => setFlash(false), 2500)
    return () => window.clearTimeout(t)
  }, [questionKey(pending)])

  // Развёрнутая панель должна показать хвост диалога.
  useEffect(() => {
    if (!maximized) return
    const handle = requestAnimationFrame(() => jumpToBottom())
    return () => cancelAnimationFrame(handle)
  }, [maximized, jumpToBottom])

  useEffect(() => {
    if (retainedTarget === null) return

    if (pending !== null && pending.phase === retainedTarget.phase && pending.id === retainedTarget.id) {
      const el = document.getElementById('dialog-pending')
      if (el !== null) {
        el.scrollIntoView({ block: 'start' })
        setRetainedTarget(null)
        onTargetConsumed?.()
        return
      }
    }

    const el = document.getElementById(`qa-${retainedTarget.phase}-${retainedTarget.id}`)
    if (el !== null) {
      // Отпускаем прилипание к низу до скролла, иначе stick-to-bottom отменил бы переход.
      releaseStick()
      el.scrollIntoView({ block: 'start' })
      setRetainedTarget(null)
      onTargetConsumed?.()
    }
    // При промахе цель не чистим: следующий опрос /dialog повторит попытку.
  }, [entries, pending, retainedTarget, onTargetConsumed, releaseStick])

  if (!hasContent) return <></>

  async function reload() {
    // Стадию проверяем и до, и после await.
    const stageId = stage?.id
    if (stageId === undefined || stageId !== currentStageIdRef.current) return
    const requestId = ++requestGenRef.current
    const data = await loadDialog(stageId)
    if (stageId !== currentStageIdRef.current) return
    if (requestId !== requestGenRef.current) return // superseded by a newer request
    if (data === null) return // транзиентная ошибка — сохраняем последнее успешное состояние
    applyDialog(data)
  }

  async function sendAnswer() {
    if (stage === null) return
    const question = pending
    if (question === null || question.id === undefined) return

    // Уходит то, что пользователь трогал последним: ввод снимает выбор.
    const trimmed = customText.trim()
    let answer: string | null = null
    let fromOptions = false

    if (selectedOption !== null) {
      answer = selectedOption
      fromOptions = true
    } else if (trimmed !== '') {
      answer = trimmed
    } else {
      return
    }

    const sent = fromOptions || answerEntry === undefined ? [] : [{ key: answerEntry.key, revision: answerEntry.revision }]
    await submitAnswer(stage.id, question, answer, fromOptions, sent, 'failed to send answer')
  }

  // AFM принимает свободный ответ на любой вопрос.
  async function sendFeedback(comments: DocumentComment[]) {
    if (stage === null) return
    const question = pending
    if (question === null || question.id === undefined) return

    const feedback = buildFeedback(comments, question.question ?? '')
    if (feedback === '') return

    const sent = comments.map(({ key, revision }) => ({ key, revision }))
    await submitAnswer(stage.id, question, feedback, false, sent, 'failed to send feedback')
  }

  // Успех и ошибку показываем, только если панель всё ещё на том же вопросе той же стадии.
  async function submitAnswer(
    stageId: string,
    question: DialogEntry,
    answer: string,
    fromOptions: boolean,
    sent: { key: string; revision: number }[],
    failureText: string,
  ) {
    if (submitting) return // не даём второму клику отправить дубликат (→ 409)
    const identity = `${stageId}|${questionKey(question)}`
    const isCurrent = () => identity === submittedIdentityRef.current
    setSubmitting(true)
    setSubmitError(null)
    try {
      await answerDialog(stageId, question.phase ?? '', question.id ?? '', answer, fromOptions)
      acknowledge(sent) // снимает только отправленные ревизии этого рана
      if (isCurrent()) {
        setClickedSend(true)
        window.setTimeout(() => setClickedSend(false), 1200)
      }
      await reload()
    } catch (e) {
      if (isCurrent()) setSubmitError(e instanceof Error ? e.message : failureText)
      if (e instanceof FlowApiError && e.code === 'answer_out_of_order') {
        await reload()
      }
    } finally {
      setSubmitting(false)
    }
  }

  function cancel() {
    if (stage === null) return
    if (!window.confirm('Cancel stage?')) return
    void cancelDialog(stage.id)
  }

  // Набранный текст остаётся черновиком.
  function selectOption(option: string) {
    setSelectedOption(option)
  }

  function onCustomInput(value: string) {
    if (answerAnchor === null || answerKey === null) return
    if (value === '') {
      discard(answerKey)
      return
    }
    if (answerEntry === undefined) open(answerKey, { anchor: answerAnchor, quote: '' })
    edit(answerKey, value)
    setSelectedOption(null)
  }

  function renderPending(doc: LineCommentDocumentApi): ReactNode {
    if (pending === null) return null
    const hasFeedback = doc.commentCount > 0
    const editingComment = doc.activeCommentLine !== null
    return (
      <>
        {doc.body}

        {!hasFeedback && (
          <>
            <div className={`dialog-options${selectedOption !== null ? ' dimmed' : ''}`}>
              {(pending.options ?? []).map((option, index) => {
                const selected = selectedOption === option
                // "Заголовок — описание"; без разделителя вся строка заголовок.
                const sep = option.indexOf(' — ')
                const title = sep >= 0 ? option.slice(0, sep) : option
                const desc = sep >= 0 ? option.slice(sep + 3) : ''
                return (
                  <button
                    key={option}
                    type="button"
                    className={selected ? 'selected' : ''}
                    aria-pressed={selected}
                    disabled={submitting}
                    style={{ animationDelay: `${index * 40}ms` }}
                    onClick={() => selectOption(option)}
                  >
                    <span className="dialog-option-radio" aria-hidden="true" />
                    <span className="dialog-option-body">
                      <span className="dialog-option-title">{title}</span>
                      {desc !== '' && <span className="dialog-option-desc">{desc}</span>}
                    </span>
                  </button>
                )
              })}
            </div>

            <PasteableTextarea
              stageId={stageId}
              className="dialog-custom"
              placeholder="Or type your own answer…"
              value={customText}
              onChange={onCustomInput}
              allowFileReferences
              onSubmit={() => {
                // Enter is a keyboard submit path that a disabled SEND button does not intercept.
                if (editingComment) return
                void sendAnswer()
              }}
            />
          </>
        )}

        <div className="dialog-actions">
          <span className="dialog-hint">
            The agent is waiting for your answer.
          </span>
          <button className="btn btn-cancel-dialog" type="button" onClick={cancel}>
            CANCEL STAGE
          </button>
          {!hasFeedback ? (
            <button
              className={`btn btn-send${clickedSend ? ' ok' : ''}`}
              type="button"
              disabled={editingComment || submitting}
              onClick={sendAnswer}
            >
              <span className="btn-ripple" aria-hidden="true" />
              <span className="btn-label">Send answer →</span>
              <span className="btn-done" aria-hidden="true">✓ Sent</span>
            </button>
          ) : (
            <button
              className={`btn btn-send${clickedSend ? ' ok' : ''}`}
              type="button"
              disabled={submitting || editingComment}
              onClick={() => void sendFeedback(doc.comments)}
            >
              <span className="btn-ripple" aria-hidden="true" />
              <span className="btn-label">{`Send feedback (${doc.commentCount})`}</span>
              <span className="btn-done" aria-hidden="true">✓ Sent</span>
            </button>
          )}
        </div>
        {submitError !== null && (
          <div className="dialog-error" role="alert">
            {`Failed to send: ${submitError}. Try again.`}
          </div>
        )}
      </>
    )
  }


  return (
    <Maximizable id="dialog">
      <PanelFrame title="Communication channel" maximizeId="dialog" attention={attention}>
        <div id="dialog-section" className="section">
          <div id="dialog-scroll" className="dialog-scroll" ref={feed.ref}>
            {banner}
            <div id="dialog-history" className={`dialog-history${pending !== null && historyCollapsed ? ' collapsed' : ''}`}>
              {renderHistory(entries)}
            </div>

            {loadedStageId === stageId && (
              <StaleComments entries={staleComments(allComments, stageId, 'question', questionScope)} source="previous question" />
            )}

            {pending !== null && (
              <div id="dialog-pending" className={`dialog-pending${flash ? ' dialog-flash' : ''}`}>
                <LineCommentedDocument
                  key={`${stageId}::${pending.phase ?? ''}::${pending.id ?? ''}::${pending.question ?? ''}`}
                  text={pending.question ?? ''}
                  specialSections={false}
                  stageId={stageId}
                  scope={{ kind: 'question', phase: pending.phase ?? '', questionId: pending.id ?? '' }}
                  beforeOpen={releaseStick}
                  bodyClassName="dialog-question line-commented"
                >
                  {(doc) => renderPending(doc)}
                </LineCommentedDocument>
              </div>
            )}

            {!feed.stick && <JumpToLatestButton onClick={feed.jumpToBottom} raised />}
          </div>

          {hasAnswered && (
            <button
              id="dialog-toggle"
              className="dialog-toggle"
              type="button"
              onClick={() => setHistoryCollapsed((prev) => !prev)}
            >
              {historyCollapsed ? '▾ EXPAND HISTORY' : '▴ COLLAPSE HISTORY'}
            </button>
          )}
        </div>
      </PanelFrame>
    </Maximizable>
  )
}

function buildFeedback(comments: DocumentComment[], question: string): string {
  const lines = question.split('\n')

  return comments.map(({ line, text }) => `> ${lines[line - 1] ?? ''}\nLine ${line}: ${text}`).join('\n\n')
}

function renderHistory(entries: DialogEntry[]): ReactNode[] {
  const nodes: ReactNode[] = []
  let lastPhase = ''

  // Ключ phase/id сохраняет DOM при вставке записей: по index прыгал бы скролл.
  entries.forEach((entry) => {
    if (entry.phase !== undefined && entry.phase !== lastPhase) {
      lastPhase = entry.phase
      nodes.push(
        <div className="phase-divider" key={`phase-${entry.phase}`}>
          {entry.phase}
        </div>,
      )
    }

    // «Мысли» агента не показываем: они дублируют панель log.
    if (entry.type === 'agent_text') {
      return
    }

    if (entry.answer !== null && entry.answer !== undefined) {
      nodes.push(
        <div
          className={`qa${entry.auto_answered === true ? ' qa-auto' : ''}`}
          key={`qa-${entry.phase ?? ''}-${entry.id ?? ''}`}
          id={`qa-${entry.phase ?? ''}-${entry.id ?? ''}`}
        >
          <div className="q">
            <MarkdownRenderer source={entry.question ?? ''} />
          </div>
          <div className="a">
            {entry.auto_answered === true && (
              <span className="auto-answered-badge" title="Answered automatically by afm">⚙</span>
            )}
            {`→ ${entry.answer}`}
          </div>
        </div>,
      )
    }
  })

  return nodes
}

function findPending(entries: DialogEntry[]): DialogEntry | null {
  for (let i = entries.length - 1; i >= 0; i--) {
    const entry = entries[i]
    if (entry === undefined) continue
    if (entry.type === 'agent_text') continue
    if (entry.answer === null || entry.answer === undefined) return entry
  }

  return null
}

// null при временной ошибке, чтобы не затирать историю пустым списком.
async function loadDialog(stageId: string): Promise<DialogEntry[] | null> {
  let response: Response
  try {
    response = await fetch(`/api/stages/${encodeURIComponent(stageId)}/dialog`)
  } catch {
    return null
  }

  if (!response.ok) return null

  const data: unknown = await response.json()

  return Array.isArray(data) ? (data as DialogEntry[]) : []
}

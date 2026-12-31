import { createContext, useCallback, useContext, useMemo, useRef, useState, type ReactNode } from 'react'
import { useRetryableSubmit } from '../../hooks/use-retryable-submit'
import { useRunEpoch } from '../../hooks/use-run-epoch'
import {
  acknowledgeSent,
  discardComment,
  editComment,
  emptyCommentState,
  foldComment,
  foldFileComments,
  listComments,
  openComment,
  reanchorComment,
  rememberRecipient,
  saveAndFoldComment,
  saveComment,
  setCommentRecipient,
  type CommentEntry,
  type CommentInit,
  type CommentState,
  type Reanchor,
  type SentRevision,
} from './comment-state'

// Зафиксирован в момент Send: повтор шлёт ровно его, новый ввод — следующая редакция.
export type FrozenSend = {
  recipientId: string
  route: 'mesh' | 'assistant'
  originStage: string
  body: string
  revisions: SentRevision[]
}

// Может выполняться после закрытия Files: не зависеть от размонтируемых компонентов.
export type Deliver = (frozen: Readonly<FrozenSend>, requestId: string) => Promise<unknown>

export type CommentsApi = {
  comments: CommentEntry[]
  lastRecipientId: string
  open: (key: string, init: CommentInit) => void
  edit: (key: string, text: string) => void
  save: (key: string) => void
  fold: (key: string) => void
  // Ссылка стабильна между рендерами.
  foldFile: (root: string, path: string) => void
  // Пустой текст сохранённое не меняет.
  saveAndFold: (key: string) => void
  discard: (key: string) => void
  setRecipient: (key: string, recipientId: string) => void
  reanchor: (key: string, target: Reanchor) => void
  // Существующие комментарии не меняет.
  rememberRecipient: (recipientId: string) => void
  // Живёт в ране, переживает размонтирование панели.
  scroll: { get: (key: string) => number | undefined; set: (key: string, top: number) => void }
  // Снимает только захваченные ревизии; привязана к эпохе, вызов прошлого рана новый не тронет.
  acknowledge: (sent: readonly SentRevision[]) => void
  send: {
    pending: boolean
    error: string | null
    operation: Readonly<FrozenSend> | null
    accepted: { count: number; recipientId: string } | null
    // Игнорируется, пока есть неразрешённая операция: её разрешают retry или cancel.
    start: (frozen: FrozenSend, deliver: Deliver) => void
    retry: () => void
    cancel: () => void
    dismissAccepted: () => void
  }
}

type Accepted = { count: number; recipientId: string }
// Смена рана сбрасывает всё.
type RunComments = { comments: CommentState; operation: Readonly<FrozenSend> | null; accepted: Accepted | null }

function emptyRun(epoch: number): RunComments {
  return { comments: emptyCommentState(epoch), operation: null, accepted: null }
}

const CommentContext = createContext<CommentsApi | null>(null)

export function useComments(): CommentsApi {
  const api = useContext(CommentContext)
  if (api === null) throw new Error('useComments must be used inside CommentProvider')
  return api
}

// Монтируется выше Files, поэтому его закрытие не отменяет запрос и не теряет текст.
export function CommentProvider({ runId, children }: { runId: string; children: ReactNode }): React.ReactElement {
  const epoch = useRunEpoch(runId)
  const [run, setRun] = useState(() => emptyRun(epoch))
  if (run.comments.epoch !== epoch) setRun(emptyRun(epoch))

  const updateComments = useCallback((change: (s: CommentState) => CommentState) => {
    setRun((r) => ({ ...r, comments: change(r.comments) }))
  }, [])

  // Фенс по epoch: ответ прошлого рана не вызовет onSuccess в новом.
  const submitter = useRetryableSubmit<FrozenSend>('comments', String(epoch))
  const { submit } = submitter
  const deliverRef = useRef<Deliver | null>(null)

  const launch = useCallback(
    (frozen: FrozenSend, deliver: Deliver) => {
      // Пишем внутри send: второй Send при pending не подменит ни пакет, ни deliver.
      submit(
        frozen,
        (payload, requestId) => {
          deliverRef.current = deliver
          setRun((r) => ({ ...r, operation: payload, accepted: null }))
          return deliver(payload, requestId)
        },
        {
          onSuccess: () =>
            setRun((r) => ({
              comments: acknowledgeSent(r.comments, epoch, frozen.revisions),
              operation: null,
              accepted: { count: frozen.revisions.length, recipientId: frozen.recipientId },
            })),
        },
      )
    },
    [submit, epoch],
  )

  const { operation } = run
  const start = useCallback(
    (frozen: FrozenSend, deliver: Deliver) => {
      if (operation === null) launch(frozen, deliver)
    },
    [operation, launch],
  )
  const retry = useCallback(() => {
    const deliver = deliverRef.current
    if (operation !== null && deliver !== null) launch(operation, deliver)
  }, [operation, launch])

  // Не влияет на рендер, поэтому ref.
  const scrollRef = useRef({ epoch, tops: new Map<string, number>() })
  if (scrollRef.current.epoch !== epoch) scrollRef.current = { epoch, tops: new Map() }
  const scroll = useMemo(
    () => ({
      get: (key: string) => scrollRef.current.tops.get(key),
      set: (key: string, top: number) => void scrollRef.current.tops.set(key, top),
    }),
    [],
  )

  const acknowledge = useCallback(
    (sent: readonly SentRevision[]) => updateComments((s) => acknowledgeSent(s, epoch, sent)),
    [updateComments, epoch],
  )

  const foldFile = useCallback(
    (root: string, path: string) => updateComments((s) => foldFileComments(s, root, path)),
    [updateComments],
  )

  const cancel = useCallback(() => setRun((r) => ({ ...r, operation: null })), [])
  const dismissAccepted = useCallback(() => setRun((r) => ({ ...r, accepted: null })), [])

  const api = useMemo<CommentsApi>(
    () => ({
      comments: listComments(run.comments),
      lastRecipientId: run.comments.lastRecipientId,
      open: (key, init) => updateComments((s) => openComment(s, key, init)),
      edit: (key, text) => updateComments((s) => editComment(s, key, text)),
      save: (key) => updateComments((s) => saveComment(s, key)),
      fold: (key) => updateComments((s) => foldComment(s, key)),
      foldFile,
      saveAndFold: (key) => updateComments((s) => saveAndFoldComment(s, key)),
      discard: (key) => updateComments((s) => discardComment(s, key)),
      setRecipient: (key, recipientId) => updateComments((s) => setCommentRecipient(s, key, recipientId)),
      reanchor: (key, target) => updateComments((s) => reanchorComment(s, key, target)),
      rememberRecipient: (recipientId) => updateComments((s) => rememberRecipient(s, recipientId)),
      scroll,
      acknowledge,
      send: {
        pending: submitter.pending,
        error: operation === null ? null : submitter.error,
        operation,
        accepted: run.accepted,
        start,
        retry,
        cancel,
        dismissAccepted,
      },
    }),
    [run, operation, submitter.pending, submitter.error, updateComments, foldFile, scroll, acknowledge, start, retry, cancel, dismissAccepted],
  )

  return <CommentContext.Provider value={api}>{children}</CommentContext.Provider>
}

import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import {
  getConversation as defaultGetConversation,
  interrupt as defaultInterrupt,
  removeQueued as defaultRemoveQueued,
  sendMessage as defaultSendMessage,
  streamUrl,
  SideAgentApiError,
  type ConversationResponse,
  type RemoveResponse,
  type SendResponse,
} from '../../api/side-agent-client'
import {
  SIDE_AGENT_EVENT_TYPES,
  errorCodeToMessage,
  parseSideAgentEvent,
  type SideAgentEvent,
} from '../../types/side-agent'
import { buildReplyBody } from '../../lib/quote'
import { projectSideAgent, type ActiveTurnSource, type QueuedMessage } from './side-agent-projection'

// SSE за инъектируемой функцией, чтобы тесты слали события вручную.
export type StreamHandlers = {
  onEvent: (raw: unknown) => void
  onError: () => void
}
export type StreamHandle = { close: () => void }
export type StreamOpener = (afterSeq: number, handlers: StreamHandlers) => StreamHandle

export type SideAgentDeps = {
  getConversation: (afterSeq?: number, limit?: number) => Promise<ConversationResponse>
  sendMessage: (clientMessageId: string, text: string, stageId?: string) => Promise<SendResponse>
  interrupt: (turnId: string) => Promise<void>
  removeQueued: (messageId: string) => Promise<RemoveResponse>
  openStream: StreamOpener
}

// EventSource переподключается сам с Last-Event-ID (на сервере приоритетнее after_seq).
export function defaultStreamOpener(afterSeq: number, handlers: StreamHandlers): StreamHandle {
  const es = new EventSource(streamUrl(afterSeq))
  const listener = (ev: MessageEvent): void => {
    try {
      handlers.onEvent(JSON.parse(ev.data as string))
    } catch {
      // битый кадр пропускаем
    }
  }
  for (const type of SIDE_AGENT_EVENT_TYPES) es.addEventListener(type, listener as EventListener)
  es.onerror = (): void => handlers.onError()
  return { close: () => es.close() }
}

const DEFAULT_DEPS: SideAgentDeps = {
  getConversation: defaultGetConversation,
  sendMessage: defaultSendMessage,
  interrupt: defaultInterrupt,
  removeQueued: defaultRemoveQueued,
  openStream: defaultStreamOpener,
}

export type QueueRemoval = { status: 'removing' } | { status: 'error'; message: string }

export type SideAgentApi = {
  events: SideAgentEvent[]
  requestState: 'idle' | 'running'
  activeSource: ActiveTurnSource
  queue: QueuedMessage[]
  removal: Readonly<Record<string, QueueRemoval>>
  removeQueued: (messageId: string) => void
  submitting: boolean
  unavailable: boolean
  command: string
  commandName: string | undefined
  draft: string
  setDraft: (value: string) => void
  isOpen: boolean
  open: () => void
  close: () => void
  unseenResult: boolean
  error: string | null
  send: (text: string) => Promise<void>
  // id и тело задаёт вызывающий; отказ уходит в reject, не в error модалки, композер не трогается.
  sendExact: (clientMessageId: string, body: string) => Promise<void>
  interrupt: () => void
  quote: string | null
  openWith: (quote: string) => void
  clearQuote: () => void
  // Defaults to currentStageId; an override via setContextStageId is forgotten when the window closes.
  contextStageId: string
  setContextStageId: (stageId: string) => void
}

// 202 получен, но обработки не будет: для вызывающего это отказ.
function receiptFailure(resp: SendResponse): SideAgentApiError {
  return new SideAgentApiError(202, resp.errorCode)
}

function newClientMessageId(): string {
  const c = globalThis.crypto
  if (typeof c?.randomUUID === 'function') return c.randomUUID()
  return `m-${Date.now()}-${Math.random().toString(16).slice(2)}`
}

// Ленивое соединение: SSE живёт, пока окно открыто или идёт запрос.
export function useSideAgent(runId: string, enabled: boolean, deps: SideAgentDeps = DEFAULT_DEPS, currentStageId = ''): SideAgentApi {
  const [events, setEvents] = useState<SideAgentEvent[]>([])
  const [requestState, setRequestState] = useState<'idle' | 'running'>('idle')
  const [unavailable, setUnavailable] = useState(false)
  const [command, setCommand] = useState('')
  const [commandName, setCommandName] = useState<string | undefined>(undefined)
  const [draft, setDraftState] = useState('')
  // Квитанция чистит поле, только если после отправки правок не было.
  const draftRevRef = useRef(0)
  const setDraft = useCallback((value: string) => {
    draftRevRef.current += 1
    setDraftState(value)
  }, [])
  const [isOpen, setIsOpen] = useState(false)
  const [unseenResult, setUnseenResult] = useState(false)
  // 'turn' снимает следующий turn_accepted; 'message' только новый submit или смена run.
  const [error, setError] = useState<{ message: string; scope: 'turn' | 'message' } | null>(null)
  const [submitting, setSubmitting] = useState(0)
  const [removal, setRemoval] = useState<Record<string, QueueRemoval>>({})
  const [quote, setQuote] = useState<string | null>(null)
  // null: следовать currentStageId.
  const [contextOverride, setContextOverride] = useState<string | null>(null)

  const cursorRef = useRef(0)
  const genRef = useRef(0)
  // Монотонная ревизия операций в пределах одной беседы.
  const opRef = useRef(0)
  const runIdRef = useRef(runId)
  // Тот же payload переиспользует id, только если провалился без квитанции; более старый submit не меняет запись.
  const lastSubmitRef = useRef<{ id: string; body: string; stageId: string; failed: boolean } | null>(null)
  // Порядок POST = порядок вызовов.
  const submitChainRef = useRef<Promise<void>>(Promise.resolve())
  const removingRef = useRef(new Set<string>())
  const streamRef = useRef<StreamHandle | null>(null)
  // Через ref, чтобы идентичность объекта не перезапускала connection-эффект.
  const depsRef = useRef(deps)
  depsRef.current = deps
  const isOpenRef = useRef(isOpen)
  isOpenRef.current = isOpen
  const requestStateRef = useRef(requestState)
  requestStateRef.current = requestState
  const projection = useMemo(() => projectSideAgent(events), [events])
  const projectionRef = useRef(projection)
  projectionRef.current = projection
  const quoteRef = useRef(quote)
  quoteRef.current = quote
  // Сравниваем поколение, а не строку: другое вложение может совпасть текстом и быть стёрто по ошибке.
  const quoteGenRef = useRef(0)

  // The ref lets send() snapshot it before its await, so a later currentStageId change can't alter it.
  const contextStageId = contextOverride ?? currentStageId
  const contextStageIdRef = useRef(contextStageId)
  contextStageIdRef.current = contextStageId

  useEffect(() => {
    if (!isOpen) setContextOverride(null)
  }, [isOpen])

  // layout-эффект, чтобы инвалидация прошла до connection-эффекта.
  useLayoutEffect(() => {
    if (runIdRef.current === runId) return
    runIdRef.current = runId
    genRef.current += 1
    streamRef.current?.close()
    streamRef.current = null
    cursorRef.current = 0
    lastSubmitRef.current = null
    submitChainRef.current = Promise.resolve()
    removingRef.current.clear()
    setSubmitting(0)
    setRemoval({})
    setEvents([])
    setRequestState('idle')
    setUnavailable(false)
    setCommand('')
    setCommandName(undefined)
    setDraft('')
    setUnseenResult(false)
    setError(null)
    setQuote(null)
    quoteGenRef.current += 1
  }, [runId])

  // Дедуп по монотонному seq.
  const ingest = useCallback((incoming: SideAgentEvent[]): void => {
    const fresh = incoming.filter((e) => e.seq > cursorRef.current)
    if (fresh.length === 0) return
    for (const e of fresh) if (e.seq > cursorRef.current) cursorRef.current = e.seq
    setEvents((prev) => [...prev, ...fresh])
    for (const e of fresh) {
      if (e.type === 'turn_accepted') setError((cur) => (cur?.scope === 'turn' ? null : cur))
      if (e.type === 'message_failed' && !isOpenRef.current) setUnseenResult(true)
      if (e.type === 'turn_accepted' || e.type === 'turn_started') {
        setRequestState('running')
      } else if (e.type === 'turn_completed' || e.type === 'turn_failed' || e.type === 'turn_interrupted') {
        setRequestState('idle')
        if (!isOpenRef.current) setUnseenResult(true)
        if (e.type === 'turn_failed') setError({ message: errorCodeToMessage(e.data.code), scope: 'turn' })
      }
    }
  }, [])

  // Общий для connection-эффекта и догона после idle-ответа идемпотентного send.
  const syncHistory = useCallback(async (shouldApply: () => boolean): Promise<void> => {
    // Очередь выводится из полного журнала: нужны все страницы.
    for (;;) {
      const before = cursorRef.current
      const resp = await depsRef.current.getConversation(before)
      // Снапшот позади курсора: live-события ушли вперёд.
      if (!shouldApply() || resp.lastSeq < cursorRef.current) return
      setUnavailable(resp.unavailable)
      setCommand(resp.command)
      setCommandName(resp.commandName)
      ingest(resp.events)
      // Пачка событий могла не покрыть состояние (running-ход за курсором).
      setRequestState(resp.state)
      if (!resp.hasMore || cursorRef.current === before) return
    }
  }, [ingest])

  // Закрытие окна не рвёт соединение, пока идёт запрос или очередь не пуста.
  const keepAlive = enabled && (isOpen || requestState === 'running' || projection.queue.length > 0)
  useEffect(() => {
    if (!keepAlive) {
      streamRef.current?.close()
      streamRef.current = null
      return
    }
    let active = true
    const gen = genRef.current
    const op = opRef.current
    const connect = (): void => {
      if (!active || gen !== genRef.current || streamRef.current !== null) return
      streamRef.current = depsRef.current.openStream(cursorRef.current, {
        onEvent: (raw) => {
          if (gen !== genRef.current) return
          const ev = parseSideAgentEvent(raw)
          if (ev !== null) ingest([ev])
        },
        onError: () => {
        },
      })
    }
    // Если догон не удался, всё равно подписываемся.
    syncHistory(() => active && gen === genRef.current && op === opRef.current)
      .catch(() => {})
      .finally(() => {
        if (active && gen === genRef.current) connect()
      })
    return () => {
      active = false
      streamRef.current?.close()
      streamRef.current = null
    }
  }, [keepAlive, runId, syncHistory])

  // Принятое это новейшая операция: op++ отсекает устаревший догон; один догон нужен и при закрытом окне.
  const acceptReceipt = useCallback(
    (resp: SendResponse, gen: number): void => {
      opRef.current += 1
      const op = opRef.current
      if (resp.state === 'running') setRequestState('running')
      syncHistory(() => gen === genRef.current && op === opRef.current).catch(() => {})
    },
    [syncHistory],
  )

  // Задача, чей run успел смениться, не выполняется.
  const serialize = useCallback((task: () => Promise<void>): Promise<void> => {
    const gen = genRef.current
    setSubmitting((n) => n + 1)
    const run = submitChainRef.current.then(() => {
      if (gen !== genRef.current) throw new Error('Run changed')
      return task()
    })
    submitChainRef.current = run.then(() => {}, () => {})
    return run.finally(() => {
      if (gen === genRef.current) setSubmitting((n) => n - 1)
    })
  }, [])

  const send = useCallback(
    (text: string): Promise<void> => {
      if (!enabled) return Promise.resolve()
      const gen = genRef.current
      // Успешный ответ снимает только реально отправленную цитату, а не прикреплённую во время await.
      const sentQuote = quoteRef.current
      const sentQuoteGen = quoteGenRef.current
      // Snapshot before the await.
      const sentStageId = contextStageIdRef.current
      const sentDraftRev = draftRevRef.current
      const body = buildReplyBody(sentQuote, text)
      const prev = lastSubmitRef.current
      const clientMessageId = prev?.failed && prev.body === body && prev.stageId === sentStageId ? prev.id : newClientMessageId()
      const submit = { id: clientMessageId, body, stageId: sentStageId, failed: false }
      lastSubmitRef.current = submit
      setError(null)
      return serialize(async () => {
        let received = false
        try {
          const resp = await depsRef.current.sendMessage(clientMessageId, body, sentStageId)
          if (gen !== genRef.current) return
          received = true
          acceptReceipt(resp, gen)
          if (resp.messageState === 'failed') throw receiptFailure(resp)
          // Набранное, пока 202 в полёте (даже тот же текст), сохраняется.
          if (draftRevRef.current === sentDraftRev) setDraftState((cur) => (cur === text ? '' : cur))
          // Только если поколение не менялось.
          if (quoteGenRef.current === sentQuoteGen) setQuote(null)
        } catch (err: unknown) {
          if (gen !== genRef.current) return
          // Без квитанции повтор переиспользует id; принятое (и failed) повтором не исправить.
          if (!received && lastSubmitRef.current === submit) lastSubmitRef.current = { ...submit, failed: true }
          const code = err instanceof SideAgentApiError ? err.code : undefined
          setError({ message: code !== undefined ? errorCodeToMessage(code) : 'Request failed', scope: 'message' })
        }
      }).catch(() => {})
    },
    [enabled, serialize, acceptReceipt],
  )

  const sendExact = useCallback(
    async (clientMessageId: string, body: string): Promise<void> => {
      if (!enabled) throw new Error('Assistant unavailable')
      const gen = genRef.current
      await serialize(async () => {
        const resp = await depsRef.current.sendMessage(clientMessageId, body)
        // Ран сменился во время запроса.
        if (gen !== genRef.current) return
        acceptReceipt(resp, gen)
        if (resp.messageState === 'failed') throw receiptFailure(resp)
      })
    },
    [enabled, serialize, acceptReceipt],
  )

  const removeQueued = useCallback(
    (messageId: string): void => {
      if (removingRef.current.has(messageId)) return
      const gen = genRef.current
      removingRef.current.add(messageId)
      setRemoval((r) => ({ ...r, [messageId]: { status: 'removing' } }))
      const settle = (next: QueueRemoval | null): void => {
        removingRef.current.delete(messageId)
        setRemoval(({ [messageId]: _dropped, ...rest }) => (next === null ? rest : { ...rest, [messageId]: next }))
      }
      const catchUp = (): Promise<void> => {
        opRef.current += 1
        const op = opRef.current
        return syncHistory(() => gen === genRef.current && op === opRef.current).catch(() => {})
      }
      depsRef.current.removeQueued(messageId).then(
        async () => {
          if (gen !== genRef.current) return
          // Ждём догон, чтобы запись не мигнула.
          await catchUp()
          if (gen === genRef.current) settle(null)
        },
        async (err: unknown) => {
          if (gen !== genRef.current) return
          const code = err instanceof SideAgentApiError ? err.code : undefined
          const message = code !== undefined ? errorCodeToMessage(code) : 'Request failed'
          settle({ status: 'error', message })
          // Гонка с claim: запись уже в ходе.
          if (code === 'message_not_queued') {
            setError({ message, scope: 'message' })
            await catchUp()
          }
        },
      ).catch(() => {})
    },
    [syncHistory],
  )

  const interruptTurn = useCallback((): void => {
    const { activeTurnId, activeSource } = projectionRef.current
    if (requestStateRef.current !== 'running' || activeSource?.kind !== 'modal') return
    const gen = genRef.current
    void depsRef.current.interrupt(activeTurnId).catch((err: unknown) => {
      if (gen !== genRef.current) return
      const code = err instanceof SideAgentApiError ? err.code : undefined
      setError({ message: code !== undefined ? errorCodeToMessage(code) : 'Request failed', scope: 'turn' })
    })
  }, [])

  const open = useCallback((): void => {
    setIsOpen(true)
    setUnseenResult(false)
  }, [])

  const close = useCallback((): void => {
    setIsOpen(false)
  }, [])

  const openWith = useCallback(
    (q: string): void => {
      quoteGenRef.current += 1
      setQuote(q)
      open()
    },
    [open],
  )

  const clearQuote = useCallback((): void => {
    quoteGenRef.current += 1
    setQuote(null)
  }, [])

  return {
    events,
    requestState,
    activeSource: requestState === 'running' ? projection.activeSource : null,
    queue: projection.queue,
    removal,
    removeQueued,
    submitting: submitting > 0,
    unavailable,
    command,
    commandName,
    draft,
    setDraft,
    isOpen,
    open,
    close,
    unseenResult,
    error: error?.message ?? null,
    send,
    sendExact,
    interrupt: interruptTurn,
    quote,
    openWith,
    clearQuote,
    contextStageId,
    setContextStageId: setContextOverride,
  }
}

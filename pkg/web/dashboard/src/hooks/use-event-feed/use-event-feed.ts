import { useEffect, useRef, useState } from 'react'
import { SIGNIFICANT_EVENT_TYPES, type AfmEvent } from '../../types'
import { parseAssistantActivity, type AssistantActivityEntry } from '../../types/assistant-activity'
import { useRunEpoch } from '../use-run-epoch'
import { EventBuffer, NO_ARRIVALS, type ArrivalCounts, type HistoryRead } from './event-buffer'

const INITIAL_RECONNECT_DELAY_MS = 1000
const MAX_RECONNECT_DELAY_MS = 10000
// Ограничивает число рендеров; значимые события публикуются сразу.
export const FEED_FLUSH_MS = 80
// Отдельное кольцо: активность не вытесняет события стадий и не обновляет статус. Полноту даёт опрос /activity.
const MAX_LIVE_ACTIVITY = 2000
const ACTIVITY_EVENT_TYPE = 'assistant_activity'
const WATCHDOG_INTERVAL_MS = 5000
const WATCHDOG_SILENCE_MS = 45000

// Смена runId: сокет закрывается, лента грузится заново (seq у каждого рана свой). significantVersion растёт и
// когда значимое событие не последнее в пачке.
export function useEventFeed(
  url: string,
  runId: string,
): { events: AfmEvent[]; arrivals: ArrivalCounts; connected: boolean; activity: AssistantActivityEntry[]; significantVersion: number } {
  const [events, setEvents] = useState<AfmEvent[]>([])
  // По ним считают непросмотренное.
  const [arrivals, setArrivals] = useState(NO_ARRIVALS)
  const [activity, setActivity] = useState<AssistantActivityEntry[]>([])
  const [connected, setConnected] = useState(false)
  const [significantVersion, setSignificantVersion] = useState(0)
  const runEpoch = useRunEpoch(runId)
  const [feedEpoch, setFeedEpoch] = useState(runEpoch)
  // Окно переживает реконнекты (смена url), но не смену рана.
  const bufferRef = useRef<{ epoch: number; buffer: EventBuffer } | null>(null)
  if (feedEpoch !== runEpoch) {
    setFeedEpoch(runEpoch)
    setEvents([])
    setArrivals(NO_ARRIVALS)
    setActivity([])
    setConnected(false)
  }

  useEffect(() => {
    if (bufferRef.current?.epoch !== runEpoch) bufferRef.current = { epoch: runEpoch, buffer: new EventBuffer() }
    const buffer = bufferRef.current.buffer
    let activityQueue: AssistantActivityEntry[] = []
    let hasSignificantQueued = false
    let flushTimer: ReturnType<typeof setTimeout> | undefined
    let cancelledFetch = false

    function stopFlushTimer() {
      if (flushTimer === undefined) return
      clearTimeout(flushTimer)
      flushTimer = undefined
    }

    function scheduleFlush() {
      flushTimer ??= setTimeout(flush, FEED_FLUSH_MS)
    }

    function flushActivity() {
      if (activityQueue.length === 0) return
      const batch = activityQueue
      activityQueue = []
      setActivity((prev) => prev.concat(batch).slice(-MAX_LIVE_ACTIVITY))
    }

    function flush() {
      stopFlushTimer()

      const next = buffer.flush()
      if (next !== null) {
        setEvents(next)
        setArrivals(buffer.arrivals())
      }

      flushActivity()

      if (hasSignificantQueued) {
        hasSignificantQueued = false
        setSignificantVersion((v) => v + 1)
      }
    }

    function syncHistory() {
      readHistory('/api/events')
        .then(({ rows, read }) => {
          if (cancelledFetch) return
          // Очередь событий входит в слияние, flush-таймер не нужен.
          stopFlushTimer()
          const merged = buffer.merge(rows.map(toEvent), read)
          setEvents(merged.events)
          setArrivals(buffer.arrivals())
          flushActivity()
          if (merged.hasNewSignificant || hasSignificantQueued) {
            hasSignificantQueued = false
            setSignificantVersion((v) => v + 1)
          }
        })
        .catch(() => {
          // /api/events недоступен (старый сервер, сеть): остаётся чистый live-поток.
        })
    }

    syncHistory()

    let socket: WebSocket | null = null
    let reconnectTimer: ReturnType<typeof setTimeout> | undefined
    let watchdogTimer: ReturnType<typeof setInterval> | undefined
    let reconnectDelay = INITIAL_RECONNECT_DELAY_MS
    let lastMessageAt = Date.now()
    let cancelled = false

    function connect() {
      clearTimeout(reconnectTimer)
      reconnectTimer = undefined
      const previous = socket
      const ws = new WebSocket(url)
      socket = ws
      previous?.close()
      lastMessageAt = Date.now()
      const isStale = () => cancelled || socket !== ws

      ws.onopen = () => {
        if (isStale()) return
        lastMessageAt = Date.now()
        setConnected(true)
        reconnectDelay = INITIAL_RECONNECT_DELAY_MS
        syncHistory()
      }

      ws.onclose = () => {
        if (isStale()) return
        flush()
        setConnected(false)
        reconnectTimer = setTimeout(connect, reconnectDelay)
        reconnectDelay = Math.min(reconnectDelay * 2, MAX_RECONNECT_DELAY_MS)
      }

      ws.onmessage = (message) => {
        if (isStale()) return
        lastMessageAt = Date.now()

        let raw: unknown
        try {
          raw = JSON.parse(message.data as string)
        } catch {
          return
        }
        if (isHeartbeat(raw)) return

        // Мимо окна и дедупа, в своё ограниченное кольцо.
        if (isActivityMessage(raw)) {
          const entry = parseAssistantActivity(raw.data)
          if (entry !== null) {
            activityQueue.push(entry)
            scheduleFlush()
          }
          return
        }

        const event = toEvent(raw)
        if (!buffer.push(event)) return

        if (SIGNIFICANT_EVENT_TYPES.has(event.type)) {
          hasSignificantQueued = true
          flush()
        } else {
          scheduleFlush()
        }
      }
    }

    // Тишина по времени, а не по числу событий: иначе простой вызывал бы реконнект.
    function replaceSilentSocket() {
      if (Date.now() - lastMessageAt <= WATCHDOG_SILENCE_MS) return
      flush()
      setConnected(false)
      connect()
    }

    function onVisible() {
      if (document.visibilityState === 'visible') catchUp()
    }

    function catchUp() {
      syncHistory()
      if (reconnectTimer !== undefined) connect()
      else replaceSilentSocket()
    }

    watchdogTimer = setInterval(replaceSilentSocket, WATCHDOG_INTERVAL_MS)
    document.addEventListener('visibilitychange', onVisible)
    window.addEventListener('online', catchUp)

    connect()

    return () => {
      cancelledFetch = true
      cancelled = true
      stopFlushTimer()
      buffer.discardPending()
      if (reconnectTimer !== undefined) clearTimeout(reconnectTimer)
      if (watchdogTimer !== undefined) clearInterval(watchdogTimer)
      document.removeEventListener('visibilitychange', onVisible)
      window.removeEventListener('online', catchUp)
      socket?.close()
    }
  }, [url, runEpoch])

  return { events, arrivals, connected, activity, significantVersion }
}

function isHeartbeat(raw: unknown): boolean {
  return typeof raw === 'object' && raw !== null && (raw as { type?: unknown }).type === 'heartbeat'
}

function isActivityMessage(raw: unknown): raw is { type: string; data?: unknown } {
  return isRecord(raw) && raw.type === ACTIVITY_EVENT_TYPE
}

let nextReceipt = 0

export async function readHistory(url: string): Promise<{ rows: unknown[]; read: HistoryRead }> {
  const from = nextReceipt
  const response = await fetch(url)
  const rows: unknown = response.ok ? await response.json() : []
  // Сообщения, уже идущие по сокету, должны прийти раньше: у действий нет номера, копию узнаём только по live.
  await new Promise((resolve) => setTimeout(resolve, FEED_FLUSH_MS))
  return { rows: Array.isArray(rows) ? rows : [], read: { from, until: nextReceipt } }
}

export function toEvent(raw: unknown): AfmEvent {
  const obj = isRecord(raw) ? raw : {}

  // У live WS timestamp это время приёма.
  const live = typeof obj.timestamp !== 'string'
  const timestamp = typeof obj.timestamp === 'string' ? obj.timestamp : new Date().toISOString()
  const seq = typeof obj.seq === 'number' ? obj.seq : undefined
  // Номер приёма даёт событию без seq постоянный ключ.
  const receipt = live && seq === undefined ? nextReceipt++ : undefined

  return {
    type: typeof obj.type === 'string' ? obj.type : '',
    payload: obj.data,
    stageId: typeof obj.stage_id === 'string' ? obj.stage_id : '',
    timestamp,
    seq,
    ...(receipt === undefined ? {} : { receipt }),
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object'
}

import { SIGNIFICANT_EVENT_TYPES, type AfmEvent } from '../../types'

export const MAX_EVENTS = 10000

const CONTENT_DEDUPE_ON_INGEST = new Set(['agent_note', 'script_failed'])

// Номер действия агента или строки скрипта: одинаковый у live-события и у его копии в истории, уникален в стадии.
export function actionId(e: AfmEvent): string | undefined {
  if (e.type !== 'agent_action' && e.type !== 'script_output') return undefined
  const id = (e.payload as { id?: unknown } | null | undefined)?.id
  return typeof id === 'string' && id !== '' ? id : undefined
}

// Общий для истории /api/events и live-событий WebSocket.
function dedupeKey(e: AfmEvent): string {
  if (e.seq !== undefined) return `seq:${e.seq}|${e.type}`
  const id = actionId(e)
  if (id !== undefined) return `${e.type}|${e.stageId}|id:${id}`
  return `${e.type}|${e.stageId}|${JSON.stringify(e.payload)}`
}

// auto_answered входит только как настоящий авто-ответ на вопрос.
function isDialogContentEvent(e: AfmEvent): boolean {
  if (e.type === 'dialog_question' || e.type === 'dialog_answer') return true
  if (e.type !== 'auto_answered') return false
  const p = e.payload
  return typeof p === 'object' && p !== null && (p as { dialog?: unknown }).dialog === true
}

// Тот же ключ, что на сервере; текст различает повторно использованные phase/id.
function dialogContentKey(e: AfmEvent): string {
  const p = e.payload
  const obj = typeof p === 'object' && p !== null ? (p as Record<string, unknown>) : {}
  const field = (v: unknown): string => (typeof v === 'string' ? v : v === undefined || v === null ? '' : String(v))
  return `${e.type}|${e.stageId}|${field(obj.phase)}|${field(obj.id)}|${field(obj.title)}|${field(obj.question_title)}|${field(obj.answer)}`
}

// JSON.stringify тысяч payload на каждое слияние дорог.
const feedKeyCache = new WeakMap<AfmEvent, string>()

function feedDedupeKey(e: AfmEvent): string {
  let key = feedKeyCache.get(e)
  if (key === undefined) {
    key = isDialogContentEvent(e) ? dialogContentKey(e) : dedupeKey(e)
    feedKeyCache.set(e, key)
  }
  return key
}

// null: событие при приёме не дедупится.
function ingestKey(e: AfmEvent): string | null {
  const isDeduped = isDialogContentEvent(e) || CONTENT_DEDUPE_ON_INGEST.has(e.type) || actionId(e) !== undefined
  return isDeduped ? feedDedupeKey(e) : null
}

function statusOf(event: AfmEvent): string {
  const data = event.payload
  if (typeof data === 'string') return data
  if (typeof data === 'object' && data !== null && typeof (data as { status?: unknown }).status === 'string') {
    return (data as { status: string }).status
  }
  return ''
}

function isSameStatusEvent(a: AfmEvent, b: AfmEvent): boolean {
  return (
    a.type === 'stage_status_changed' &&
    b.type === 'stage_status_changed' &&
    a.stageId === b.stageId &&
    statusOf(a) === statusOf(b)
  )
}

// Внутри потока порядок показанного и истории совпадает: действия стадии идут по её логу, остальное по точному времени.
// Между потоками история порядок только угадывает: время действий в ней приблизительное.
function streamOf(e: AfmEvent): string {
  return e.type === 'agent_action' ? `action|${e.stageId}` : 'timed'
}

// Место каждого события истории среди показанных. Одинаковые уведомления без номера сопоставляются по одному с конца:
// у обрезанной истории нет самых ранних.
function shownPositions(history: AfmEvent[], shown: AfmEvent[]): (number | undefined)[] {
  const copies = new Map<string, number[]>()
  shown.forEach((e, i) => {
    const key = feedDedupeKey(e)
    const indexes = copies.get(key)
    if (indexes === undefined) copies.set(key, [i])
    else indexes.push(i)
  })
  return history.map((e) => feedDedupeKey(e)).reverse().map((key) => copies.get(key)?.pop()).reverse()
}

// Показанные строки остаются на месте, из истории вставляется только пропущенное: между соседями своего потока,
// а из возможных мест после всех действий, которые в истории идут раньше.
export function mergeCapped(history: AfmEvent[], shown: AfmEvent[], cap: number): AfmEvent[] {
  const positions = shownPositions(history, shown)

  const nextInStream = new Map<string, number>()
  const limits = positions.map(() => shown.length)
  for (let i = history.length - 1; i >= 0; i--) {
    const stream = streamOf(history[i] as AfmEvent)
    const position = positions[i]
    if (position !== undefined) nextInStream.set(stream, position)
    limits[i] = nextInStream.get(stream) ?? shown.length
  }

  const missedBefore = new Map<number, AfmEvent[]>()
  const afterPrevious = new Map<string, number>()
  let afterActions = 0
  history.forEach((e, i) => {
    const stream = streamOf(e)
    const position = positions[i]
    if (position !== undefined) {
      afterPrevious.set(stream, position + 1)
      if (e.type === 'agent_action') afterActions = Math.max(afterActions, position + 1)
      return
    }
    const place = Math.min(Math.max(afterPrevious.get(stream) ?? 0, afterActions), limits[i] as number)
    const missed = missedBefore.get(place)
    if (missed === undefined) missedBefore.set(place, [e])
    else missed.push(e)
  })
  if (missedBefore.size === 0 && shown.length <= cap) return shown

  const merged = shown.flatMap((e, i) => [...(missedBefore.get(i) ?? []), e])
  return merged.concat(missedBefore.get(shown.length) ?? []).slice(-cap)
}

// Счётчики только растут (вытеснение и слияние их не меняют): по ним считают новое с момента X.
export type ArrivalCounts = { stages: ReadonlyMap<string, number>; mesh: number }

export const NO_ARRIVALS: ArrivalCounts = { stages: new Map(), mesh: 0 }

// Опубликованные массивы не мутируются; индекс дедупа покрывает окно и очередь.
export class EventBuffer {
  private window: AfmEvent[] = []
  private pending: AfmEvent[] = []
  // Счётчик, а не множество: после слияния истории ключ может повторяться.
  private ingestKeys = new Map<string, number>()
  // Ключи вытесненных освобождаются при приёме, не дожидаясь flush, иначе повтор отбрасывался бы.
  private releasedCount = 0
  // Map: id вроде 'constructor' не должен совпасть с Object.prototype.
  private stageArrivals = new Map<string, number>()
  private meshArrivals = 0

  constructor(private readonly cap: number = MAX_EVENTS) {}

  // false: схлопнуто как повтор.
  push(event: AfmEvent): boolean {
    const last = this.pending[this.pending.length - 1] ?? this.window[this.window.length - 1]
    if (last !== undefined && isSameStatusEvent(last, event)) return false

    const key = ingestKey(event)
    if (key !== null) {
      if (this.ingestKeys.has(key)) return false
      this.ingestKeys.set(key, 1)
    }

    this.pending.push(event)
    this.countArrival(event)
    this.releaseOverflowKeys()
    return true
  }

  // Отданные снимки не меняются.
  arrivals(): ArrivalCounts {
    return { stages: new Map(this.stageArrivals), mesh: this.meshArrivals }
  }

  flush(): AfmEvent[] | null {
    if (this.pending.length === 0) return null

    // Ключи уже освобождены в push.
    this.window = this.window.concat(this.pending).slice(this.releasedCount)
    this.pending = []
    this.releasedCount = 0
    return this.window
  }

  // Очередь после этого считается опубликованной.
  merge(history: AfmEvent[]): { events: AfmEvent[]; hasNewSignificant: boolean } {
    const live = this.pending.length === 0 ? this.window : this.window.concat(this.pending)
    const liveKeys = new Set(live.map(feedDedupeKey))
    const hasNewSignificant = history.some((e) => SIGNIFICANT_EVENT_TYPES.has(e.type) && !liveKeys.has(feedDedupeKey(e)))

    this.window = mergeCapped(history, live, this.cap)
    this.pending = []
    this.rebuildIndex()
    return { events: this.window, hasNewSignificant }
  }

  discardPending(): void {
    this.pending = []
    this.rebuildIndex()
  }

  clear(): void {
    this.window = []
    this.pending = []
    this.ingestKeys.clear()
    this.releasedCount = 0
    this.stageArrivals.clear()
    this.meshArrivals = 0
  }

  private countArrival(event: AfmEvent): void {
    this.stageArrivals.set(event.stageId, (this.stageArrivals.get(event.stageId) ?? 0) + 1)
    if (event.type.startsWith('mesh_')) this.meshArrivals++
  }

  // Вытесненное событие не блокирует повтор.
  private releaseOverflowKeys(): void {
    const overflow = this.window.length + this.pending.length - this.cap
    while (this.releasedCount < overflow) {
      const index = this.releasedCount
      const evicted = index < this.window.length ? this.window[index] : this.pending[index - this.window.length]
      this.releasedCount++

      const key = evicted === undefined ? null : ingestKey(evicted)
      if (key === null) continue
      const count = this.ingestKeys.get(key) ?? 0
      if (count <= 1) this.ingestKeys.delete(key)
      else this.ingestKeys.set(key, count - 1)
    }
  }

  private rebuildIndex(): void {
    this.releasedCount = 0
    this.ingestKeys.clear()
    for (const e of [...this.window, ...this.pending]) {
      const key = ingestKey(e)
      if (key !== null) this.ingestKeys.set(key, (this.ingestKeys.get(key) ?? 0) + 1)
    }
  }
}

export { dedupeKey, feedDedupeKey, ingestKey }

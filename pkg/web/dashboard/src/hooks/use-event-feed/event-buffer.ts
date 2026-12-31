import { SIGNIFICANT_EVENT_TYPES, type AfmEvent } from '../../types'

export const MAX_EVENTS = 10000

// agent_action/script_output исключены: легитимные повторы не должны схлопываться.
const CONTENT_DEDUPE_ON_INGEST = new Set(['agent_note', 'script_failed'])

// Общий для истории /api/events и live-событий WebSocket.
function dedupeKey(e: AfmEvent): string {
  if (e.seq !== undefined) return `seq:${e.seq}|${e.type}`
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
  return isDialogContentEvent(e) || CONTENT_DEDUPE_ON_INGEST.has(e.type) ? feedDedupeKey(e) : null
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

// Наибольшая возрастающая цепочка якорей; остальные выбросы: сервер сортирует по времени, seq-less скачут.
function reliableAnchors(positions: (number | undefined)[]): Set<number> {
  const tails: number[] = [] // tails[k] — live-индекс якоря, заканчивающего лучшую цепочку длины k+1
  const previous = new Map<number, number>()
  positions.forEach((position, i) => {
    if (position === undefined) return
    let low = 0
    let high = tails.length
    while (low < high) {
      const mid = (low + high) >> 1
      if ((positions[tails[mid] as number] as number) < position) low = mid + 1
      else high = mid
    }
    if (low > 0) previous.set(i, tails[low - 1] as number)
    tails[low] = i
  })

  const reliable = new Set<number>()
  let i = tails[tails.length - 1]
  while (i !== undefined) {
    reliable.add(i)
    i = previous.get(i)
  }
  return reliable
}

// Статусы стоят по времени, а не по потоку: хвост по последнему не-статусному событию.
function lastActionIndex(history: AfmEvent[]): number {
  for (let i = history.length - 1; i >= 0; i--) {
    if (history[i]?.type !== 'stage_status_changed') return i
  }
  return history.length - 1
}

// Live-only серия встаёт после предыдущего надёжного якоря, без него перед первым; после последнего якоря
// или без якорей в хвост.
export function mergeCapped(history: AfmEvent[], live: AfmEvent[], cap: number): AfmEvent[] {
  const historyIndex = new Map<string, number>()
  history.forEach((e, i) => historyIndex.set(feedDedupeKey(e), i))
  const positions = live.map((e) => historyIndex.get(feedDedupeKey(e)))
  // Статус никогда не якорь: сервер ставит его по времени.
  const anchorPositions = live.map((e, i) => (e.type === 'stage_status_changed' ? undefined : positions[i]))
  const reliable = reliableAnchors(anchorPositions)

  // -1: в самое начало.
  const runsAfter = new Map<number, AfmEvent[]>()
  const insertAfter = (position: number, run: AfmEvent[]) =>
    runsAfter.set(position, [...(runsAfter.get(position) ?? []), ...run])

  let previousPosition: number | undefined
  let run: AfmEvent[] = []
  live.forEach((e, i) => {
    const position = positions[i]
    if (position === undefined) {
      run.push(e)
      return
    }
    // Покрытое ненадёжное уже есть в истории и не разделяет серию.
    if (!reliable.has(i)) return
    if (run.length > 0) insertAfter(previousPosition ?? position - 1, run)
    run = []
    previousPosition = position
  })
  if (run.length > 0) insertAfter(lastActionIndex(history), run)

  const merged: AfmEvent[] = [...(runsAfter.get(-1) ?? [])]
  history.forEach((e, i) => {
    merged.push(e, ...(runsAfter.get(i) ?? []))
  })
  return merged.slice(-cap)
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

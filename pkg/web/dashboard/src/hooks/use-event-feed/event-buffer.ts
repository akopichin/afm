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

// Номера приёма от запроса истории до её слияния: полученное до from в снимок уже попало, начиная с until новее него.
export type HistoryRead = { from: number; until: number }

const NOTHING_DURING_READ: HistoryRead = { from: Infinity, until: Infinity }

const REPEATABLE_ACTIONS = new Set(['agent_action', 'script_output'])

function isNumberlessAction(e: AfmEvent): boolean {
  return REPEATABLE_ACTIONS.has(e.type) && e.seq === undefined
}

// -1: строка пришла из истории, а не вживую.
function receiptOf(e: AfmEvent): number {
  return e.receipt ?? -1
}

// Длина самого длинного начала received, которым кончается snapshot.
function overlapLength(snapshot: string[], received: string[]): number {
  for (let length = Math.min(snapshot.length, received.length); length > 0; length--) {
    const start = snapshot.length - length
    let same = 0
    while (same < length && snapshot[start + same] === received[same]) same++
    if (same === length) return length
  }
  return 0
}

type ActionStream = {
  snapshot: { key: string; position: number }[]
  lastBeforeRead: string
  duringRead: { key: string; receipt: number }[]
}

// По номеру приёма: место в истории у полученного, которым снимок кончается, и то, чего в снимке ещё нет.
type ReceivedActions = { covered: Map<number, number>; newer: Set<number> }

// Движок пишет журнал раньше, чем публикует действие, поэтому новее снимка только полученное с момента запроса,
// без самого длинного начала, которым снимок кончается.
function compareWithSnapshot(history: AfmEvent[], live: AfmEvent[], read: HistoryRead): ReceivedActions {
  // Порядок журнала и приёма совпадает только внутри одной стадии и типа.
  const streams = new Map<string, ActionStream>()
  const streamOf = (e: AfmEvent): ActionStream => {
    const id = `${e.type}|${e.stageId}`
    const stream = streams.get(id) ?? { snapshot: [], lastBeforeRead: '', duringRead: [] }
    streams.set(id, stream)
    return stream
  }

  const covered = new Map<number, number>()
  const newer = new Set<number>()
  history.forEach((e, position) => {
    if (isNumberlessAction(e)) streamOf(e).snapshot.push({ key: feedDedupeKey(e), position })
  })
  for (const e of live.filter(isNumberlessAction)) {
    const stream = streamOf(e)
    const key = feedDedupeKey(e)
    const receipt = receiptOf(e)
    if (receipt >= read.until) newer.add(receipt)
    else if (receipt >= read.from) stream.duringRead.push({ key, receipt })
    else if (stream.duringRead.length === 0) stream.lastBeforeRead = key
  }

  for (const { snapshot, lastBeforeRead, duringRead } of streams.values()) {
    // Полученное во время чтения стоит в снимке только после того, что лента показывала до запроса.
    const unseen = snapshot.slice(snapshot.findIndex((row) => row.key === lastBeforeRead) + 1)
    // Место строки в ленте могла сдвинуть история с пропущенными повторами, номер приёма не меняется.
    duringRead.sort((a, b) => a.receipt - b.receipt)
    const overlap = overlapLength(unseen.map((row) => row.key), duringRead.map((action) => action.key))
    const snapshotEnd = unseen.slice(unseen.length - overlap)
    duringRead.forEach(({ receipt }, i) => {
      const row = snapshotEnd[i]
      if (row === undefined) newer.add(receipt)
      else covered.set(receipt, row.position)
    })
  }
  return { covered, newer }
}

function countByKey(events: AfmEvent[]): Map<string, number> {
  const counts = new Map<string, number>()
  for (const e of events) counts.set(feedDedupeKey(e), (counts.get(feedDedupeKey(e)) ?? 0) + 1)
  return counts
}

// Место каждого live-события в истории: одинаковые сопоставляются по одному и по порядку, лишние копии в ленте остаются.
// spare — какие копии лишние: самые ранние (снимок обрезан с начала) или самые поздние (появились после снимка).
function positionsInHistory(
  history: AfmEvent[],
  live: AfmEvent[],
  { covered, newer }: ReceivedActions,
  spare: 'earliest' | 'latest',
): (number | undefined)[] {
  const taken = new Set(covered.values())
  const historyCopies = new Map<string, number[]>()
  history.forEach((e, i) => {
    if (taken.has(i)) return
    const key = feedDedupeKey(e)
    const indexes = historyCopies.get(key)
    if (indexes === undefined) historyCopies.set(key, [i])
    else indexes.push(i)
  })
  const isCompared = (e: AfmEvent) => covered.has(receiptOf(e)) || newer.has(receiptOf(e))
  const liveCopies = countByKey(live.filter((e) => !isCompared(e)))

  return live.map((e) => {
    if (isCompared(e)) return covered.get(receiptOf(e))
    const key = feedDedupeKey(e)
    const indexes = historyCopies.get(key)
    if (indexes === undefined) return undefined
    // Статусы история знает все, их повторы в live лишние.
    if (e.type === 'stage_status_changed') return indexes.at(-1)
    const copiesLeft = liveCopies.get(key) ?? 0
    liveCopies.set(key, copiesLeft - 1)
    return spare === 'earliest' && copiesLeft > indexes.length ? undefined : indexes.shift()
  })
}

function isSameSet(a: AfmEvent[], b: AfmEvent[]): boolean {
  const counts = countByKey(b)
  return a.length === b.length && [...countByKey(a)].every(([key, count]) => counts.get(key) === count)
}

// Live-only серия встаёт после предыдущего надёжного якоря, без него перед первым; после последнего якоря
// или без якорей в хвост.
export function mergeCapped(history: AfmEvent[], live: AfmEvent[], cap: number, read = NOTHING_DURING_READ): AfmEvent[] {
  const received = compareWithSnapshot(history, live, read)
  const firstNewer = live.findIndex((e) => received.newer.has(receiptOf(e)))
  // Статус никогда не якорь: сервер ставит его по времени. После первой строки новее снимка якорей нет: она идёт в хвост.
  const isAnchor = (e: AfmEvent, i: number) => e.type !== 'stage_status_changed' && (firstNewer === -1 || i < firstNewer)
  const align = (spare: 'earliest' | 'latest') => {
    const positions = positionsInHistory(history, live, received, spare)
    return { positions, reliable: reliableAnchors(live.map((e, i) => (isAnchor(e, i) ? positions[i] : undefined))) }
  }
  // Какие копии лишние, видно по порядку соседей: верно то сопоставление, где он совпал лучше.
  const earliest = align('earliest')
  const latest = align('latest')
  const { positions, reliable } = latest.reliable.size > earliest.reliable.size ? latest : earliest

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

  // Копия из истории сохраняет номер приёма: по нему лента стадии отличает новое, а строка держит свой ключ.
  const receipts = new Map<number, number>()
  positions.forEach((position, i) => {
    const receipt = live[i]?.receipt
    if (position !== undefined && receipt !== undefined) receipts.set(position, receipt)
  })

  const merged: AfmEvent[] = [...(runsAfter.get(-1) ?? [])]
  history.forEach((e, i) => {
    const receipt = receipts.get(i)
    merged.push(receipt === undefined ? e : { ...e, receipt }, ...(runsAfter.get(i) ?? []))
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
  merge(history: AfmEvent[], read = NOTHING_DURING_READ): { events: AfmEvent[]; hasNewSignificant: boolean } {
    const live = this.pending.length === 0 ? this.window : this.window.concat(this.pending)
    const liveKeys = new Set(live.map(feedDedupeKey))
    const hasNewSignificant = history.some((e) => SIGNIFICANT_EVENT_TYPES.has(e.type) && !liveKeys.has(feedDedupeKey(e)))

    const merged = mergeCapped(history, live, this.cap, read)
    // Ничего не добавилось: время действий в истории приблизительное, показанный порядок точнее.
    if (isSameSet(merged, live.slice(-this.cap))) return { events: this.flush() ?? this.window, hasNewSignificant: false }
    this.window = merged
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

import { describe, expect, test } from 'vitest'
import type { AfmEvent } from '../../types'
import { groupToolRuns, toFeedItems } from '../../components/feed-workspace/feed-view-model'
import { toEvent } from './use-event-feed'
import { EventBuffer, ingestKey, mergeCapped } from './event-buffer'

function event(type: string, payload: unknown = null, stageId = 's1', seq?: number): AfmEvent {
  return { type, payload, stageId, timestamp: '2026-11-09T10:00:00Z', seq }
}

function note(id: string): AfmEvent {
  return event('agent_note', { id, text: 'hello' })
}

describe('EventBuffer', () => {
  test('flush publishes queued events in order as one new array, then nothing', () => {
    const buffer = new EventBuffer(10)
    const a = event('agent_action', 'a')
    const b = event('agent_action', 'b')

    expect(buffer.push(a)).toBe(true)
    expect(buffer.push(b)).toBe(true)

    const first = buffer.flush()
    expect(first).toEqual([a, b])
    expect(buffer.flush()).toBeNull()

    buffer.push(event('agent_action', 'c'))
    const second = buffer.flush()
    expect(second).toHaveLength(3)
    expect(second).not.toBe(first)
    expect(first).toHaveLength(2)
  })

  test('keeps only the last cap events', () => {
    const buffer = new EventBuffer(3)
    for (let i = 0; i < 5; i++) buffer.push(event('agent_action', i))

    expect(buffer.flush()?.map((e) => e.payload)).toEqual([2, 3, 4])
  })

  test('a retry of an evicted note is accepted before the next flush', () => {
    const buffer = new EventBuffer(2)
    buffer.push(note('N'))
    buffer.flush()

    buffer.push(note('X'))
    buffer.push(note('Y'))
    expect(buffer.push(note('N'))).toBe(true)

    expect(buffer.flush()?.map((e) => (e.payload as { id: string }).id)).toEqual(['Y', 'N'])
  })

  test('collapses a repeated status change against the queue tail and the window tail', () => {
    const buffer = new EventBuffer(10)

    expect(buffer.push(event('stage_status_changed', 'ready'))).toBe(true)
    expect(buffer.push(event('stage_status_changed', 'ready'))).toBe(false)
    buffer.flush()
    expect(buffer.push(event('stage_status_changed', 'ready'))).toBe(false)
    expect(buffer.push(event('stage_status_changed', 'running'))).toBe(true)
    expect(buffer.push(event('stage_status_changed', 'running', 'other'))).toBe(true)
  })

  test('drops a repeated ingest-deduped event in the queue and in the window', () => {
    const buffer = new EventBuffer(10)

    expect(buffer.push(note('n1'))).toBe(true)
    expect(buffer.push(note('n1'))).toBe(false)
    buffer.flush()
    expect(buffer.push(note('n1'))).toBe(false)
    expect(buffer.push(note('n2'))).toBe(true)
  })

  test('does not dedupe agent_action repeats', () => {
    const buffer = new EventBuffer(10)

    expect(buffer.push(event('agent_action', 'same'))).toBe(true)
    expect(buffer.push(event('agent_action', 'same'))).toBe(true)
  })

  test('accepts an ingest key again after its event is evicted from the window', () => {
    const buffer = new EventBuffer(2)
    buffer.push(note('n1'))
    buffer.push(event('agent_action', 'x'))
    buffer.flush()
    buffer.push(event('agent_action', 'y'))
    buffer.flush()

    expect(buffer.push(note('n1'))).toBe(true)
  })

  test('discardPending forgets the queue and its dedupe keys but keeps the window', () => {
    const buffer = new EventBuffer(10)
    buffer.push(event('agent_action', 'kept'))
    buffer.flush()
    buffer.push(note('n1'))
    buffer.discardPending()

    expect(buffer.flush()).toBeNull()
    expect(buffer.push(note('n1'))).toBe(true)
    expect(buffer.flush()).toHaveLength(2)
  })

  test('clear empties the window and the queue', () => {
    const buffer = new EventBuffer(10)
    buffer.push(note('n1'))
    buffer.flush()
    buffer.push(event('agent_action', 'x'))
    buffer.clear()

    expect(buffer.flush()).toBeNull()
    expect(buffer.push(note('n1'))).toBe(true)
  })

  test('merge keeps history first, appends live-only, and includes the queue', () => {
    const buffer = new EventBuffer(10)
    const live1 = event('agent_action', 'live1')
    buffer.push(live1)
    buffer.flush()
    const queued = event('agent_action', 'queued')
    buffer.push(queued)
    const history = [event('approved', null, 's1', 1), event('agent_note', { id: 'n1' }, 's1', 2)]

    const merged = buffer.merge(history)

    expect(merged.events).toEqual([...history, live1, queued])
    expect(buffer.flush()).toBeNull()
  })

  test('merge rebuilds the ingest index so history notes block live repeats', () => {
    const buffer = new EventBuffer(10)

    buffer.merge([event('agent_note', { id: 'n1', text: 'hello' })])

    expect(buffer.push(note('n1'))).toBe(false)
  })

  test('merge reports a significant history event the window did not have', () => {
    const buffer = new EventBuffer(10)
    const known = event('approved', null, 's1', 1)
    buffer.push(known)
    buffer.flush()

    expect(buffer.merge([known]).hasNewSignificant).toBe(false)
    expect(buffer.merge([known, event('agent_action', 'x', 's1', 2)]).hasNewSignificant).toBe(false)
    expect(buffer.merge([known, event('approved', null, 's1', 3)]).hasNewSignificant).toBe(true)
  })

  describe('arrivals', () => {
    test('counts accepted events per stage and for mesh events, ignoring collapsed repeats', () => {
      const buffer = new EventBuffer(10)
      buffer.push(event('agent_action', 'a', 's1'))
      buffer.push(event('agent_action', 'b', 's2'))
      buffer.push(event('mesh_board', 'x', ''))
      buffer.push(note('N'))
      expect(buffer.push(note('N'))).toBe(false)
      buffer.push(event('stage_status_changed', 'ready', 's1'))
      expect(buffer.push(event('stage_status_changed', 'ready', 's1'))).toBe(false)

      expect(buffer.arrivals()).toEqual({ stages: new Map([['s1', 3], ['s2', 1], ['', 1]]), mesh: 1 })
    })

    test('never decreases when the window evicts old events, and a history merge adds nothing', () => {
      const buffer = new EventBuffer(2)
      for (let i = 0; i < 5; i++) buffer.push(event('agent_action', i, 's1', i + 1))
      buffer.flush()
      buffer.merge([event('agent_action', 'old', 's1', 100), event('agent_action', 3, 's1', 4)])

      expect(buffer.arrivals().stages.get('s1')).toBe(5)
    })

    test('clear starts the counters over', () => {
      const buffer = new EventBuffer(2)
      buffer.push(event('mesh_board', 'x', 's1'))
      buffer.clear()

      expect(buffer.arrivals()).toEqual({ stages: new Map(), mesh: 0 })
    })

    test('returns a snapshot that later pushes do not change', () => {
      const buffer = new EventBuffer(5)
      buffer.push(event('agent_action', 'a', 's1'))
      const before = buffer.arrivals()
      buffer.push(event('agent_action', 'b', 's1'))

      expect(before.stages.get('s1')).toBe(1)
    })

    test('stage ids that are Object.prototype names count like any other', () => {
      const buffer = new EventBuffer(5)
      for (const id of ['constructor', '__proto__', 'toString']) buffer.push(event('agent_action', id, id))

      for (const id of ['constructor', '__proto__', 'toString']) expect(buffer.arrivals().stages.get(id)).toBe(1)
    })
  })
})

describe('event keys', () => {
  test('ingestKey is set only for the ingest-deduped families', () => {
    expect(ingestKey(event('agent_note', { id: 'n' }))).not.toBeNull()
    expect(ingestKey(event('script_failed', 'x'))).not.toBeNull()
    expect(ingestKey(event('dialog_question', { id: 'q' }))).not.toBeNull()
    expect(ingestKey(event('auto_answered', { dialog: true, id: 'q' }))).not.toBeNull()
    expect(ingestKey(event('auto_answered', { id: 'q' }))).toBeNull()
    expect(ingestKey(event('agent_action', 'x'))).toBeNull()
  })
})

describe('mergeCapped positional merge', () => {
  const seqEvents = (from: number, to: number) =>
    Array.from({ length: to - from + 1 }, (_, i) => event('agent_action', null, 's1', from + i))
  const plainEvents = (from: number, to: number) =>
    Array.from({ length: to - from + 1 }, (_, i) => event('agent_action', { n: from + i }))
  const isIncreasing = (nums: number[]) => nums.every((n, i) => i === 0 || n > (nums[i - 1] as number))

  test('without any overlap all live events are treated as newer', () => {
    const merged = mergeCapped(seqEvents(1, 3), seqEvents(10, 12), 100)
    expect(merged.map((e) => e.seq)).toEqual([1, 2, 3, 10, 11, 12])
  })

  describe('stable anchors', () => {
    const status = () => event('stage_status_changed', { status: 'running' }, 's1', 1000000)
    const statusPlain = () => event('stage_status_changed', { status: 'running' })
    const seqOf = (events: AfmEvent[]) => events.filter((e) => e.type === 'agent_action').map((e) => e.seq as number)
    const nOf = (events: AfmEvent[]) =>
      events.filter((e) => e.type === 'agent_action').map((e) => (e.payload as { n: number }).n)

    test('an old shared FSM event does not push older live actions after history (seq)', () => {
      const shared = status()
      const merged = mergeCapped([shared, ...seqEvents(901, 3300)], [shared, ...seqEvents(1, 3300)], 10000)
      const seqs = seqOf(merged)
      expect(seqs).toHaveLength(3300)
      expect(isIncreasing(seqs)).toBe(true)
    })

    test('same for events without seq', () => {
      const shared = statusPlain()
      const merged = mergeCapped([shared, ...plainEvents(901, 3300)], [shared, ...plainEvents(1, 3300)], 10000)
      const ns = nOf(merged)
      expect(ns).toHaveLength(3300)
      expect(isIncreasing(ns)).toBe(true)
    })

    test('a live-only run between two anchors lands between them', () => {
      const a = event('agent_action', null, 's1', 1)
      const b = event('agent_action', null, 's1', 4)
      const between = [event('agent_action', null, 's1', 2), event('agent_action', null, 's1', 3)]
      const merged = mergeCapped([a, b], [a, ...between, b], 100)
      expect(merged.map((e) => e.seq)).toEqual([1, 2, 3, 4])
    })

    describe('partly overlapping action windows', () => {
      const orderOf = (events: AfmEvent[]) => events.map((e) => (e.payload as { n: number }).n)
      const act = (n: number) => event('agent_action', { n })

      test('a shared status between disjoint actions does not put old actions after new ones', () => {
        const statusEvent = event('stage_status_changed', 'running', 's1', 7)
        const merged = mergeCapped([act(1), statusEvent, act(2)], [act(4), statusEvent, act(5)], 100)
        expect(orderOf(merged.filter((e) => e !== statusEvent))).toEqual([1, 2, 4, 5])
      })

      describe('F19: a single genuine action anchor is trusted', () => {
        const history = () => plainEvents(1001, 3000)
        const live = () => plainEvents(1, 1001)

        test('EventBuffer.merge at the global cap keeps the older live run', () => {
          const buffer = new EventBuffer(3000)
          for (const e of live()) buffer.push(e)
          expect(orderOf(buffer.merge(history()).events)).toEqual(orderOf(plainEvents(1, 3000)))
        })
      })

      describe('F20: live-only run after the last anchor goes to the tail', () => {
        test('recovered history suffix stays before a newer live event', () => {
          expect(orderOf(mergeCapped(plainEvents(1, 10), [act(1), act(2), act(11)], 100))).toEqual(
            orderOf(plainEvents(1, 11)),
          )
        })
      })
    })
  })
})

// Текст у всех действий один: различает их только номер.
describe.each(['agent_action', 'script_output'])('merging %s rows by their ids', (type) => {
  const row = (id: string, stage = 's') => ({ type, stage_id: stage, data: { id, detail: 'same' } })
  const live = (...ids: string[]) => ids.map((id) => toEvent(row(id)))
  const history = (...ids: string[]) => ids.map((id) => toEvent({ ...row(id), timestamp: '2027-01-02T10:00:00Z' }))
  const idsOf = (events: AfmEvent[]) => events.map((e) => (e.payload as { id: string }).id)
  const bufferWith = (events: AfmEvent[], cap = 100) => {
    const buffer = new EventBuffer(cap)
    for (const e of events) buffer.push(e)
    return buffer
  }

  test.each([
    { name: 'nothing missed', shown: ['1', '2'], snapshot: ['1', '2'], want: ['1', '2'] },
    { name: 'missed rows', shown: ['1', '4'], snapshot: ['1', '2', '3', '4'], want: ['1', '2', '3', '4'] },
    { name: 'a truncated snapshot', shown: ['1', '2', '3'], snapshot: ['2', '3', '4'], want: ['1', '2', '3', '4'] },
    { name: 'rows newer than the snapshot', shown: ['1', '3'], snapshot: ['1', '2'], want: ['1', '2', '3'] },
    { name: 'empty history', shown: ['1', '2'], snapshot: [], want: ['1', '2'] },
  ])('$name: each row once, in order', ({ shown, snapshot, want }) => {
    expect(idsOf(bufferWith(live(...shown)).merge(history(...snapshot)).events)).toEqual(want)
  })

  test('a live copy that comes after the history adds nothing, a repeat with its own id does', () => {
    const buffer = bufferWith([])
    buffer.merge(history('1'))

    expect(buffer.push(live('1')[0]!)).toBe(false)
    expect(buffer.push(live('2')[0]!)).toBe(true)
  })

  test('the same id in another stage is another row', () => {
    const buffer = bufferWith(live('1'))

    expect(buffer.push(toEvent(row('1', 'other')))).toBe(true)
  })

  test('history with nothing new keeps the shown array', () => {
    const buffer = bufferWith(live('1', '2'))
    const shown = buffer.merge(history('2', '1')).events

    expect(idsOf(shown)).toEqual(['1', '2'])
    expect(buffer.merge(history('1', '2')).events).toBe(shown)
  })

  test('10000 rows on both sides merge quickly', () => {
    const ids = Array.from({ length: 10000 }, (_, i) => String(i))
    const [snapshot, shown] = [history(...ids), live(...ids)]
    const started = performance.now()

    const merged = mergeCapped(snapshot, shown, 10000)

    expect(performance.now() - started).toBeLessThan(300)
    expect(idsOf(merged)).toEqual(ids)
  })
})

describe('identical notices without an id', () => {
  const notice = (timestamp?: string) => toEvent({ type: 'hook_failed', stage_id: 's', data: 'same', timestamp })

  test('a second one that is not in the snapshot yet stays', () => {
    expect(mergeCapped([notice('2027-01-02T10:00:00Z')], [notice(), notice()], 100)).toHaveLength(2)
  })

  test('a missed one is added', () => {
    expect(mergeCapped([notice('2027-01-02T10:00:00Z'), notice('2027-01-02T10:00:01Z')], [notice()], 100)).toHaveLength(2)
  })
})

// Время действий в истории приблизительное: она ставит заметку раньше действий, за которыми та пришла.
describe('rows already shown never move', () => {
  const action = (id: string, stageId = 's1') => event('agent_action', { id }, stageId)
  const order = (events: AfmEvent[]) => events.map((e) => (e.payload as { id: string }).id).join(' ')
  const shown = [action('a1'), action('a2'), note('n'), action('a3'), action('a4')]

  test.each([
    { name: 'a missed action goes last', history: [note('n'), ...['a1', 'a2', 'a3', 'a4', 'a5'].map((id) => action(id))], want: 'a1 a2 n a3 a4 a5' },
    { name: 'a missed action stays between its neighbours', history: [note('n'), ...['a0', 'a1', 'a2', 'a3', 'x', 'a4'].map((id) => action(id))], want: 'a0 a1 a2 n a3 x a4' },
    { name: 'a missed note keeps the order of notes', history: [note('m'), note('n'), action('a1'), action('a2')], want: 'm a1 a2 n a3 a4' },
  ])('$name', ({ history, want }) => {
    expect(order(mergeCapped(history, shown, 100))).toBe(want)
  })

  test('an opened series after a note stays open when a missed action comes', () => {
    const history = [note('n'), ...['a1', 'a2', 'a3', 'a4', 'a5'].map((id) => action(id))]
    const seriesKeys = (events: AfmEvent[]) =>
      groupToolRuns(toFeedItems(events)).flatMap((row) => (row.kind === 'tools' ? [row.key] : []))

    expect(seriesKeys(mergeCapped(history, shown, 100))).toEqual(seriesKeys(shown))
  })

  test('missed actions of parallel stages follow the rows of their own stage', () => {
    const live = [action('a1', 'a'), action('b1', 'b'), action('a2', 'a'), action('b2', 'b'), action('a3', 'a')]
    const history = [...['a1', 'a2', 'a3', 'a4'].map((id) => action(id, 'a')), ...['b1', 'b2', 'b3'].map((id) => action(id, 'b'))]

    expect(order(mergeCapped(history, live, 100))).toBe('a1 b1 a2 b2 a3 a4 b3')
  })
})

import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { mergeCapped } from './event-buffer'
import { FEED_FLUSH_MS, toEvent, useEventFeed } from './use-event-feed'
import type { AfmEvent } from '../../types'

class FakeWebSocket {
  static instances: FakeWebSocket[] = []

  url: string
  onopen: (() => void) | null = null
  onclose: (() => void) | null = null
  onmessage: ((event: { data: string }) => void) | null = null
  closed = false

  static last(): FakeWebSocket {
    const instance = FakeWebSocket.instances[FakeWebSocket.instances.length - 1]
    if (instance === undefined) {
      throw new Error('no FakeWebSocket instance')
    }

    return instance
  }

  constructor(url: string) {
    this.url = url
    FakeWebSocket.instances.push(this)
  }

  close() {
    if (this.closed) return
    this.closed = true
    this.onclose?.()
  }

  emitOpen() {
    this.onopen?.()
  }

  emitClose() {
    this.onclose?.()
  }

  emitMessage(data: unknown) {
    this.onmessage?.({ data: JSON.stringify(data) })
  }
}

function flushFeed() {
  act(() => {
    vi.advanceTimersByTime(FEED_FLUSH_MS)
  })
}

describe('useEventFeed', () => {
  beforeEach(() => {
    FakeWebSocket.instances = []
    vi.stubGlobal('WebSocket', FakeWebSocket)
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.useRealTimers()
  })

  test('connects, reports connected and accumulates events', () => {
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))

    expect(FakeWebSocket.instances).toHaveLength(1)
    expect(result.current.connected).toBe(false)

    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    expect(result.current.connected).toBe(true)

    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'approved', data: 'ok', stage_id: 's1' })
    })
    expect(result.current.events).toHaveLength(1)
    expect(result.current.events[0]?.type).toBe('approved')
    expect(result.current.events[0]?.stageId).toBe('s1')
  })

  test('collapses consecutive duplicate status changes for the same stage', () => {
    // Бэкенд фиксирует переход один раз: подряд идущие повторы схлопываются.
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))

    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'stage_status_changed', data: 'ready', stage_id: 'task-review' })
      FakeWebSocket.last().emitMessage({ type: 'stage_status_changed', data: 'ready', stage_id: 'task-review' })
      FakeWebSocket.last().emitMessage({ type: 'stage_status_changed', data: 'ready', stage_id: 'task-review' })
    })

    expect(result.current.events).toHaveLength(1)

    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'stage_status_changed', data: 'running', stage_id: 'task-review' })
    })
    expect(result.current.events).toHaveLength(2)

    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'stage_status_changed', data: 'running', stage_id: 'plan' })
    })
    expect(result.current.events).toHaveLength(3)
  })

  test('publishes the arrival counters once per batch, together with the events', () => {
    vi.useFakeTimers()
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => {
      FakeWebSocket.last().emitOpen()
    })

    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'agent_action', data: 'a', stage_id: 's1' })
      FakeWebSocket.last().emitMessage({ type: 'mesh_board', data: 'b', stage_id: '' })
      FakeWebSocket.last().emitMessage({ type: 'agent_action', data: 'c', stage_id: 's1' })
    })
    expect(result.current.arrivals).toEqual({ stages: new Map(), mesh: 0 })

    flushFeed()
    expect(result.current.arrivals).toEqual({ stages: new Map([['s1', 2], ['', 1]]), mesh: 1 })
  })

  test('diverts assistant_activity into its own ring, never into the event feed', () => {
    vi.useFakeTimers()
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    const data = { event_id: 'act-1', task_id: 't1', occurred_at: '2026-10-27T12:00:00Z', tool: 'Bash', detail: 'ls' }

    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'assistant_activity', stage_id: '', data })
      // No content dedupe: the same content twice is two actions.
      FakeWebSocket.last().emitMessage({ type: 'assistant_activity', stage_id: '', data: { ...data, event_id: 'act-2' } })
      FakeWebSocket.last().emitMessage({ type: 'assistant_activity', stage_id: '', data: { detail: 'no identity' } })
    })

    flushFeed()
    expect(result.current.events).toEqual([])
    expect(result.current.activity.map((e) => e.eventId)).toEqual(['act-1', 'act-2'])
  })

  test('drops the live activity of the previous run when the run changes', () => {
    vi.useFakeTimers()
    const { result, rerender } = renderHook(({ runId }) => useEventFeed('/ws', runId), { initialProps: { runId: 'run-a' } })
    act(() => {
      FakeWebSocket.last().emitMessage({
        type: 'assistant_activity',
        data: { event_id: 'act-1', task_id: 't1', occurred_at: '2026-10-27T12:00:00Z', tool: 'Bash', detail: 'ls' },
      })
    })
    flushFeed()
    expect(result.current.activity).toHaveLength(1)

    rerender({ runId: 'run-b' })
    expect(result.current.activity).toEqual([])
  })

  test('bounds the live activity ring', () => {
    vi.useFakeTimers()
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => {
      for (let i = 0; i < 2005; i++) {
        FakeWebSocket.last().emitMessage({
          type: 'assistant_activity',
          data: { event_id: `act-${i}`, task_id: 't1', occurred_at: '2026-10-27T12:00:00Z', tool: 'text', detail: '' },
        })
      }
    })
    flushFeed()
    expect(result.current.activity).toHaveLength(2000)
    expect(result.current.activity[0]?.eventId).toBe('act-5')
  })

  test('reconnects with exponential backoff', () => {
    vi.useFakeTimers()
    renderHook(() => useEventFeed('/ws', 'run-a'))

    act(() => {
      FakeWebSocket.last().emitClose()
    })

    vi.advanceTimersByTime(1000)
    expect(FakeWebSocket.instances).toHaveLength(2)

    act(() => {
      FakeWebSocket.last().emitClose()
    })

    vi.advanceTimersByTime(1999)
    expect(FakeWebSocket.instances).toHaveLength(2)
    vi.advanceTimersByTime(1)
    expect(FakeWebSocket.instances).toHaveLength(3)
  })

  test('resets backoff to 1000ms after a successful open', () => {
    vi.useFakeTimers()
    renderHook(() => useEventFeed('/ws', 'run-a'))

    act(() => {
      FakeWebSocket.last().emitClose()
    })
    vi.advanceTimersByTime(1000)

    act(() => {
      FakeWebSocket.last().emitOpen()
      FakeWebSocket.last().emitClose()
    })
    vi.advanceTimersByTime(1000) // реконнект по сброшенной задержке, а не 2000мс

    expect(FakeWebSocket.instances).toHaveLength(3)
  })

  test('closes the socket and stops reconnecting on unmount', () => {
    vi.useFakeTimers()
    const { unmount } = renderHook(() => useEventFeed('/ws', 'run-a'))

    unmount()

    expect(FakeWebSocket.last().closed).toBe(true)

    act(() => {
      FakeWebSocket.last().emitClose()
    })

    const countAfterUnmount = FakeWebSocket.instances.length
    vi.advanceTimersByTime(30_000)
    expect(FakeWebSocket.instances).toHaveLength(countAfterUnmount)
  })

  test('filters heartbeat out of the event feed', () => {
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))

    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'heartbeat' })
      FakeWebSocket.last().emitMessage({ type: 'stage_status_changed', stage_id: 's1' })
    })

    expect(result.current.events).toHaveLength(1)
    expect(result.current.events[0]?.type).toBe('stage_status_changed')
  })

  test('watchdog closes the connection after prolonged silence', () => {
    vi.useFakeTimers()
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))

    act(() => {
      FakeWebSocket.last().emitOpen()
    })

    // За порог WATCHDOG_SILENCE_MS (75с).
    act(() => {
      vi.advanceTimersByTime(80_000)
    })

    expect(FakeWebSocket.last().closed).toBe(true)
    expect(result.current.connected).toBe(false)
  })

  test('ignores invalid JSON messages without throwing or changing events', () => {
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))

    act(() => {
      FakeWebSocket.last().emitOpen()
    })

    expect(() => {
      act(() => {
        FakeWebSocket.last().onmessage?.({ data: '{not valid json' })
      })
    }).not.toThrow()

    expect(result.current.events).toHaveLength(0)
  })

  test('caps the global feed at 10000 events', () => {
    vi.useFakeTimers()
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))

    act(() => {
      FakeWebSocket.last().emitOpen()
    })

    act(() => {
      for (let i = 0; i < 10200; i += 1) {
        FakeWebSocket.last().emitMessage({ type: 'agent_action', data: i, stage_id: `s${i}` })
      }
    })

    flushFeed()
    expect(result.current.events).toHaveLength(10000)
    expect(result.current.events[0]?.stageId).toBe('s200')
    expect(result.current.events[9999]?.stageId).toBe('s10199')
  })

  test('mergeCapped keeps history as base and appends only live-only, capped', () => {
    const ev = (id: string): AfmEvent => ({
      type: 'agent_action',
      payload: id,
      stageId: id,
      timestamp: '2026-09-23T10:00:00.000Z',
      seq: undefined,
    })
    const k = (e: AfmEvent): string => e.stageId

    const history = [ev('a'), ev('b')]
    const live = [ev('b'), ev('c')] // 'b' — дубликат по dedupeKey

    expect(mergeCapped(history, live, 10).map(k)).toEqual(['a', 'b', 'c'])
    expect(mergeCapped(history, live, 2).map(k)).toEqual(['b', 'c'])
  })

  test('backoff climbs to and stays at the 10000ms ceiling across repeated reconnects', () => {
    vi.useFakeTimers()
    renderHook(() => useEventFeed('/ws', 'run-a'))

    const delays = [1000, 2000, 4000, 8000, 10000]

    for (const delay of delays) {
      act(() => {
        FakeWebSocket.last().emitClose()
      })
      const countBefore = FakeWebSocket.instances.length
      vi.advanceTimersByTime(delay - 1)
      expect(FakeWebSocket.instances).toHaveLength(countBefore)
      vi.advanceTimersByTime(1)
      expect(FakeWebSocket.instances).toHaveLength(countBefore + 1)
    }

    act(() => {
      FakeWebSocket.last().emitClose()
    })
    const countBefore = FakeWebSocket.instances.length
    vi.advanceTimersByTime(9999)
    expect(FakeWebSocket.instances).toHaveLength(countBefore)
    vi.advanceTimersByTime(1)
    expect(FakeWebSocket.instances).toHaveLength(countBefore + 1)
  })

  test('activity within the silence window resets the watchdog and keeps the socket open', () => {
    vi.useFakeTimers()
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))

    act(() => {
      FakeWebSocket.last().emitOpen()
    })

    act(() => {
      vi.advanceTimersByTime(60_000)
    })
    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'agent_action', stage_id: 's1' })
    })

    // 120с от начала, но 60с с последней активности: меньше порога.
    act(() => {
      vi.advanceTimersByTime(60_000)
    })

    expect(FakeWebSocket.last().closed).toBe(false)
    expect(result.current.connected).toBe(true)
  })

  test('seeds history from /api/events on mount and merges live events without duplicating by seq', async () => {
    const historyPayload = [
      { type: 'stage_status_changed', stage_id: 's1', data: 'running', timestamp: '2026-07-27T10:00:00.000Z', seq: 1 },
      { type: 'stage_status_changed', stage_id: 's1', data: 'done', timestamp: '2026-07-27T10:05:00.000Z', seq: 2 },
    ]
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: true,
        json: () => Promise.resolve(historyPayload),
      }),
    )

    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))

    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'stage_status_changed', stage_id: 's1', data: 'done', seq: 2 })
    })

    await waitFor(() => {
      expect(result.current.events.some((e) => e.seq === 1 && e.payload === 'running')).toBe(true)
      expect(result.current.events.filter((e) => e.seq === 2)).toHaveLength(1)
    })
    const historic = result.current.events.find((e) => e.seq === 1)
    expect(historic?.timestamp).toBe('2026-07-27T10:00:00.000Z')
  })

  test('dedupes events without seq (e.g. agent_action) by content as a fallback', async () => {
    const historyPayload = [
      { type: 'agent_action', stage_id: 's1', data: { tool: 'Bash', detail: 'pwd' }, timestamp: '2026-07-27T10:00:00.000Z' },
    ]
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: true,
        json: () => Promise.resolve(historyPayload),
      }),
    )

    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))

    // Без seq дедуп падает на ключ по содержимому.
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'agent_action', stage_id: 's1', data: { tool: 'Bash', detail: 'pwd' } })
    })

    // Live-копия уже в ленте: ждём, пока история заменит её.
    await waitFor(() => {
      expect(result.current.events.some((e) => e.timestamp === '2026-07-27T10:00:00.000Z')).toBe(true)
    })
    expect(result.current.events.filter((e) => e.type === 'agent_action')).toHaveLength(1)
  })

  test('merge keeps chronological order when a live event races ahead of /api/events (Finding #4)', async () => {
    const history = [
      { type: 'stage_status_changed', stage_id: 's1', data: 'running', timestamp: '2026-07-27T10:00:00.000Z', seq: 1 },
      { type: 'stage_status_changed', stage_id: 's1', data: 'awaiting_approval', timestamp: '2026-07-27T10:01:00.000Z', seq: 2 },
      { type: 'stage_status_changed', stage_id: 's1', data: 'done', timestamp: '2026-07-27T10:02:00.000Z', seq: 3 },
    ]
    let resolveFetch: (value: unknown) => void = () => {}
    const fetchPromise = new Promise((res) => {
      resolveFetch = res
    })
    vi.stubGlobal(
      'fetch',
      vi.fn().mockReturnValue(fetchPromise),
    )

    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    // seq=2 приходит по WS до резолва /api/events.
    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'stage_status_changed', stage_id: 's1', data: 'awaiting_approval', seq: 2 })
    })
    await act(async () => {
      resolveFetch({ ok: true, json: () => Promise.resolve(history) })
      await fetchPromise
    })

    await waitFor(() => {
      expect(result.current.events).toHaveLength(3)
    })
    expect(result.current.events.map((e) => e.seq)).toEqual([1, 2, 3])
  })

  test('F20: a live event arriving before the reconnect history resolves stays after the recovered suffix', async () => {
    const history = Array.from({ length: 10 }, (_, i) => ({ type: 'agent_action', stage_id: 's1', data: {}, seq: i + 1 }))
    let resolveFetch: (value: unknown) => void = () => {}
    const fetchPromise = new Promise((res) => {
      resolveFetch = res
    })
    vi.stubGlobal('fetch', vi.fn().mockReturnValue(fetchPromise))

    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    for (const seq of [1, 2, 11]) {
      act(() => {
        FakeWebSocket.last().emitMessage({ type: 'agent_action', stage_id: 's1', data: {}, seq })
      })
    }
    await act(async () => {
      resolveFetch({ ok: true, json: () => Promise.resolve(history) })
      await fetchPromise
    })

    await waitFor(() => {
      expect(result.current.events).toHaveLength(11)
    })
    expect(result.current.events.map((e) => e.seq)).toEqual([1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11])
  })

  // Без seq дедуп по контенту.
  test('dialog_question arriving live first, then the same question in history — one row', async () => {
    const questionPayload = { id: 'q1', question: 'Proceed?', options: ['yes', 'no'] }
    let resolveFetch: (value: unknown) => void = () => {}
    const fetchPromise = new Promise((res) => {
      resolveFetch = res
    })
    vi.stubGlobal('fetch', vi.fn().mockReturnValue(fetchPromise))

    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'dialog_question', stage_id: 's1', data: questionPayload })
    })

    await act(async () => {
      resolveFetch({
        ok: true,
        json: () =>
          Promise.resolve([
            { type: 'dialog_question', stage_id: 's1', data: questionPayload, timestamp: '2026-09-15T10:00:00.000Z' },
          ]),
      })
      await fetchPromise
    })

    await waitFor(() => {
      expect(result.current.events.filter((e) => e.type === 'dialog_question')).toHaveLength(1)
    })
  })

  test('dialog_question already in history, then the same question arrives live — dedup keeps one row', async () => {
    const questionPayload = { id: 'q1', question: 'Proceed?', options: ['yes', 'no'] }
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: true,
        json: () =>
          Promise.resolve([
            { type: 'dialog_question', stage_id: 's1', data: questionPayload, timestamp: '2026-09-15T10:00:00.000Z' },
          ]),
      }),
    )

    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))

    await waitFor(() => {
      expect(result.current.events.filter((e) => e.type === 'dialog_question')).toHaveLength(1)
    })

    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'dialog_question', stage_id: 's1', data: questionPayload })
    })

    expect(result.current.events.filter((e) => e.type === 'dialog_question')).toHaveLength(1)
  })

  // Одна FSM-transition может дать два события с общим seq: ключ учитывает и type.
  test('stage_status_changed and retry_scheduled sharing the same seq both survive merge with history', async () => {
    let resolveFetch: (value: unknown) => void = () => {}
    const fetchPromise = new Promise((res) => {
      resolveFetch = res
    })
    vi.stubGlobal('fetch', vi.fn().mockReturnValue(fetchPromise))

    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'stage_status_changed', stage_id: 's1', data: 'retrying', seq: 5 })
    })

    await act(async () => {
      resolveFetch({
        ok: true,
        json: () =>
          Promise.resolve([
            {
              type: 'retry_scheduled',
              stage_id: 's1',
              data: { attempt: 1 },
              timestamp: '2026-09-15T10:00:00.000Z',
              seq: 5,
            },
          ]),
      })
      await fetchPromise
    })

    await waitFor(() => {
      expect(result.current.events).toHaveLength(2)
    })
    expect(result.current.events.map((e) => e.type).sort()).toEqual(['retry_scheduled', 'stage_status_changed'])
  })

  // Контент-дедуп не должен схлопывать легитимные повторы agent_action/script_output.
  test('identical seq-less agent_action live messages are not content-deduped', () => {
    vi.useFakeTimers()
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'agent_action', stage_id: 's1', data: { tool: 'Bash', detail: 'pwd' } })
      FakeWebSocket.last().emitMessage({ type: 'agent_action', stage_id: 's1', data: { tool: 'Bash', detail: 'pwd' } })
    })

    flushFeed()
    expect(result.current.events).toHaveLength(2)
  })

  // Уникальный id в payload делает контент-ключ надёжным.
  test('the same agent_note arriving live and via history collapses to one row', () => {
    const notePayload = { id: 7, text: 'fix it' }
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'agent_note', stage_id: 's1', data: notePayload })
      FakeWebSocket.last().emitMessage({ type: 'agent_note', stage_id: 's1', data: notePayload })
    })

    expect(result.current.events.filter((e) => e.type === 'agent_note')).toHaveLength(1)
  })

  test('two agent_notes with identical text but different id are not collapsed', () => {
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'agent_note', stage_id: 's1', data: { id: 1, text: 'fix it' } })
      FakeWebSocket.last().emitMessage({ type: 'agent_note', stage_id: 's1', data: { id: 2, text: 'fix it' } })
    })

    expect(result.current.events.filter((e) => e.type === 'agent_note')).toHaveLength(2)
  })

  test('a script_failed present in both history and live resolves to one row via mergeCapped', () => {
    const scriptFailed = (): AfmEvent => ({
      type: 'script_failed',
      payload: { error: 'exit status 1', stderr_tail: 'boom', seq: '1' },
      stageId: 's1',
      timestamp: '2026-09-23T10:00:00.000Z',
      seq: undefined,
    })

    const history = [scriptFailed()]
    const live = [scriptFailed()] // тот же контент (тот же seq) — дубликат по dedupeKey

    const merged = mergeCapped(history, live, 10)
    expect(merged.filter((e) => e.type === 'script_failed')).toHaveLength(1)
  })

  test('script_failed already in history, then the same script_failed arrives live — dedup keeps one row', async () => {
    const scriptFailedPayload = { error: 'exit status 1', stderr_tail: 'boom', seq: '1' }
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: true,
        json: () =>
          Promise.resolve([
            { type: 'script_failed', stage_id: 's1', data: scriptFailedPayload, timestamp: '2026-09-23T10:00:00.000Z' },
          ]),
      }),
    )

    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))

    await waitFor(() => {
      expect(result.current.events.filter((e) => e.type === 'script_failed')).toHaveLength(1)
    })

    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'script_failed', stage_id: 's1', data: scriptFailedPayload })
    })

    expect(result.current.events.filter((e) => e.type === 'script_failed')).toHaveLength(1)
  })

  test('two script_failed for the same stage with different seq are both kept (distinct occurrences)', () => {
    vi.useFakeTimers()
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))

    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage({
        type: 'script_failed',
        stage_id: 's1',
        data: { error: 'exit status 1', stderr_tail: 'boom', seq: '1' },
      })
      FakeWebSocket.last().emitMessage({
        type: 'script_failed',
        stage_id: 's1',
        data: { error: 'exit status 1', stderr_tail: 'boom', seq: '2' },
      })
    })

    flushFeed()
    expect(result.current.events.filter((e) => e.type === 'script_failed')).toHaveLength(2)
  })

  test('the same navigable auto_answered arriving via WS then history collapses to one row', async () => {
    const answerPayload = { phase: 'implementation', id: 'q7', answer: 'Option B', from_options: true, question_title: 'Which?', dialog: true }
    let resolveFetch: (value: unknown) => void = () => {}
    const fetchPromise = new Promise((res) => {
      resolveFetch = res
    })
    vi.stubGlobal('fetch', vi.fn().mockReturnValue(fetchPromise))

    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'auto_answered', stage_id: 's1', data: answerPayload })
    })

    await act(async () => {
      resolveFetch({
        ok: true,
        json: () =>
          Promise.resolve([
            { type: 'auto_answered', stage_id: 's1', data: answerPayload, timestamp: '2026-09-15T10:00:00.000Z' },
          ]),
      })
      await fetchPromise
    })

    await waitFor(() => {
      expect(result.current.events.filter((e) => e.type === 'auto_answered')).toHaveLength(1)
    })
  })

  test('navigable auto_answered already in history, then the same one arrives live — dedup keeps one row', async () => {
    const answerPayload = { phase: 'implementation', id: 'q7', answer: 'Option B', from_options: true, question_title: 'Which?', dialog: true }
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: true,
        json: () =>
          Promise.resolve([
            { type: 'auto_answered', stage_id: 's1', data: answerPayload, timestamp: '2026-09-15T10:00:00.000Z' },
          ]),
      }),
    )

    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))

    await waitFor(() => {
      expect(result.current.events.filter((e) => e.type === 'auto_answered')).toHaveLength(1)
    })

    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'auto_answered', stage_id: 's1', data: answerPayload })
    })

    expect(result.current.events.filter((e) => e.type === 'auto_answered')).toHaveLength(1)
  })

  // Ключ из именованных полей, порядок ключей payload не важен.
  test('navigable auto_answered dedupes regardless of payload key order (WS vs history)', async () => {
    const wsPayload = { dialog: true, id: 'q7', phase: 'implementation', answer: 'Option B', from_options: true }
    const historyPayload = { phase: 'implementation', id: 'q7', answer: 'Option B', dialog: true, from_options: true }
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: true,
        json: () =>
          Promise.resolve([
            { type: 'auto_answered', stage_id: 's1', data: historyPayload, timestamp: '2026-09-15T10:00:00.000Z' },
          ]),
      }),
    )

    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))

    await waitFor(() => {
      expect(result.current.events.filter((e) => e.type === 'auto_answered')).toHaveLength(1)
    })

    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'auto_answered', stage_id: 's1', data: wsPayload })
    })

    expect(result.current.events.filter((e) => e.type === 'auto_answered')).toHaveLength(1)
  })

  // Ключ включает answer.
  test('two navigable auto_answered with same id/phase but different answer are both kept', () => {
    vi.useFakeTimers()
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'auto_answered', stage_id: 's1', data: { phase: 'planning', id: 'q1', answer: 'yes', dialog: true } })
      FakeWebSocket.last().emitMessage({ type: 'auto_answered', stage_id: 's1', data: { phase: 'planning', id: 'q1', answer: 'no', dialog: true } })
    })

    flushFeed()
    expect(result.current.events.filter((e) => e.type === 'auto_answered')).toHaveLength(2)
  })

  // Без dialog-флага dialog-дедупа нет: сообщения ремонта с одним id остаются оба.
  test('two different repair auto_answered (no dialog flag) are both kept', () => {
    vi.useFakeTimers()
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'auto_answered', stage_id: 's1', data: { phase: 'planning', id: 'q1', answer: '⚙️ step 1' } })
      FakeWebSocket.last().emitMessage({ type: 'auto_answered', stage_id: 's1', data: { phase: 'planning', id: 'q1', answer: '⚙️ step 2' } })
    })

    flushFeed()
    expect(result.current.events.filter((e) => e.type === 'auto_answered')).toHaveLength(2)
  })

  // Ключ включает stageId и phase.
  test('navigable auto_answered with same id/answer but different stage or phase are both kept', () => {
    vi.useFakeTimers()
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'auto_answered', stage_id: 's1', data: { phase: 'planning', id: 'q1', answer: 'yes', dialog: true } })
      FakeWebSocket.last().emitMessage({ type: 'auto_answered', stage_id: 's2', data: { phase: 'planning', id: 'q1', answer: 'yes', dialog: true } })
      FakeWebSocket.last().emitMessage({ type: 'auto_answered', stage_id: 's1', data: { phase: 'implementation', id: 'q1', answer: 'yes', dialog: true } })
    })

    flushFeed()
    expect(result.current.events.filter((e) => e.type === 'auto_answered')).toHaveLength(3)
  })

  // Агент может переиспользовать отвеченный id для другого вопроса.
  test('two dialog_question with same id/phase but different title are both kept', () => {
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'dialog_question', stage_id: 's1', data: { phase: 'planning', id: 'q1', title: 'Use Postgres?' } })
      FakeWebSocket.last().emitMessage({ type: 'dialog_question', stage_id: 's1', data: { phase: 'planning', id: 'q1', title: 'Enable cache?' } })
    })

    expect(result.current.events.filter((e) => e.type === 'dialog_question')).toHaveLength(2)
  })

  // Переиспользованный id с тем же answer, но для разных вопросов.
  test('two navigable auto_answered with same id/answer but different question_title are both kept', () => {
    vi.useFakeTimers()
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage({ type: 'auto_answered', stage_id: 's1', data: { phase: 'planning', id: 'q1', answer: 'Yes', question_title: 'Use Postgres?', dialog: true } })
      FakeWebSocket.last().emitMessage({ type: 'auto_answered', stage_id: 's1', data: { phase: 'planning', id: 'q1', answer: 'Yes', question_title: 'Enable cache?', dialog: true } })
    })

    flushFeed()
    expect(result.current.events.filter((e) => e.type === 'auto_answered')).toHaveLength(2)
  })

  test('re-fetches and merges /api/events after a reconnect completes (not just on initial mount)', () => {
    vi.useFakeTimers()
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: () => Promise.resolve([]) })
    vi.stubGlobal('fetch', fetchMock)

    renderHook(() => useEventFeed('/ws', 'run-a'))
    expect(fetchMock).toHaveBeenCalledTimes(1)

    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    // Первый onopen не реконнект.
    expect(fetchMock).toHaveBeenCalledTimes(1)

    act(() => {
      FakeWebSocket.last().emitClose()
    })
    act(() => {
      vi.advanceTimersByTime(1000)
    })
    expect(FakeWebSocket.instances).toHaveLength(2)

    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    expect(fetchMock).toHaveBeenCalledTimes(2)
  })

  test('reconnect with a history window shorter than the live window keeps order and drops nothing', async () => {
    vi.useFakeTimers()
    const raw = (n: number) => ({ type: 'agent_action', stage_id: 's1', seq: n, timestamp: '2026-11-09T10:00:00.000Z' })
    const range = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, i) => raw(from + i))
    const fetchMock = vi.fn()
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve([]) })
      .mockResolvedValue({ ok: true, json: () => Promise.resolve(range(101, 320)) })
    vi.stubGlobal('fetch', fetchMock)

    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    await act(async () => { await vi.advanceTimersByTimeAsync(0) })
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      for (const e of range(1, 300)) FakeWebSocket.last().emitMessage(e)
    })
    flushFeed()
    act(() => {
      FakeWebSocket.last().emitClose()
    })
    await act(async () => { await vi.advanceTimersByTimeAsync(1000) })
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    await act(async () => { await vi.advanceTimersByTimeAsync(0) })

    const seqs = result.current.events.map((e) => e.seq as number)
    expect(seqs).toEqual(range(1, 320).map((e) => e.seq))
  })

  // These events carry no `seq`, so reconnect dedup falls back to the content key.
  test('TestHistory_WebSocketLossCompensatedByCursorReplay', async () => {
    vi.useFakeTimers()
    const missed = { type: 'discussion_message', stage_id: 'impl', data: { author: 'reviewer', text: 'please add a timeout' }, timestamp: '2026-10-16T10:00:00.000Z' }
    const fetchMock = vi.fn()
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve([]) })
      .mockResolvedValue({ ok: true, json: () => Promise.resolve([missed]) })

    vi.stubGlobal('fetch', fetchMock)
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    await act(async () => { await vi.advanceTimersByTimeAsync(0) })

    act(() => {
      FakeWebSocket.last().emitOpen() // first connect — not a reconnect, no extra fetch
    })
    expect(result.current.events.filter((e) => e.type === 'discussion_message')).toHaveLength(0)

    act(() => {
      FakeWebSocket.last().emitClose()
    })
    await act(async () => { await vi.advanceTimersByTimeAsync(1000) })
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    await act(async () => { await vi.advanceTimersByTimeAsync(0) })

    expect(result.current.events.filter((e) => e.type === 'discussion_message')).toHaveLength(1)
    expect(result.current.events.find((e) => e.type === 'discussion_message')?.payload).toEqual(missed.data)
  })

  test('TestHistory_NoDuplicatesAfterReconnect', async () => {
    vi.useFakeTimers()
    const msg = { type: 'discussion_message', stage_id: 'impl', data: { author: 'reviewer', text: 'please add a timeout' } }
    const fetchMock = vi.fn()
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve([]) })
      .mockResolvedValue({ ok: true, json: () => Promise.resolve([{ ...msg, timestamp: '2026-10-16T10:00:00.000Z' }]) })
    vi.stubGlobal('fetch', fetchMock)

    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    await act(async () => { await vi.advanceTimersByTimeAsync(0) })
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage(msg)
    })
    flushFeed()
    expect(result.current.events.filter((e) => e.type === 'discussion_message')).toHaveLength(1)

    act(() => {
      FakeWebSocket.last().emitClose()
    })
    await act(async () => { await vi.advanceTimersByTimeAsync(1000) })
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    await act(async () => { await vi.advanceTimersByTimeAsync(0) })

    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(result.current.events.filter((e) => e.type === 'discussion_message')).toHaveLength(1)
  })

  // mesh_* notices carry no `seq` either.
  test('TestHistory_NoDuplicatesAfterReconnect_MeshEvent', async () => {
    vi.useFakeTimers()
    const msg = { type: 'mesh_message', stage_id: '', data: { message_id: 'm1', thread_id: 't1', sender_id: 'qa', kind: 'message' } }
    const fetchMock = vi.fn()
      .mockResolvedValueOnce({ ok: true, json: () => Promise.resolve([]) })
      .mockResolvedValue({ ok: true, json: () => Promise.resolve([{ ...msg, timestamp: '2026-10-18T10:00:00.000Z' }]) })
    vi.stubGlobal('fetch', fetchMock)

    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    await act(async () => { await vi.advanceTimersByTimeAsync(0) })
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    act(() => {
      FakeWebSocket.last().emitMessage(msg)
    })
    flushFeed()
    expect(result.current.events.filter((e) => e.type === 'mesh_message')).toHaveLength(1)

    act(() => {
      FakeWebSocket.last().emitClose()
    })
    await act(async () => { await vi.advanceTimersByTimeAsync(1000) })
    act(() => {
      FakeWebSocket.last().emitOpen()
    })
    await act(async () => { await vi.advanceTimersByTimeAsync(0) })

    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(result.current.events.filter((e) => e.type === 'mesh_message')).toHaveLength(1)
  })
  describe('batching', () => {
    function renderCounted(runId = 'run-a') {
      const renders = { count: 0 }
      const hook = renderHook(
        ({ id }) => {
          renders.count += 1
          return useEventFeed('/ws', id)
        },
        { initialProps: { id: runId } },
      )
      return { ...hook, renders }
    }

    function emit(type: string, data: unknown, stageId = 's1') {
      FakeWebSocket.last().emitMessage({ type, data, stage_id: stageId })
    }

    test('a burst inside one flush window publishes once', () => {
      vi.useFakeTimers()
      const { result, renders } = renderCounted()
      const before = renders.count

      act(() => {
        for (let i = 0; i < 50; i += 1) emit('agent_action', i)
      })
      expect(result.current.events).toHaveLength(0)
      expect(renders.count).toBe(before)

      flushFeed()
      expect(result.current.events).toHaveLength(50)
      expect(renders.count).toBe(before + 1)
    })

    test('a significant event publishes the whole queue immediately, in order', () => {
      vi.useFakeTimers()
      const { result } = renderCounted()

      act(() => {
        emit('agent_action', 'a')
        emit('approved', 'b')
      })

      expect(result.current.events.map((e) => e.payload)).toEqual(['a', 'b'])
      expect(result.current.significantVersion).toBe(1)
    })

    test('a significant event in the middle of a batch bumps significantVersion once', () => {
      vi.useFakeTimers()
      const { result } = renderCounted()

      act(() => {
        emit('agent_action', 'a')
        emit('approved', 'b')
        emit('agent_action', 'c')
        emit('agent_action', 'd')
      })
      flushFeed()

      expect(result.current.events.map((e) => e.payload)).toEqual(['a', 'b', 'c', 'd'])
      expect(result.current.significantVersion).toBe(1)
    })

    test('non-significant events and collapsed duplicates leave significantVersion alone', () => {
      vi.useFakeTimers()
      const { result } = renderCounted()

      act(() => {
        emit('stage_status_changed', 'ready')
      })
      expect(result.current.significantVersion).toBe(1)

      act(() => {
        emit('stage_status_changed', 'ready')
        emit('agent_action', 'x')
      })
      flushFeed()

      expect(result.current.events).toHaveLength(2)
      expect(result.current.significantVersion).toBe(1)
    })

    test('activity batches with the same flush', () => {
      vi.useFakeTimers()
      const { result, renders } = renderCounted()
      const before = renders.count

      act(() => {
        for (let i = 0; i < 5; i += 1) {
          emit('assistant_activity', { event_id: `act-${i}`, task_id: 't1', occurred_at: '2026-10-27T12:00:00Z', tool: 'Bash', detail: '' })
        }
        emit('agent_action', 'x')
      })
      flushFeed()

      expect(result.current.activity).toHaveLength(5)
      expect(result.current.events).toHaveLength(1)
      expect(renders.count).toBe(before + 1)
    })

    test('a history merge inside the flush window also publishes queued activity', async () => {
      vi.useFakeTimers()
      let resolveFetch: (value: unknown) => void = () => {}
      vi.stubGlobal('fetch', vi.fn().mockReturnValue(new Promise((resolve) => { resolveFetch = resolve })))
      const { result } = renderCounted()

      act(() => {
        emit('assistant_activity', { event_id: 'act-1', task_id: 't1', occurred_at: '2026-10-27T12:00:00Z', tool: 'Bash', detail: '' })
        emit('agent_action', 'x')
      })
      await act(async () => {
        resolveFetch({ ok: true, json: () => Promise.resolve([]) })
        await vi.advanceTimersByTimeAsync(FEED_FLUSH_MS)
      })

      expect(result.current.activity.map((e) => e.eventId)).toEqual(['act-1'])
      expect(result.current.events.map((e) => e.payload)).toEqual(['x'])
    })

    test('a dropped connection publishes the queue before reporting disconnected', () => {
      vi.useFakeTimers()
      const { result } = renderCounted()
      act(() => {
        FakeWebSocket.last().emitOpen()
        emit('agent_action', 'queued')
      })
      expect(result.current.events).toHaveLength(0)

      act(() => {
        FakeWebSocket.last().emitClose()
      })

      expect(result.current.events).toHaveLength(1)
      expect(result.current.connected).toBe(false)
    })

    test('a history merge publishes the queued live events after the history, once', async () => {
      vi.useFakeTimers()
      const history = [{ type: 'agent_action', stage_id: 's1', data: 'h', seq: 1, timestamp: '2026-11-09T10:00:00Z' }]
      vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true, json: () => Promise.resolve(history) }))
      const { result } = renderCounted()
      act(() => {
        emit('agent_action', 'live')
      })

      await act(async () => {
        await vi.advanceTimersByTimeAsync(0)
      })

      expect(result.current.events.map((e) => e.payload)).toEqual(['h', 'live'])
      flushFeed()
      expect(result.current.events.map((e) => e.payload)).toEqual(['h', 'live'])
    })

    test('a history merge with a new significant event bumps significantVersion', async () => {
      vi.useFakeTimers()
      const history = [{ type: 'approved', stage_id: 's1', data: 'ok', seq: 7, timestamp: '2026-11-09T10:00:00Z' }]
      vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true, json: () => Promise.resolve(history) }))
      const { result } = renderCounted()

      await act(async () => {
        await vi.advanceTimersByTimeAsync(0)
      })

      expect(result.current.significantVersion).toBe(1)
    })

    test('an evicted dedupe key is accepted again', () => {
      vi.useFakeTimers()
      const { result } = renderCounted()
      const note = { id: 'n1', text: 'hello' }

      act(() => {
        emit('agent_note', note)
        emit('agent_note', note)
      })
      expect(result.current.events).toHaveLength(1)

      act(() => {
        for (let i = 0; i < 10000; i += 1) emit('agent_action', i)
      })
      flushFeed()
      expect(result.current.events).toHaveLength(10000)
      expect(result.current.events.some((e) => e.type === 'agent_note')).toBe(false)

      act(() => {
        emit('agent_note', note)
      })
      expect(result.current.events.filter((e) => e.type === 'agent_note')).toHaveLength(1)
    })

    test('a run change drops the queued events and their timer', () => {
      vi.useFakeTimers()
      const { result, rerender } = renderCounted('run-a')
      act(() => {
        emit('agent_action', 'old')
      })

      rerender({ id: 'run-b' })
      flushFeed()
      expect(result.current.events).toEqual([])

      act(() => {
        emit('agent_action', 'new')
      })
      flushFeed()
      expect(result.current.events.map((e) => e.payload)).toEqual(['new'])
    })

    test('unmount discards the queue without publishing', () => {
      vi.useFakeTimers()
      const { unmount } = renderCounted()
      act(() => {
        emit('agent_action', 'x')
      })

      unmount()

      expect(vi.getTimerCount()).toBe(0)
    })
  })

  describe('run change', () => {
    const history = (stageId: string, seq: number) => ({ type: 'agent_action', stage_id: stageId, seq, timestamp: '2026-01-01T00:00:00.000Z' })

    test('a new run drops the old events and subscription, and shows only its own feed even with the same stage and seq', async () => {
      const histories: Record<string, unknown[]> = { 'run-a': [history('s1', 1)], 'run-b': [history('s1', 1)] }
      let served = 'run-a'
      vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => histories[served] })))

      const { result, rerender } = renderHook(({ runId }) => useEventFeed('/ws', runId), { initialProps: { runId: 'run-a' } })
      await waitFor(() => expect(result.current.events).toHaveLength(1))
      const first = FakeWebSocket.last()
      act(() => first.emitOpen())
      expect(result.current.connected).toBe(true)

      served = 'run-b'
      histories['run-b'] = [{ ...history('s1', 1), type: 'approved' }]
      rerender({ runId: 'run-b' })

      expect(first.closed).toBe(true)
      expect(FakeWebSocket.instances).toHaveLength(2)
      expect(result.current.events).toEqual([]) // never a frame of run A's feed under run B
      expect(result.current.connected).toBe(false)
      await waitFor(() => expect(result.current.events).toHaveLength(1))
      expect(result.current.events[0]?.type).toBe('approved')

      act(() => first.emitMessage({ type: 'agent_action', data: 'late A', stage_id: 's1', seq: 2 }))
      expect(result.current.events).toHaveLength(1)
    })

    test('a late history response of the old run is ignored', async () => {
      let resolveA: (v: unknown) => void = () => {}
      const fetchMock = vi.fn()
        .mockReturnValueOnce(new Promise((res) => { resolveA = res }))
        .mockResolvedValue({ ok: true, json: async () => [history('s1', 7)] })
      vi.stubGlobal('fetch', fetchMock)

      const { result, rerender } = renderHook(({ runId }) => useEventFeed('/ws', runId), { initialProps: { runId: 'run-a' } })
      rerender({ runId: 'run-b' })
      await waitFor(() => expect(result.current.events).toHaveLength(1))

      await act(async () => {
        resolveA({ ok: true, json: async () => [history('s1', 1), history('s1', 2)] })
        await Promise.resolve()
      })
      expect(result.current.events.map((e) => e.seq)).toEqual([7])
    })

    test("the first run id ('' → run) keeps the events and the connection", async () => {
      vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => [] })))
      const { result, rerender } = renderHook(({ runId }) => useEventFeed('/ws', runId), { initialProps: { runId: '' } })
      act(() => FakeWebSocket.last().emitOpen())
      act(() => FakeWebSocket.last().emitMessage({ type: 'approved', data: 'ok', stage_id: 's1', seq: 1 }))
      expect(result.current.events).toHaveLength(1)

      rerender({ runId: 'run-a' })

      expect(result.current.events).toHaveLength(1)
      expect(result.current.connected).toBe(true)
      expect(FakeWebSocket.instances).toHaveLength(1)
    })
  })
})

describe('toEvent receipts', () => {
  const action = { type: 'agent_action', stage_id: 's1', data: { tool: 'Read', detail: 'f' } }

  test('two live events without seq get distinct receipts', () => {
    const [a, b] = [toEvent(action), toEvent(action)]
    expect(a.receipt).toBeDefined()
    expect(b.receipt).toBeDefined()
    expect(a.receipt).not.toBe(b.receipt)
  })

  test('a history event and an event with seq get none', () => {
    expect(toEvent({ ...action, timestamp: '2026-01-01T10:00:00Z' })).not.toHaveProperty('receipt')
    expect(toEvent({ ...action, seq: 4 })).not.toHaveProperty('receipt')
  })
})

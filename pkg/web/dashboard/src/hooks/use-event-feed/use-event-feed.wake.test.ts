import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest'
import { FEED_FLUSH_MS, useEventFeed } from './use-event-feed'

// Мёртвый сокет: close() отправлен, а onclose приходит до минуты спустя, как в браузере после сна.
class SleepySocket {
  static instances: SleepySocket[] = []
  onopen: (() => void) | null = null
  onclose: (() => void) | null = null
  onmessage: ((event: { data: string }) => void) | null = null
  closeCalls = 0

  constructor(readonly url: string) {
    SleepySocket.instances.push(this)
  }

  close() {
    this.closeCalls++
  }

  emitMessage(data: unknown) {
    this.onmessage?.({ data: JSON.stringify(data) })
  }
}

const action = (id: string) => ({ type: 'agent_action', stage_id: 's1', data: { id, tool: 'Bash', detail: 'same' } })
const stored = (...ids: string[]) => ids.map((id) => ({ ...action(id), timestamp: '2027-01-02T10:00:00Z' }))
const missed = stored('missed')[0]!

function showTab() {
  Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
  document.dispatchEvent(new Event('visibilitychange'))
}

describe('useEventFeed after sleep', () => {
  let history: unknown[] = []

  beforeEach(() => {
    history = []
    SleepySocket.instances = []
    vi.stubGlobal('WebSocket', SleepySocket)
    vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => history })))
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.useRealTimers()
  })

  test.each([
    ['the tab is shown again', showTab],
    ['the network is back', () => window.dispatchEvent(new Event('online'))],
  ])('loads the missed events at once when %s', async (_name, wake) => {
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => SleepySocket.instances[0]!.onopen?.())
    await act(() => new Promise((resolve) => setTimeout(resolve, 200)))
    expect(result.current.events).toEqual([])
    history = [missed]

    act(wake)

    await waitFor(() => expect(result.current.events.map((e) => e.payload)).toEqual([missed.data]))
  })

  test('opens a new connection at once when the tab is shown after a long silence', () => {
    vi.useFakeTimers()
    renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => SleepySocket.instances[0]!.onopen?.())

    // Ноутбук спал 10 минут: часы ушли вперёд, таймеры не тикали.
    vi.setSystemTime(Date.now() + 10 * 60_000)
    act(showTab)

    expect(SleepySocket.instances).toHaveLength(2)
  })

  test('a visible tab replaces a silent connection without waiting for it to close', () => {
    vi.useFakeTimers()
    renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => SleepySocket.instances[0]!.onopen?.())

    act(() => vi.advanceTimersByTime(80_000))

    expect(SleepySocket.instances.length).toBeGreaterThan(1)
  })

  test('a recent message keeps the connection on a tab switch, and the history is still read', async () => {
    vi.useFakeTimers()
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => SleepySocket.instances[0]!.onopen?.())
    await act(() => vi.advanceTimersByTimeAsync(FEED_FLUSH_MS))
    act(() => SleepySocket.instances[0]!.emitMessage({ type: 'agent_action', stage_id: 's1', data: 'live' }))
    await act(() => vi.advanceTimersByTimeAsync(20_000))
    const reads = vi.mocked(fetch).mock.calls.length
    history = [missed]

    act(showTab)
    await act(() => vi.advanceTimersByTimeAsync(FEED_FLUSH_MS))

    expect(SleepySocket.instances).toHaveLength(1)
    expect(vi.mocked(fetch).mock.calls.length).toBe(reads + 1)
    expect(result.current.connected).toBe(true)
    expect(result.current.events.map((e) => e.payload)).toContain(missed.data)
  })

  test('the replaced connection no longer affects the feed', async () => {
    vi.useFakeTimers()
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => SleepySocket.instances[0]!.onopen?.())
    await act(() => vi.advanceTimersByTimeAsync(50_000))
    expect(SleepySocket.instances).toHaveLength(2)
    act(() => SleepySocket.instances[1]!.onopen?.())

    act(() => {
      SleepySocket.instances[0]!.emitMessage({ type: 'agent_action', stage_id: 's1', data: 'late' })
      SleepySocket.instances[0]!.onclose?.()
    })
    await act(() => vi.advanceTimersByTimeAsync(12_000))

    expect(SleepySocket.instances).toHaveLength(2)
    expect(result.current.connected).toBe(true)
    expect(result.current.events).toEqual([])
  })

  test('returning during the reconnect pause opens one new connection at once and none later', async () => {
    vi.useFakeTimers()
    renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => SleepySocket.instances[0]!.onopen?.())
    act(() => SleepySocket.instances[0]!.onclose?.())

    act(showTab)
    expect(SleepySocket.instances).toHaveLength(2)
    await act(() => vi.advanceTimersByTimeAsync(5_000))

    expect(SleepySocket.instances).toHaveLength(2)
  })

  test('an event between the first history snapshot and the subscription is not lost', async () => {
    vi.useFakeTimers()
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    await act(() => vi.advanceTimersByTimeAsync(FEED_FLUSH_MS))
    history = [missed]

    act(() => SleepySocket.instances[0]!.onopen?.())
    await act(() => vi.advanceTimersByTimeAsync(FEED_FLUSH_MS))

    expect(result.current.events.map((e) => e.payload)).toEqual([missed.data])
  })

  test('actions received while the history is read or after it are one row each', async () => {
    vi.useFakeTimers()
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    await act(() => vi.advanceTimersByTimeAsync(FEED_FLUSH_MS))
    history = stored('1', '2')
    act(() => SleepySocket.instances[0]!.onopen?.())
    act(() => SleepySocket.instances[0]!.emitMessage(action('2')))
    await act(() => vi.advanceTimersByTimeAsync(1_000))

    act(() => {
      SleepySocket.instances[0]!.emitMessage(action('1'))
      SleepySocket.instances[0]!.emitMessage(action('3'))
    })
    await act(() => vi.advanceTimersByTimeAsync(FEED_FLUSH_MS))

    expect(result.current.events.map((e) => e.payload)).toEqual(stored('1', '2', '3').map((e) => e.data))
  })

  test('history reads finishing in reverse order keep every row and their order', async () => {
    vi.useFakeTimers()
    const reads: ((rows: unknown[]) => void)[] = []
    vi.stubGlobal('fetch', vi.fn(() => new Promise((resolve) => reads.push((rows) => resolve({ ok: true, json: async () => rows })))))
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => SleepySocket.instances[0]!.onopen?.())
    act(showTab)
    // Чтения: монтирование, открытие сокета, возврат на вкладку.
    expect(reads).toHaveLength(3)

    reads[2]!(stored('1', '2', '3'))
    await act(() => vi.advanceTimersByTimeAsync(0))
    reads[0]!(stored('1', '2'))
    reads[1]!(stored('1', '2'))
    await act(() => vi.advanceTimersByTimeAsync(0))

    expect(result.current.events.map((e) => e.payload)).toEqual(stored('1', '2', '3').map((e) => e.data))
  })

  test('the feed stays when the history cannot be read after afm exited', async () => {
    vi.useFakeTimers()
    const { result } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => SleepySocket.instances[0]!.onopen?.())
    act(() => SleepySocket.instances[0]!.emitMessage({ type: 'agent_action', stage_id: 's1', data: 'seen' }))
    await act(() => vi.advanceTimersByTimeAsync(FEED_FLUSH_MS * 2))
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new Error('afm is gone')))

    act(() => SleepySocket.instances[0]!.onclose?.())
    act(showTab)
    act(() => SleepySocket.instances.at(-1)!.onclose?.())
    await act(() => vi.advanceTimersByTimeAsync(30_000))

    expect(result.current.events.map((e) => e.payload)).toEqual(['seen'])
  })

  test('tab events after unmount start nothing', async () => {
    vi.useFakeTimers()
    const { unmount } = renderHook(() => useEventFeed('/ws', 'run-a'))
    act(() => SleepySocket.instances[0]!.onopen?.())
    unmount()
    const reads = vi.mocked(fetch).mock.calls.length

    act(showTab)
    act(() => window.dispatchEvent(new Event('online')))
    await act(() => vi.advanceTimersByTimeAsync(60_000))

    expect(SleepySocket.instances).toHaveLength(1)
    expect(vi.mocked(fetch).mock.calls.length).toBe(reads)
  })
})

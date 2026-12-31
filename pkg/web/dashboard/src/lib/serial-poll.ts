// Loads never overlap: ticks during a load coalesce into one after it, so responses apply in request order.

export type SerialPoll = {
  // Or once more after the running load.
  now: () => Promise<void>
  // A running load sees isStopped() on response.
  stop: () => void
}

// `load` checks isStopped() before applying; a rejection is swallowed so the next tick runs.
export function startSerialPoll(load: (isStopped: () => boolean) => Promise<void>, intervalMs: number): SerialPoll {
  let stopped = false
  let running: Promise<void> | null = null
  let queued: Promise<void> | null = null
  const isStopped = (): boolean => stopped

  function runOnce(): Promise<void> {
    const current = load(isStopped)
      .catch(() => {})
      .finally(() => {
        running = null
      })
    running = current
    return current
  }

  function now(): Promise<void> {
    if (stopped) return Promise.resolve()
    if (running === null) return runOnce()
    if (queued === null) {
      queued = running.then(() => {
        queued = null
        return stopped ? undefined : runOnce()
      })
    }
    return queued
  }

  void now()
  const timer = setInterval(() => void now(), intervalMs)

  return {
    now,
    stop: () => {
      stopped = true
      clearInterval(timer)
    },
  }
}

export type PagedRead = { next: number; hasMore: boolean }

// A failed page rejects the whole read, so the caller keeps its cursor.
export async function readPagesFrom<P extends PagedRead>(cursor: number, fetchPage: (cursor: number) => Promise<P>): Promise<{ pages: P[]; cursor: number }> {
  const pages: P[] = []
  let next = cursor
  for (;;) {
    const page = await fetchPage(next)
    pages.push(page)
    const advanced = page.next > next
    next = Math.max(next, page.next)
    if (!page.hasMore || !advanced) return { pages, cursor: next }
  }
}

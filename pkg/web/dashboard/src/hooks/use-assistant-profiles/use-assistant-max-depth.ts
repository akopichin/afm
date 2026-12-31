import { useEffect, useState } from 'react'
import { listAssistantProfiles } from '../../api/run-client'

// max_depth changes only on restart, so a slow poll.
const POLL_INTERVAL_MS = 15000

// Separate from useAssistantProfiles to keep its contract; both poll the same endpoint.
export function useAssistantMaxDepth(enabled: boolean): number | null {
  const [maxDepth, setMaxDepth] = useState<number | null>(null)

  useEffect(() => {
    if (!enabled) {
      setMaxDepth(null)
      return
    }
    let cancelled = false
    const load = (): void => {
      listAssistantProfiles()
        .then((res) => {
          if (!cancelled) setMaxDepth(res.maxDepth)
        })
        .catch(() => {
          /* Transient error: keep what we had. */
        })
    }
    load()
    const timer = setInterval(load, POLL_INTERVAL_MS)
    return () => {
      cancelled = true
      clearInterval(timer)
    }
  }, [enabled])

  return maxDepth
}

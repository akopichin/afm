import { useEffect, useState } from 'react'
import { listAssistantProfiles } from '../../api/run-client'
import type { AssistantProfile } from '../../types/assistant-profile'

// Profiles change only on restart, so a slow poll is enough.
const POLL_INTERVAL_MS = 15000

const NO_PROFILES: AssistantProfile[] = []

// enabled=false: empty, no calls. With stageId executor and availability are per stage, and one stage's list is
// never returned for another.
export function useAssistantProfiles(enabled: boolean, stageId?: string): AssistantProfile[] {
  const [loaded, setLoaded] = useState<{ stageId: string | undefined; profiles: AssistantProfile[] }>({ stageId, profiles: NO_PROFILES })

  useEffect(() => {
    if (!enabled) {
      setLoaded({ stageId, profiles: NO_PROFILES })
      return
    }
    let cancelled = false
    const load = (): void => {
      listAssistantProfiles(stageId)
        .then((res) => {
          if (!cancelled) setLoaded({ stageId, profiles: res.profiles })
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
  }, [enabled, stageId])

  return enabled && loaded.stageId === stageId ? loaded.profiles : NO_PROFILES
}

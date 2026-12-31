import { useMemo, type ReactElement } from 'react'
import type { AfmEvent } from '../../types'
import { FeedWorkspace } from '../feed-workspace'
import { isRunAgentBudgetNotice } from '../../types/budget'

export type ActivityPanelProps = {
  // App's run-wide useEventFeed, filtered down to mesh_* and run agents' budget notices.
  events: AfmEvent[]
  arrivals?: number
}

// Read-only log via FeedWorkspace bubbles: without noteTarget no composer mounts.
export function ActivityPanel({ events, arrivals }: ActivityPanelProps): ReactElement {
  const meshEvents = useMemo(() => events.filter((e) => e.type.startsWith('mesh_') || isRunAgentBudgetNotice(e)), [events])
  return (
    <FeedWorkspace
      events={meshEvents}
      arrivals={arrivals}
      stageId={null}
      emptyHint="No mesh activity yet"
    />
  )
}

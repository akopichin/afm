import type { MeshThread, MeshThreadSummaries } from '../api/mesh-client'

// Ties keep API order. Timestamps are display-only: clocks can go backward, journal seq cannot.
export function orderInboxThreads(threads: MeshThread[], summaries: MeshThreadSummaries): MeshThread[] {
  const openOrder = new Map(threads.map((thread, index) => [thread.id, index]))
  return [...threads].sort((a, b) => {
    const aSeq = summaries[a.id]?.last_message?.seq ?? 0
    const bSeq = summaries[b.id]?.last_message?.seq ?? 0
    return bSeq - aSeq || (openOrder.get(a.id) ?? 0) - (openOrder.get(b.id) ?? 0) || a.id.localeCompare(b.id)
  })
}

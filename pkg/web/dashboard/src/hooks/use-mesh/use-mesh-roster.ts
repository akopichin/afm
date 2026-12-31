import { useEffect, useState } from 'react'
import { MeshApiError, listMeshParticipants, listMeshThreads, type MeshParticipant, type MeshThread, type MeshThreadSummaries } from '../../api/mesh-client'
import { startSerialPoll } from '../../lib/serial-poll'

// Its own request, not bolted onto /api/status.
const POLL_INTERVAL_MS = 3000

export type MeshRoster = {
  // A run switch cannot reuse an old run's summaries.
  runId?: string
  // No status field advertises the mesh: the first participants fetch is the probe, a 404 means off for good.
  enabled: boolean
  // false: still finding out; true with enabled=false: off.
  probed: boolean
  participants: MeshParticipant[]
  threads: MeshThread[]
  // Optional for older callers; this hook always supplies a map.
  summaries?: MeshThreadSummaries
}

const EMPTY: MeshRoster = { enabled: false, probed: false, participants: [], threads: [], summaries: {} }

// A transient error on a later poll keeps the last roster.
export function useMeshRoster(runId = ''): MeshRoster {
  const [state, setState] = useState<MeshRoster>(EMPTY)

  useEffect(() => {
    let first = true
    // Serial: an older roster never replaces a newer one.
    const poll = startSerialPoll(
      (isStopped) =>
        Promise.all([listMeshParticipants(), listMeshThreads()]).then(
          ([p, t]) => {
            first = false
            if (!isStopped()) setState({ runId, enabled: true, probed: true, participants: p.participants, threads: t.threads, summaries: t.summaries })
          },
          (err: unknown) => {
            const wasFirst = first
            first = false
            if (isStopped() || !wasFirst) return // later-poll error: keep the roster
            // The capability does not flip on mid-run.
            if (err instanceof MeshApiError && err.status === 404) poll.stop()
            setState({ ...EMPTY_PROBED, runId })
          },
        ),
      POLL_INTERVAL_MS,
    )
    return poll.stop
  }, [runId])

  return state.runId === runId ? state : { ...EMPTY, runId }
}

const EMPTY_PROBED: MeshRoster = { enabled: false, probed: true, participants: [], threads: [], summaries: {} }

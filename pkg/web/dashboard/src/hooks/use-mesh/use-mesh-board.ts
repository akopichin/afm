import { useCallback, useEffect, useRef, useState } from 'react'
import { getMeshBoard, type MeshBoardSnapshot } from '../../api/mesh-client'
import { startSerialPoll, type SerialPoll } from '../../lib/serial-poll'

const POLL_INTERVAL_MS = 5000

// loading: no fetch yet (not "zero tasks"); error: first fetch failed; stale: entries are the last good snapshot.
export type MeshBoardStatus = 'loading' | 'ready' | 'error' | 'stale'

export type MeshBoard = MeshBoardSnapshot & {
  status: MeshBoardStatus
  // Without waiting for the next poll.
  reload: () => Promise<void>
}

// runId keeps one run's board out of another's.
type BoardSnapshot = MeshBoardSnapshot & { runId: string; loaded: boolean; failed: boolean }

function initialSnapshot(runId: string): BoardSnapshot {
  return { runId, entries: [], tasks: [], typedTasks: false, loaded: false, failed: false }
}

function statusOf({ loaded, failed }: BoardSnapshot): MeshBoardStatus {
  if (!failed) return loaded ? 'ready' : 'loading'
  return loaded ? 'stale' : 'error'
}

// One poll owned by App, only while the mesh is enabled. A new runId starts from "loading", old answers dropped.
export function useMeshBoard(enabled = true, runId = ''): MeshBoard {
  const [stored, setSnapshot] = useState<BoardSnapshot>(() => initialSnapshot(runId))
  const snapshot = stored.runId === runId ? stored : initialSnapshot(runId)

  const pollRef = useRef<SerialPoll | null>(null)

  useEffect(() => {
    if (!enabled) return
    // reload() and the interval share a queue, so an older read never lands last.
    const poll = startSerialPoll(
      (isStopped) =>
        getMeshBoard().then(
          (res) => {
            if (!isStopped()) setSnapshot({ ...res, runId, loaded: true, failed: false })
          },
          () => {
            // Keep the last snapshot, only flag it stale.
            if (!isStopped()) setSnapshot((prev) => ({ ...(prev.runId === runId ? prev : initialSnapshot(runId)), failed: true }))
          },
        ),
      POLL_INTERVAL_MS,
    )
    pollRef.current = poll
    return () => {
      poll.stop()
      pollRef.current = null
    }
  }, [enabled, runId])

  const reload = useCallback(() => pollRef.current?.now() ?? Promise.resolve(), [])

  return { entries: snapshot.entries, tasks: snapshot.tasks, typedTasks: snapshot.typedTasks, status: statusOf(snapshot), reload }
}

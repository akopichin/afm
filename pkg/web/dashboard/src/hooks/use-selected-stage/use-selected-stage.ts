import { useEffect, useRef, useState, type Dispatch, type SetStateAction } from 'react'
import { ACTIVE_STAGE_STATUSES, type Stage } from '../../types'

// A union, not `${stageId}:${taskId}`: an id containing ':' would misparse.
export type Selection =
  | { kind: 'stage'; stageId: string }
  | { kind: 'assistant'; stageId: string; taskId: string }

// Follow a live stage through completion; one selected after it finished stays. A task selection never moves,
// but bookkeeping goes on, and a "done" suppressed by it is consumed, unlike "no next stage yet".
export function useSelectedStage(
  stages: Stage[],
  attentionStageId: string | null,
): [Selection | null, Dispatch<SetStateAction<Selection | null>>] {
  const [selection, setSelection] = useState<Selection | null>(null)
  const watchingId = useRef<string | null>(null)
  const wasLive = useRef(false)

  // Attention is always about a whole stage.
  useEffect(() => {
    if (attentionStageId !== null) setSelection({ kind: 'stage', stageId: attentionStageId })
  }, [attentionStageId])

  useEffect(() => {
    // Attention wins: this effect still sees the stale null selection and would clobber its target.
    if (attentionStageId !== null) return
    if (stages.length === 0) return

    const isAssistantSelection = selection !== null && selection.kind === 'assistant'
    const current = stages.find((stage) => stage.id === selection?.stageId) ?? null

    if (current === null) {
      // Never auto-pick another stage away from a task.
      if (isAssistantSelection) return
      const active = stages.find((stage) => ACTIVE_STAGE_STATUSES.has(stage.status))
      const failed = stages.find((stage) => stage.status === 'failed')
      const next = active ?? failed ?? null

      if (next !== null) {
        setSelection({ kind: 'stage', stageId: next.id })
      }

      return
    }

    if (watchingId.current !== current.id) {
      // A fresh visit starts from scratch: nothing to advance from.
      watchingId.current = current.id
      wasLive.current = current.status !== 'done'
      return
    }

    if (current.status !== 'done') {
      wasLive.current = true
      return
    }

    if (isAssistantSelection) {
      // Consume it, or it fires later and overrides a manual click back onto this stage.
      wasLive.current = false
      return
    }

    if (!wasLive.current) return

    const fromIndex = stages.findIndex((stage) => stage.id === current.id)
    const nextActive = stages.slice(fromIndex + 1).find((stage) => ACTIVE_STAGE_STATUSES.has(stage.status)) ?? null

    if (nextActive !== null) {
      setSelection({ kind: 'stage', stageId: nextActive.id })
    }
    // wasLive stays armed when there is no next stage yet: retry on later polls.
  }, [stages, selection, attentionStageId])

  return [selection, setSelection]
}

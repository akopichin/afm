import { useState } from 'react'

// Растёт, когда непустой run_id сменяется другим (авто-повтор); '' -> A это загрузка страницы.
// Во время рендера, чтобы не показать кадр прошлого рана.
export function useRunEpoch(runId: string): number {
  const [state, setState] = useState({ runId, epoch: 0 })
  if (runId !== '' && runId !== state.runId) {
    const changed = state.runId !== ''
    setState({ runId, epoch: changed ? state.epoch + 1 : state.epoch })
  }
  return state.epoch
}

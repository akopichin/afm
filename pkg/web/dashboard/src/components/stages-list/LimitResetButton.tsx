import type { ReactElement } from 'react'
import { resetUsageLimit } from '../../api/run-client'
import { useStageAction } from '../../hooks/use-stage-retry'
import type { Stage } from '../../types'

// У паузы от человека нет pauseReason: сброс лимита её не трогает.
function limitProvider(stage: Stage): string | undefined {
  const paused = stage.status === 'paused' && stage.pausedFrom === 'awaiting_quota' && stage.quota?.pauseReason !== ''
  return stage.status === 'awaiting_quota' || paused ? stage.quota?.provider : undefined
}

export function LimitResetButton({ stage, disabled = false }: { stage: Stage; disabled?: boolean }): ReactElement | null {
  const action = useStageAction(stage)
  const provider = limitProvider(stage)
  if (provider === undefined) return null
  return (
    <button
      type="button"
      className="stage-button"
      title={`Continue everything that waits for the ${provider} usage limit`}
      disabled={disabled || action.locked}
      onClick={() => void action.send(() => resetUsageLimit(provider))}
    >
      Limit reset, continue
    </button>
  )
}

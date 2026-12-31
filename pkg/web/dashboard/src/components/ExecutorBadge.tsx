import type { CSSProperties, ReactElement } from 'react'
import { executorLabel, executorTooltip, useUnknownCommandName } from '../lib/executor-label'

type ExecutorBadgeProps = {
  command: string
  commandName?: string
  className?: string
  style?: CSSProperties
}

// Rendered as text only; the tooltip keeps the full name and raw command.
export function ExecutorBadge({ command, commandName, className = 'executor-badge', style }: ExecutorBadgeProps): ReactElement | null {
  const executor = executorLabel(command, commandName, useUnknownCommandName())
  if (executor.label === '') return null
  return <span className={className} style={style} title={executorTooltip(executor)}>{executor.label}</span>
}

import { executorLabel, type ExecutorLabel } from './executor-label'

export type VerifyStepInfo = {
  step: number
  command: string
  kind?: string
  name?: string
  commandName?: string
}

export type VerifyStepPresentation = {
  // The check's name, else the shell command or AI executor (legacy).
  subject: string
  named: boolean
  // None for a shell step.
  executor: ExecutorLabel | null
}

// The one place that names a Verify step.
export function presentVerifyStep(info: VerifyStepInfo, unknownPrefix?: string): VerifyStepPresentation {
  const executor = info.kind === 'shell' ? null : executorLabel(info.command, info.commandName, unknownPrefix)
  const name = info.name ?? ''
  return {
    subject: name !== '' ? name : (executor?.label ?? info.command),
    named: name !== '',
    executor,
  }
}

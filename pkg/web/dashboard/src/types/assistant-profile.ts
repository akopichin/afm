import { executorLabel, executorTooltip } from '../lib/executor-label'

// GET /api/assistant-profiles. Профиль это роль, а не запущенный экземпляр; работающую задачу адресуют по task_id.

export type AssistantProfileWire = {
  id: string
  title: string
  command: string
  command_name?: string
  command_source?: string
  runtime_context?: string
  available: boolean
  unavailable_reason?: string
}

export type AssistantProfile = {
  id: string
  title: string
  command: string
  // Absent on an older server.
  commandName?: string
  // "profile", "stage" or "client" (the run's default executor).
  commandSource?: string
  runtimeContext?: string
  available: boolean
  unavailableReason: string
}

// A role-only profile has title "": the id stands in.
export function toAssistantProfile(raw: AssistantProfileWire): AssistantProfile {
  return {
    id: raw.id,
    title: raw.title !== '' ? raw.title : raw.id,
    command: raw.command,
    commandName: raw.command_name,
    commandSource: raw.command_source ?? '',
    runtimeContext: raw.runtime_context ?? '',
    available: raw.available,
    unavailableReason: raw.unavailable_reason ?? '',
  }
}

const COMMAND_SOURCE_LABELS: Record<string, string> = {
  profile: 'profile',
  stage: 'stage',
  client: 'run default',
}

// Which executor, decided where.
export function describeExecutor(profile: AssistantProfile, unknownPrefix?: string): string {
  const raw = profile.commandSource ?? ''
  const source = COMMAND_SOURCE_LABELS[raw] ?? raw
  const { label } = executorLabel(profile.command, profile.commandName, unknownPrefix)
  return source === '' ? label : `${label} (${source})`
}

export function executorTitle(profile: AssistantProfile, unknownPrefix?: string): string {
  return executorTooltip(executorLabel(profile.command, profile.commandName, unknownPrefix))
}

// So an empty role list explains itself.
export function describeUnavailable(profiles: AssistantProfile[]): string {
  return profiles
    .filter((p) => !p.available)
    .map((p) => (p.unavailableReason === '' ? p.title : `${p.title}: ${p.unavailableReason}`))
    .join('; ')
}

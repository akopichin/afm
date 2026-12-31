import { createContext, useContext } from 'react'

// Names come from the server's `command_name`; commands without one are only numbered.

export type ExecutorLabel = { label: string; raw: string }

const DEFAULT_UNKNOWN_PREFIX = 'Unknown'

// From /api/status (`unknown_command_name`).
export const UnknownCommandNameContext = createContext(DEFAULT_UNKNOWN_PREFIX)

export function useUnknownCommandName(): string {
  return useContext(UnknownCommandNameContext)
}

// Stable per raw command, so one command never gets two labels.
const unknownNumbers = new Map<string, number>()

export function resetUnknownCommandLabels(): void {
  unknownNumbers.clear()
}

// The only place a command becomes text. No command_name (older server): `<prefix>-N`, raw stays in the tooltip.
export function executorLabel(command: string, commandName: string | undefined, unknownPrefix = DEFAULT_UNKNOWN_PREFIX): ExecutorLabel {
  if (commandName !== undefined && commandName !== '') return { label: commandName, raw: command }
  if (command === '') return { label: '', raw: '' }
  let number = unknownNumbers.get(command)
  if (number === undefined) {
    number = unknownNumbers.size + 1
    unknownNumbers.set(command, number)
  }
  return { label: `${unknownPrefix}-${number}`, raw: command }
}

// A skin hides raw commands with `--afm-raw-command-tooltip: none`: CSS cannot hide a native `title`.
export function rawCommandTooltipsEnabled(): boolean {
  return getComputedStyle(document.documentElement).getPropertyValue('--afm-raw-command-tooltip').trim() !== 'none'
}

export function executorTooltip({ label, raw }: ExecutorLabel): string {
  return raw !== '' && rawCommandTooltipsEnabled() ? `${label}\nCommand: ${raw}` : label
}

export function stepTooltip(step: number, raw: string): string {
  return raw !== '' && rawCommandTooltipsEnabled() ? `step ${step} · ${raw}` : `step ${step}`
}

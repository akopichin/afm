import type { AttachHelperRequest } from '../api/run-client'

type HelperTrigger = AttachHelperRequest['trigger']

// Порядок опций диалога Attach.
export const HELPER_TRIGGERS: readonly HelperTrigger[] = ['one_shot', 'on_completion', 'checkpoints', 'on_message', 'pre_completion']

export const HELPER_TRIGGER_LABELS: Record<HelperTrigger, string> = {
  one_shot: 'One shot',
  on_completion: 'On stage completion',
  checkpoints: 'At checkpoints',
  on_message: 'On message',
  pre_completion: 'Pre-completion review',
}

// Неизвестный trigger остаётся текстом сервера.
export function helperTriggerLabel(trigger: string, loopEvery?: string): string {
  const label = Object.hasOwn(HELPER_TRIGGER_LABELS, trigger) ? HELPER_TRIGGER_LABELS[trigger as HelperTrigger] : trigger
  return loopEvery !== undefined && loopEvery !== '' ? `${label} · every ${loopEvery}` : label
}

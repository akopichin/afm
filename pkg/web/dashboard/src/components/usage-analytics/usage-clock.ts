import { useState } from 'react'
import { useStageClock } from '../../hooks/use-stage-clock'

// Миллисекунды после as_of; тикают при свежем /api/status и running-работе.
export function useSinceAsOf(asOf: string | undefined, active: boolean): number {
  const nowMs = useStageClock(active)
  const anchor = asOf === undefined ? Number.NaN : Date.parse(asOf)
  const ticking = active && Number.isFinite(anchor) ? Math.max(0, nowMs - anchor) : null
  // Без свежего статуса замирает, а не откатывается к as_of; прибавка помнится только для своего as_of.
  const [frozen, setFrozen] = useState({ asOf, sinceMs: 0 })
  if (ticking !== null && (frozen.asOf !== asOf || frozen.sinceMs !== ticking)) setFrozen({ asOf, sinceMs: ticking })
  return ticking ?? (frozen.asOf === asOf ? frozen.sinceMs : 0)
}

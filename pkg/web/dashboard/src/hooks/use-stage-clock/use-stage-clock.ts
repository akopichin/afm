import { useEffect, useState } from 'react'

const TICK_INTERVAL_MS = 1000

// active=false: таймера нет, значение застывает; при возврате обновляется сразу.
export function useStageClock(active: boolean): number {
  const [nowMs, setNowMs] = useState(() => Date.now())

  useEffect(() => {
    if (!active) return
    setNowMs(Date.now())
    const timer = setInterval(() => setNowMs(Date.now()), TICK_INTERVAL_MS)
    return () => clearInterval(timer)
  }, [active])

  return nowMs
}

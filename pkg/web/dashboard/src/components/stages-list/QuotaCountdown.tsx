import { useEffect, useState, type ReactElement } from 'react'
import { formatHostTime, useMessageTimeZone, type MessageTimeZone } from '../../lib/message-time-zone'
import { quotaTitle, type StageQuota } from '../../types'

const TICK_INTERVAL_MS = 1000

type QuotaCountdownProps = {
  quota: StageQuota
  // Пока /api/status устарел, счётчик замирает, а не идёт по часам браузера.
  live?: boolean
  compact?: boolean
}

// Цель until, а не resetAt: по сбросу у провайдера афм не просыпается. null: сам не продолжит.
function quotaTargetTime(quota: StageQuota): Date | null {
  if (quota.pauseReason !== '') return null
  const date = new Date(quota.until)
  return quota.until !== '' && Number.isFinite(date.getTime()) ? date : null
}

// pause_reason сервера; пустой: ручная пауза во время ожидания. Время в зоне хоста.
export function quotaPausedReasonText(quota: StageQuota | undefined, zone: MessageTimeZone, subject: 'stage' | 'task'): string {
  const limit = quota === undefined ? 'usage limit' : `${quota.provider} usage limit`
  switch (quota?.pauseReason) {
    case 'exceeds_max_wait': {
      const resetAt = new Date(quota.resetAt)
      const when = quota.resetAt !== '' && Number.isFinite(resetAt.getTime()) ? ` at ${formatHostTime(resetAt, zone).short}` : ''
      return `The ${limit} resets${when} — later than the maximum wait, so the ${subject} was paused.`
    }
    case 'no_reset':
      return `The ${quota.provider} quota is exhausted and the provider gave no reset time, so the ${subject} was paused.`
    case 'max_waits':
      return `The ${limit} was hit several times in a row without progress, so the ${subject} was paused.`
    default:
      return `This ${subject} was manually paused while waiting for the ${limit} to reset.`
  }
}

function secondsLeft(target: Date): number {
  return Math.max(0, Math.ceil((target.getTime() - Date.now()) / 1000))
}

// Новый until пересчитывает значение даже при замороженном счётчике.
function useSecondsLeft(target: Date | null, live: boolean): number | null {
  const targetMs = target?.getTime() ?? null
  const [seconds, setSeconds] = useState<number | null>(() => (target === null ? null : secondsLeft(target)))

  useEffect(() => {
    setSeconds(targetMs === null ? null : secondsLeft(new Date(targetMs)))
  }, [targetMs])

  useEffect(() => {
    if (!live || targetMs === null) return
    const deadline = new Date(targetMs)
    const tick = (): number => {
      const left = secondsLeft(deadline)
      setSeconds(left)
      return left
    }
    if (tick() === 0) return
    const timer = setInterval(() => {
      if (tick() === 0) clearInterval(timer)
    }, TICK_INTERVAL_MS)
    return () => clearInterval(timer)
  }, [targetMs, live])

  return seconds
}

function formatCountdown(totalSeconds: number): string {
  const hours = Math.floor(totalSeconds / 3600)
  const minutes = Math.floor((totalSeconds % 3600) / 60)
  const seconds = totalSeconds % 60
  if (hours > 0) return `${hours}h ${String(minutes).padStart(2, '0')}m`
  if (minutes > 0) return `${minutes}m ${String(seconds).padStart(2, '0')}s`
  return `${seconds}s`
}

// При pauseReason вместо отсчёта причина: нужен Continue. Отсчёт aria-hidden, чтобы не читался каждую секунду.
export function QuotaCountdown({ quota, live = true, compact = false }: QuotaCountdownProps): ReactElement {
  const zone = useMessageTimeZone()
  const target = quotaTargetTime(quota)
  const seconds = useSecondsLeft(target, live)

  const title = quotaTitle(quota)
  const detail = [quota.provider, quota.window].filter((part) => part !== '')
  // У probe это время следующей проверки, а не обещание продолжить.
  const lead = quota.source === 'probe' ? 'Next check' : 'Resumes'
  const absolute = target === null ? null : formatHostTime(target, zone).short

  const countdown = seconds === null ? null : (
    <span className="quota-countdown" aria-hidden="true">{seconds === 0 ? 'Resuming…' : formatCountdown(seconds)}</span>
  )

  if (compact) {
    const staticText = absolute === null
      ? `${title} (${detail.join(', ')})`
      : `${title} (${detail.join(', ')}): ${lead.toLowerCase()} at ${absolute}`
    return (
      <span className="quota-badge" title={staticText}>
        <span aria-hidden="true">⏳</span>
        {countdown}
        {target === null
          ? <span className="quota-sr">{staticText}</span>
          : <time className="quota-sr" dateTime={target.toISOString()}>{staticText}</time>}
      </span>
    )
  }

  return (
    <div className="quota-wait" data-source={quota.source}>
      <div className="quota-wait-head">
        <span className="quota-title">{title}</span>
        <span className="quota-detail">{detail.join(' · ')}</span>
      </div>
      {quota.pauseReason !== '' && <div className="quota-wait-time">{quotaPausedReasonText(quota, zone, 'task')}</div>}
      {target !== null && absolute !== null && (
        <div className="quota-wait-time">
          <time dateTime={target.toISOString()}>{lead} at {absolute}</time>
          {countdown}
        </div>
      )}
    </div>
  )
}

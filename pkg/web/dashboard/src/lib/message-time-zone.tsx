import { createContext, useContext, type ReactElement, type ReactNode } from 'react'

// Зона хоста afm из /api/status; браузерная только fallback для старого бэкенда.
export type MessageTimeZone = {
  // '': зону не определили, считаем по offset.
  timeZone: string
  // Минуты восточнее UTC, без исторического DST.
  utcOffsetMinutes: number
}

// Дефолт вне провайдера и fallback.
function browserLocalZone(): MessageTimeZone {
  return {
    timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    utcOffsetMinutes: -new Date().getTimezoneOffset(),
  }
}

export type HostTimeText = {
  clock: string
  short: string
  full: string
}

function formatInZone(date: Date, timeZone: string): HostTimeText {
  const clockOptions = { timeZone, hourCycle: 'h23', hour: '2-digit', minute: '2-digit' } as const
  const format = (options: Intl.DateTimeFormatOptions) => new Intl.DateTimeFormat('en-US', { ...clockOptions, ...options }).format(date)
  return {
    clock: format({}),
    short: format({ month: 'short', day: 'numeric' }),
    full: format({ month: 'short', day: 'numeric', year: 'numeric', second: '2-digit' }),
  }
}

// IANA-имя источник истины для DST; offset только когда имени нет или браузер его не знает.
export function formatHostTime(date: Date, { timeZone, utcOffsetMinutes }: MessageTimeZone): HostTimeText {
  if (timeZone !== '') {
    try {
      return formatInZone(date, timeZone)
    } catch (error) {
      if (!(error instanceof RangeError)) throw error
    }
  }
  return formatInZone(new Date(date.getTime() + utcOffsetMinutes * 60_000), 'UTC')
}

const MessageTimeZoneContext = createContext<MessageTimeZone | null>(null)

export function useMessageTimeZone(): MessageTimeZone {
  return useContext(MessageTimeZoneContext) ?? browserLocalZone()
}

// Снаружи SideAgentProvider, чтобы все рендереры видели одну зону.
export function MessageTimeZoneProvider({ timeZone, utcOffsetMinutes, children }: {
  timeZone: string
  // null: старый бэкенд.
  utcOffsetMinutes: number | null
  children: ReactNode
}): ReactElement {
  // Пустое имя при валидном offset не повод брать browser-зону.
  const value = timeZone === '' && utcOffsetMinutes === null
    ? browserLocalZone()
    : { timeZone, utcOffsetMinutes: utcOffsetMinutes ?? 0 }
  return <MessageTimeZoneContext.Provider value={value}>{children}</MessageTimeZoneContext.Provider>
}

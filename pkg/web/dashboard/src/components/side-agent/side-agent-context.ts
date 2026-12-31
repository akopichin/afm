import { createContext, useContext } from 'react'

// Листовой модуль (только react): иначе FileBrowserProvider замкнул бы цикл импортов через SideAgentModal.

// Дефолт всё выключено и openWith no-op, чтобы потребители вне провайдера не падали.
export type SideAgentContextValue = {
  enabled: boolean
  isOpen: boolean
  open: () => void
  openWith: (quote: string) => void
  // Ровно этот пакет под id вызывающего; busy и API-ошибки уходят в reject.
  sendExactMessage: (clientMessageId: string, body: string) => Promise<void>
  unseenResult: boolean
  active: boolean
}

export const SideAgentContext = createContext<SideAgentContextValue>({
  enabled: false,
  isOpen: false,
  open: () => {},
  openWith: () => {},
  sendExactMessage: () => Promise.reject(new Error('Assistant unavailable')),
  unseenResult: false,
  active: false,
})

export function useSideAgentContext(): SideAgentContextValue {
  return useContext(SideAgentContext)
}

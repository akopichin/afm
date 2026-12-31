import { useEffect, useMemo, type ReactElement, type ReactNode } from 'react'
import { useSideAgent, type SideAgentDeps } from '../../hooks/use-side-agent'
import { useSideAgentShortcut } from '../../hooks/use-side-agent-shortcut'
import { useAssistantProfiles } from '../../hooks/use-assistant-profiles'
import { SideAgentModal } from './SideAgentModal'
import { SideAgentContext, useSideAgentContext, type SideAgentContextValue } from './side-agent-context'

export { useSideAgentContext, type SideAgentContextValue }

export type SideAgentProviderProps = {
  // Смена run_id инвалидирует беседу.
  runId: string
  // Выключено: провайдер инертен (ни API, ни модалки, ни хоткея).
  enabled: boolean
  // Дефолт "Context: …", замораживается в момент Send; '' значит без адресата.
  currentStageId?: string
  stages?: { id: string; title: string }[]
  // Capability collaboration, независимая от side_agent; выключено: профили не грузятся.
  mentionsEnabled?: boolean
  // Открыт другой модальный ввод: хоткей Cmd/Ctrl+` не крадём.
  blocked?: boolean
  // Для anyModalOpen в App: подавить авто-открытие attention за модалкой.
  onOpenChange?: (open: boolean) => void
  // Переход к ожиданию скрывает Side agent, сохраняя его работу.
  attentionShortcut?: { label: string; onActivate: () => void } | null
  // Тест-шов; в проде реальные fetch/EventSource.
  deps?: SideAgentDeps
  children: ReactNode
}

// Выключенная capability не меняет дерево для App.
export function SideAgentProvider({ runId, enabled, blocked = false, onOpenChange, attentionShortcut = null, currentStageId = '', stages = [], mentionsEnabled = false, deps, children }: SideAgentProviderProps): ReactElement {
  const api = useSideAgent(runId, enabled, deps, currentStageId)
  const assistantProfiles = useAssistantProfiles(enabled && mentionsEnabled)
  const { isOpen, open, close } = api

  useSideAgentShortcut({
    isOpen: enabled && isOpen,
    onToggle: () => (isOpen ? close() : open()),
    onClose: close,
    blocked,
  })

  useEffect(() => {
    onOpenChange?.(enabled && isOpen)
  }, [enabled, isOpen, onOpenChange])

  const value = useMemo<SideAgentContextValue>(
    () => ({
      enabled,
      isOpen,
      open,
      openWith: api.openWith,
      sendExactMessage: api.sendExact,
      unseenResult: api.unseenResult,
      active: api.requestState === 'running',
    }),
    [enabled, isOpen, open, api.openWith, api.sendExact, api.unseenResult, api.requestState],
  )

  return (
    <SideAgentContext.Provider value={value}>
      {children}
      {enabled && <SideAgentModal api={api} attentionShortcut={attentionShortcut} stages={stages} assistantProfiles={assistantProfiles} />}
    </SideAgentContext.Provider>
  )
}

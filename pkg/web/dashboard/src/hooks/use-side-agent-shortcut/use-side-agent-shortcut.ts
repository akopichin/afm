import { useEffect, useRef } from 'react'

export type SideAgentShortcutOptions = {
  isOpen: boolean
  onToggle: () => void
  onClose: () => void
  blocked?: boolean
}

export function useSideAgentShortcut({ isOpen, onToggle, onClose, blocked = false }: SideAgentShortcutOptions): void {
  // Через ref, чтобы слушатель ставился один раз.
  const isOpenRef = useRef(isOpen)
  isOpenRef.current = isOpen
  const blockedRef = useRef(blocked)
  blockedRef.current = blocked
  const onToggleRef = useRef(onToggle)
  onToggleRef.current = onToggle
  const onCloseRef = useRef(onClose)
  onCloseRef.current = onClose

  useEffect(() => {
    function onKeyDown(e: KeyboardEvent): void {
      // IME composition (229 это legacy) не хоткей.
      if (e.isComposing || e.keyCode === 229) return

      if (e.key === 'Escape') {
        if (!isOpenRef.current) return
        e.preventDefault()
        e.stopPropagation()
        onCloseRef.current()
        return
      }

      if (e.code !== 'Backquote' || e.altKey || e.repeat) return
      if (!e.metaKey && !e.ctrlKey) return

      // Поверх другого оверлея не открываем, но закрыть можно.
      if (!isOpenRef.current && blockedRef.current) return
      e.preventDefault()
      onToggleRef.current()
    }

    document.addEventListener('keydown', onKeyDown)
    return () => document.removeEventListener('keydown', onKeyDown)
  }, [])
}

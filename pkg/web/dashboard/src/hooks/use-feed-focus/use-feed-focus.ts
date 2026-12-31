import { useCallback, useEffect, useRef, useState } from 'react'
import { isEditableElement } from '../use-is-editing/use-is-editing'

export type FeedFocusOptions = {
  // Gates only entering.
  available: boolean
  // An overlay is open above the Feed.
  blocked: boolean
}

export type FeedFocus = {
  active: boolean
  toggle: () => void
}

const TOGGLE_SELECTOR = '.feed-focus-toggle'
const VIEW_SELECTOR = '.workspace-primary'

// There F is typed text or the control's own action.
function isFieldTarget(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) return false
  return isEditableElement(target) || target.closest('input, textarea, select, [role="textbox"]') !== null
}

// Physical F, so any layout works; modified and auto-repeated presses don't count.
function isFocusKey(e: KeyboardEvent): boolean {
  return e.code === 'KeyF' && !e.shiftKey && !e.ctrlKey && !e.altKey && !e.metaKey && !e.repeat && !isFieldTarget(e.target)
}

// Only the user ends it, never a change of view.
export function useFeedFocus({ available, blocked }: FeedFocusOptions): FeedFocus {
  const [active, setActive] = useState(false)

  // Read at key time, so the listener is added once.
  const current = useRef({ active, available, blocked })
  current.current = { active, available, blocked }

  // The Feed list keeps the reader's place itself.
  const change = useCallback((next: boolean) => setActive(next), [])

  useEffect(() => {
    // Bubbling on window: menus, modals and drawers handle the key first.
    function onKeyDown(e: KeyboardEvent): void {
      const { active, available, blocked } = current.current
      if (e.defaultPrevented || e.isComposing || e.keyCode === 229) return
      if (blocked || document.querySelector('dialog[open]') !== null) return
      // Leaving works on any view, so the user is never stuck.
      const exits = active && e.key === 'Escape'
      const toggles = isFocusKey(e) && (active || available)
      if (!exits && !toggles) return
      e.preventDefault()
      change(!active)
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [change])

  // Focus in a hidden area would be lost: hand it to the button.
  useEffect(() => {
    if (!active) return
    const focused = document.activeElement
    if (focused !== null && focused.closest(`${VIEW_SELECTOR}, ${TOGGLE_SELECTOR}`) !== null) return
    document.querySelector<HTMLElement>(TOGGLE_SELECTOR)?.focus()
  }, [active])

  const toggle = useCallback(() => change(!current.current.active), [change])
  return { active, toggle }
}

import { useEffect, useState } from 'react'

const CLICK_CONTROL_INPUT_TYPES = new Set(['checkbox', 'radio', 'button', 'submit', 'reset', 'image'])

// jsdom не реализует isContentEditable, поэтому fallback на атрибут.
function isContentEditableElement(el: Element): boolean {
  return (
    (el as HTMLElement).isContentEditable === true ||
    el.getAttribute?.('contenteditable') === '' ||
    el.getAttribute?.('contenteditable') === 'true'
  )
}

export function isEditableElement(el: Element | null): boolean {
  if (el === null) return false
  const tag = el.tagName
  if (tag === 'TEXTAREA') return true
  if (tag === 'INPUT') {
    const type = (el as HTMLInputElement).type?.toLowerCase() ?? ''
    return !CLICK_CONTROL_INPUT_TYPES.has(type)
  }
  return isContentEditableElement(el)
}

// Чтобы авто-открытие attention не выдёргивало из набора текста.
function isEditableFocused(): boolean {
  return isEditableElement(document.activeElement)
}

export function useIsEditing(): boolean {
  // Lazy-init: remount при уже сфокусированном поле открыл бы окно ложного auto-open.
  const [editing, setEditing] = useState(() => isEditableFocused())

  useEffect(() => {
    const update = (): void => setEditing(isEditableFocused())
    document.addEventListener('focusin', update)
    document.addEventListener('focusout', update)
    return () => {
      document.removeEventListener('focusin', update)
      document.removeEventListener('focusout', update)
    }
  }, [])

  // Удалённый из DOM composer может не дать focusout, и editing застрял бы в true.
  useEffect(() => {
    setEditing(isEditableFocused())
  })

  return editing
}

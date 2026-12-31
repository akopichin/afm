
import { createContext, useContext, useEffect, useLayoutEffect, useRef, type RefObject } from 'react'

export const FOCUSABLE_SELECTOR =
  'button:not([disabled]), [href], input:not([disabled]), select, textarea, [tabindex]:not([tabindex="-1"])'

// Только реально видимые: на скрытом .focus() no-op; tabindex=-1 не граница цикла Tab.
export function visibleFocusables(root: HTMLElement): HTMLElement[] {
  const all = Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR))
  return all.filter((el) => el.getAttribute('tabindex') !== '-1').filter((el) => (typeof el.checkVisibility === 'function' ? el.checkVisibility() : true))
}

// Фокус на самом root или нефокусируемом уходит на край, пустой root фокус не отпускает.
export function trapTab(e: Pick<KeyboardEvent, 'key' | 'shiftKey' | 'preventDefault'>, root: HTMLElement): void {
  if (e.key !== 'Tab') return
  const items = visibleFocusables(root)
  const first = items[0]
  const last = items[items.length - 1]
  if (first === undefined || last === undefined) {
    e.preventDefault()
    return
  }
  const active = document.activeElement
  if (active instanceof HTMLElement && root.contains(active) && !items.includes(active)) {
    e.preventDefault()
    ;(e.shiftKey ? last : first).focus()
  } else if (e.shiftKey && active === first) {
    e.preventDefault()
    last.focus()
  } else if (!e.shiftKey && active === last) {
    e.preventDefault()
    first.focus()
  }
}

// App добавляет открытые диалоги в anyModalOpen. Сообщаем из layout-эффекта: он раньше синка attention того же commit.
export const DialogOpenContext = createContext<(open: boolean) => void>(() => {})

// Когда ни открывшего элемента, ни карточки уже нет.
export function workspaceFallback(): HTMLElement | null {
  return document.querySelector<HTMLElement>('.workspace-tabs [aria-selected="true"]') ?? document.querySelector<HTMLElement>('#main')
}

let stopKeeping: (() => void) | null = null

// Фокус не должен уйти в body, когда его цель исчезает; до осознанного перехода, новый вызов заменяет прежний.
function keepFocus(first: HTMLElement, resolve: () => HTMLElement | null): void {
  stopKeeping?.()
  let current = first
  const observer = new MutationObserver(check)
  function stop(): void {
    observer.disconnect()
    document.removeEventListener('focusin', onFocusIn)
    if (stopKeeping === stop) stopKeeping = null
  }
  function onFocusIn(e: FocusEvent): void {
    if (e.target !== current) stop()
  }
  function check(): void {
    const focused = document.activeElement
    if (focused !== null && focused !== document.body && focused !== current) return stop()
    if (current.isConnected) return
    const next = resolve()
    if (next === null) return stop()
    current = next
    next.focus()
  }
  document.addEventListener('focusin', onFocusIn)
  observer.observe(document.body, { childList: true, subtree: true })
  stopKeeping = stop
}

// returnFocus ищет цель в момент закрытия. active=false (вид скрыт): диалог жив, но не держит фокус и клавиши.
export function useModalDialog(
  modalRef: RefObject<HTMLElement | null>,
  onClose: () => void,
  returnFocus?: () => HTMLElement | null | undefined,
  active = true,
): void {
  const reportOpen = useContext(DialogOpenContext)
  const onCloseRef = useRef(onClose)
  const returnFocusRef = useRef(returnFocus)
  useEffect(() => {
    onCloseRef.current = onClose
    returnFocusRef.current = returnFocus
  })

  const activeRef = useRef(active)
  activeRef.current = active
  const openerRef = useRef<Element | null>(null)

  useLayoutEffect(() => {
    if (!active) return
    if (openerRef.current === null) openerRef.current = document.activeElement
    const modal = modalRef.current
    if (modal !== null) visibleFocusables(modal)[0]?.focus()
    reportOpen(true)

    function onKeyDown(e: KeyboardEvent): void {
      if (e.key === 'Escape') {
        e.preventDefault()
        onCloseRef.current()
        return
      }
      const root = modalRef.current
      if (e.key !== 'Tab' || root === null) return
      const items = visibleFocusables(root)
      const first = items[0]
      const last = items[items.length - 1]
      if (first === undefined || last === undefined) return
      const active = document.activeElement
      // A non-tabbable element inside the modal is not in `items`: without this Tab would escape the trap.
      if (active instanceof HTMLElement && root.contains(active) && !items.includes(active)) {
        e.preventDefault()
        ;(e.shiftKey ? last : first).focus()
        return
      }
      if (e.shiftKey && active === first) {
        e.preventDefault()
        last.focus()
      } else if (!e.shiftKey && active === last) {
        e.preventDefault()
        first.focus()
      }
    }
    document.addEventListener('keydown', onKeyDown)

    return () => {
      document.removeEventListener('keydown', onKeyDown)
      reportOpen(false)
      // Скрыт, а не закрыт: фокус остаётся у показанного вида.
      if (!activeRef.current) return
      const opener = openerRef.current
      const resolve = (): HTMLElement | null => {
        const found = returnFocusRef.current?.()
        if (found?.isConnected) return found
        if (opener instanceof HTMLElement && opener.isConnected) return opener
        return workspaceFallback()
      }
      const target = resolve()
      if (target === null) return
      target.focus()
      keepFocus(target, resolve)
    }
  }, [modalRef, reportOpen, active])
}

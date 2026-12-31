import { useCallback, useLayoutEffect, useRef, useState } from 'react'

// Слой взаимодействия поверх заякоренного markdown-рендера.

export type UseLineCommentsArgs = {
  comments: Record<number, string>
  activeCommentLine: number | null
  rovingLine: number | null
  setRovingLine: (line: number) => void
  onActivate: (line: number) => void
  // Меняется вместе с html: React заменяет innerHTML, и классы надо навесить заново.
  contentSignal: unknown
  visibilitySignal: unknown
}

export type UseLineComments = {
  containerRef: (node: HTMLElement | null) => void
  focusAnchor: (line: number) => void
}

// Дальше этого порога это выделение текста, а не клик.
const DRAG_THRESHOLD_PX = 6

function nearestAnchor(target: EventTarget | null, container: HTMLElement): HTMLElement | null {
  if (!(target instanceof Element)) return null
  const el = target.closest('[data-line]')
  if (el === null || !container.contains(el)) return null
  return el as HTMLElement
}

function anchorLine(anchor: HTMLElement): number | null {
  const raw = anchor.getAttribute('data-line')
  if (raw === null) return null
  const n = Number(raw)
  return Number.isFinite(n) ? n : null
}

// Клик по ссылке, кнопке или полю это не комментирование строки.
function isInteractiveDescendant(target: EventTarget | null, anchor: HTMLElement): boolean {
  if (!(target instanceof Element)) return false
  const interactive = target.closest('a,button,input,textarea')
  return interactive !== null && anchor.contains(interactive)
}

function isHidden(el: HTMLElement): boolean {
  return el.closest('[hidden]') !== null
}

function visibleAnchors(container: HTMLElement): HTMLElement[] {
  return Array.from(container.querySelectorAll<HTMLElement>('[data-line]')).filter((a) => !isHidden(a))
}

function selectionIntersectsAnchor(anchor: HTMLElement): boolean {
  const sel = typeof window.getSelection === 'function' ? window.getSelection() : null
  if (sel === null || sel.isCollapsed || sel.rangeCount === 0) return false
  if (sel.toString() === '') return false
  const range = sel.getRangeAt(0)
  if (typeof range.intersectsNode === 'function') {
    try {
      return range.intersectsNode(anchor)
    } catch {
      // fall through к проверке через anchorNode
    }
  }
  const node = sel.anchorNode
  return node !== null && anchor.contains(node)
}

export function useLineComments(args: UseLineCommentsArgs): UseLineComments {
  const [node, setNode] = useState<HTMLElement | null>(null)

  // Чтобы не переустанавливать слушатели на каждый ре-рендер.
  const argsRef = useRef(args)
  argsRef.current = args

  const hoveredRef = useRef<HTMLElement | null>(null)
  const pointerRef = useRef({ x: 0, y: 0, dragging: false, suppressClick: false })

  const containerRef = useCallback((n: HTMLElement | null) => setNode(n), [])

  const focusAnchor = useCallback(
    (line: number) => {
      if (node === null) return
      const el = node.querySelector<HTMLElement>(`[data-line="${line}"]`)
      el?.focus()
    },
    [node],
  )

  useLayoutEffect(() => {
    if (node === null) return
    const container = node

    const clearHover = (): void => {
      if (hoveredRef.current !== null) {
        hoveredRef.current.classList.remove('is-hover')
        hoveredRef.current = null
      }
    }

    const onPointerOver = (e: Event): void => {
      const anchor = nearestAnchor((e as PointerEvent).target, container)
      if (anchor === hoveredRef.current) return
      clearHover()
      if (anchor !== null) {
        anchor.classList.add('is-hover')
        hoveredRef.current = anchor
      }
    }

    const onPointerOut = (e: Event): void => {
      const related = (e as PointerEvent).relatedTarget
      if (related instanceof Node && container.contains(related)) return // всё ещё внутри — onPointerOver ресинкнет
      clearHover()
    }

    const onPointerDown = (e: Event): void => {
      const pe = e as PointerEvent
      pointerRef.current = { x: pe.clientX, y: pe.clientY, dragging: false, suppressClick: false }
    }

    const onPointerMove = (e: Event): void => {
      const pe = e as PointerEvent
      const p = pointerRef.current
      if (Math.abs(pe.clientX - p.x) > DRAG_THRESHOLD_PX || Math.abs(pe.clientY - p.y) > DRAG_THRESHOLD_PX) {
        p.dragging = true
      }
    }

    const onPointerUp = (): void => {
      pointerRef.current.suppressClick = pointerRef.current.dragging
    }

    const onClick = (e: Event): void => {
      const target = e.target
      // Формы и индикаторы внутри контейнера: исключаем их первыми.
      if (target instanceof Element && target.closest('[data-comment-ui]') !== null) return
      const anchor = nearestAnchor(target, container)
      if (anchor === null) return
      if (isInteractiveDescendant(target, anchor)) return
      if (pointerRef.current.suppressClick) {
        pointerRef.current.suppressClick = false
        return
      }
      if (selectionIntersectsAnchor(anchor)) return
      const line = anchorLine(anchor)
      if (line === null) return
      argsRef.current.onActivate(line)
    }

    const onKeyDown = (e: Event): void => {
      const ke = e as KeyboardEvent
      const target = ke.target
      if (target instanceof Element && target.closest('[data-comment-ui]') !== null) return
      const anchor = nearestAnchor(target, container)
      if (anchor === null) return

      if (ke.key === 'Enter' || ke.key === ' ' || ke.key === 'Spacebar') {
        // Иначе Enter на вложенной ссылке открыл бы и ссылку, и форму.
        if (target !== anchor) return
        ke.preventDefault()
        const line = anchorLine(anchor)
        if (line !== null) argsRef.current.onActivate(line)
        return
      }

      if (ke.key === 'ArrowDown' || ke.key === 'ArrowUp') {
        ke.preventDefault()
        const anchors = visibleAnchors(container)
        const idx = anchors.indexOf(anchor)
        if (idx === -1) return
        const nextIdx = ke.key === 'ArrowDown' ? Math.min(idx + 1, anchors.length - 1) : Math.max(idx - 1, 0)
        const next = anchors[nextIdx]
        if (next === undefined) return
        const line = anchorLine(next)
        if (line !== null) argsRef.current.setRovingLine(line)
        next.focus()
      }
    }

    container.addEventListener('pointerover', onPointerOver)
    container.addEventListener('pointerout', onPointerOut)
    container.addEventListener('pointerdown', onPointerDown)
    container.addEventListener('pointermove', onPointerMove)
    container.addEventListener('pointerup', onPointerUp)
    container.addEventListener('click', onClick)
    container.addEventListener('keydown', onKeyDown)
    return () => {
      container.removeEventListener('pointerover', onPointerOver)
      container.removeEventListener('pointerout', onPointerOut)
      container.removeEventListener('pointerdown', onPointerDown)
      container.removeEventListener('pointermove', onPointerMove)
      container.removeEventListener('pointerup', onPointerUp)
      container.removeEventListener('click', onClick)
      container.removeEventListener('keydown', onKeyDown)
      clearHover()
    }
  }, [node])

  // is-hover не трогаем: им владеют pointer-хендлеры.
  useLayoutEffect(() => {
    if (node === null) return
    const anchors = Array.from(node.querySelectorAll<HTMLElement>('[data-line]'))
    const visible = anchors.filter((a) => !isHidden(a))

    let rovingTarget: HTMLElement | null = null
    if (args.rovingLine !== null) {
      rovingTarget = visible.find((a) => anchorLine(a) === args.rovingLine) ?? null
    }
    if (rovingTarget === null) rovingTarget = visible[0] ?? null

    for (const a of anchors) {
      const line = anchorLine(a)
      const hasComment = line !== null && args.comments[line] !== undefined
      a.classList.toggle('has-comment', hasComment)
      a.classList.toggle('is-active', line !== null && args.activeCommentLine === line)
      a.setAttribute('tabindex', a === rovingTarget ? '0' : '-1')
    }
  }, [node, args.comments, args.activeCommentLine, args.rovingLine, args.contentSignal, args.visibilitySignal])

  return { containerRef, focusAnchor }
}

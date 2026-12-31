import { useCallback, useLayoutEffect, useRef, useState } from 'react'

const STICK_THRESHOLD_PX = 40

export function isNearBottom(node: HTMLElement): boolean {
  return node.scrollHeight - node.scrollTop - node.clientHeight < STICK_THRESHOLD_PX
}

export function useStickToBottom<T extends HTMLElement>(): {
  ref: (node: T | null) => void
  stick: boolean
  jumpToBottom: () => void
  release: () => void
  recheck: () => void
} {
  const [node, setNode] = useState<T | null>(null)
  const [stick, setStick] = useState(true)
  const stickRef = useRef(true)
  stickRef.current = stick

  const jumpToBottom = useCallback(() => {
    if (node === null) return
    node.scrollTop = node.scrollHeight
    setStick(true)
  }, [node])

  // stickRef пишем сразу, чтобы наблюдатель перестал докручивать в том же кадре.
  const release = useCallback(() => {
    stickRef.current = false
    setStick(false)
  }, [])

  // Для сжатия контента без события scroll (свернули <details>).
  const recheck = useCallback(() => {
    if (node === null || node.clientHeight === 0) return
    const near = isNearBottom(node)
    stickRef.current = near
    setStick(near)
    if (near) node.scrollTop = node.scrollHeight
  }, [node])

  // Начальную позицию ставим до отрисовки кадра.
  useLayoutEffect(() => {
    if (node === null) return

    // Контент мог быть уже при монтировании, а MutationObserver реагирует только на будущий рост.
    if (stickRef.current) node.scrollTop = node.scrollHeight

    // Скрытый контейнер даёт scrollTop = 0, поэтому при показе позицию возвращаем сами.
    let lastTop = node.scrollTop
    let hidden = node.clientHeight === 0
    const onScroll = () => {
      if (node.clientHeight === 0) return
      lastTop = node.scrollTop
      setStick(isNearBottom(node))
    }
    const obs = new MutationObserver(() => {
      if (stickRef.current) node.scrollTop = node.scrollHeight
    })
    // Прижатый держим у низа при изменении размера; отпущенный возвращаем на lastTop только после скрытия.
    const resize = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(() => {
      const wasHidden = hidden
      hidden = node.clientHeight === 0
      if (hidden) return
      if (stickRef.current) node.scrollTop = node.scrollHeight
      else if (wasHidden) node.scrollTop = Math.min(lastTop, node.scrollHeight - node.clientHeight)
    })

    node.addEventListener('scroll', onScroll, { passive: true })
    obs.observe(node, { childList: true, subtree: true, characterData: true })
    resize?.observe(node)
    return () => {
      node.removeEventListener('scroll', onScroll)
      obs.disconnect()
      resize?.disconnect()
    }
  }, [node])

  return { ref: setNode, stick, jumpToBottom, release, recheck }
}

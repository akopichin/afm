import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'

// Ручной ресайз блокирует авто-рост до следующего опустошения поля.
export function useAutoGrowTextarea(
  value: string,
  maxHeightPx: number,
): (node: HTMLTextAreaElement | null) => void {
  const [node, setNode] = useState<HTMLTextAreaElement | null>(null)
  const lastAutoHeight = useRef<number | null>(null)
  const locked = useRef(false)
  // Уже обработанное значение: скроллим только при реальном изменении.
  const prevValue = useRef<string | null>(null)
  // Значение сменилось в скрытом поле: перемерим при показе.
  const needsMeasure = useRef(false)

  // Новый вызов ref это новый DOM-узел или unmount.
  const ref = useCallback((el: HTMLTextAreaElement | null) => {
    lastAutoHeight.current = null
    locked.current = false
    prevValue.current = null
    needsMeasure.current = false
    setNode(el)
  }, [])

  // false: поле скрыто, мерить нечего.
  const measure = useCallback((el: HTMLTextAreaElement): boolean => {
    if (el.scrollHeight === 0 && el.clientHeight === 0) {
      needsMeasure.current = true
      return false
    }
    needsMeasure.current = false
    el.style.height = 'auto'
    const next = Math.min(el.scrollHeight, maxHeightPx)
    el.style.height = `${next}px`
    lastAutoHeight.current = next
    return true
  }, [maxHeightPx])

  useLayoutEffect(() => {
    if (node === null) return

    if (value === '') {
      locked.current = false
    }
    if (locked.current) return

    const measured = measure(node)

    // На монтировании и StrictMode-реплее без scrollIntoView.
    const changed = prevValue.current !== null && prevValue.current !== value
    prevValue.current = value
    if (!changed || !measured) {
      return
    }

    // Рост может вытолкнуть то, что под полем, за край скролл-контейнера.
    const scrollTarget = node.nextElementSibling ?? node
    scrollTarget.scrollIntoView({ block: 'nearest', inline: 'nearest' })
  }, [value, node, measure])

  useEffect(() => {
    if (node === null) return

    const obs = new ResizeObserver(() => {
      if (node.scrollHeight === 0 && node.clientHeight === 0) {
        needsMeasure.current = true
        return
      }
      if (needsMeasure.current) {
        if (!locked.current) measure(node)
        return
      }
      const current = parseFloat(node.style.height || '0')
      if (lastAutoHeight.current !== null && current !== lastAutoHeight.current) {
        locked.current = true
      }
    })
    obs.observe(node)
    return () => obs.disconnect()
  }, [node, measure])

  return ref
}

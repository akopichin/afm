import { useLayoutEffect, useRef, type MutableRefObject } from 'react'

export type UseCaretInsertResult = {
  nodeRef: MutableRefObject<HTMLTextAreaElement | null>
  insertAtCaret: (text: string) => void
  // Explicit [start, end): the range was computed earlier and the live selection may be stale.
  replaceRange: (start: number, end: number, text: string) => void
}

// Caret is restored before paint; meant for one synchronous insertion.
export function useCaretInsert(value: string, onChange: (value: string) => void): UseCaretInsertResult {
  const nodeRef = useRef<HTMLTextAreaElement | null>(null)
  const valueRef = useRef(value)
  valueRef.current = value
  const onChangeRef = useRef(onChange)
  onChangeRef.current = onChange
  const pendingCaret = useRef<number | null>(null)

  useLayoutEffect(() => {
    if (pendingCaret.current === null) return
    const el = nodeRef.current
    if (el !== null) {
      el.selectionStart = pendingCaret.current
      el.selectionEnd = pendingCaret.current
    }
    pendingCaret.current = null
  }, [value])

  function replaceRange(start: number, end: number, text: string): void {
    const baseValue = valueRef.current
    const before = baseValue.slice(0, start)
    const after = baseValue.slice(end)
    pendingCaret.current = before.length + text.length
    onChangeRef.current(before + text + after)
  }

  function insertAtCaret(text: string): void {
    const caret = nodeRef.current?.selectionStart ?? valueRef.current.length
    replaceRange(caret, caret, text)
  }

  return { nodeRef, insertAtCaret, replaceRange }
}

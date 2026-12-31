import { useId, useState, type KeyboardEvent } from 'react'
import { detectMentionTrigger, type MentionTrigger } from './mention-match'

export type UseMentionMenuOptions<T> = {
  // In menu order.
  matchesFor: (query: string) => T[]
  // Replaces `@query`; null removes it and inserts nothing (the pick is shown elsewhere).
  textFor: (item: T) => string | null
  replaceRange: (start: number, end: number, text: string) => void
  onPicked?: (item: T) => void
  isUnavailable?: (item: T) => boolean
  showEmpty?: boolean
}

export type UseMentionMenuResult<T> = {
  // null when no mention is being typed.
  query: string | null
  matches: T[]
  open: boolean
  highlightIndex: number
  setHighlightIndex: (index: number) => void
  onInput: (value: string, caret: number) => void
  // Returns true when it handled the key.
  onKeyDown: (e: KeyboardEvent<HTMLTextAreaElement>) => boolean
  pick: (item: T) => void
  listboxId: string
  inputAria: {
    role: 'combobox'
    'aria-autocomplete': 'list'
    'aria-expanded': boolean
    'aria-controls': string | undefined
    'aria-activedescendant': string | undefined
  }
}

export function mentionOptionId(listboxId: string, index: number): string {
  return `${listboxId}-option-${index}`
}

// The one `@`-mention state machine for every composer.
export function useMentionMenu<T>({
  matchesFor, textFor, replaceRange, onPicked,
  isUnavailable = (item) => typeof item === 'object' && item !== null && 'unavailable' in item && item.unavailable === true,
  showEmpty = false,
}: UseMentionMenuOptions<T>): UseMentionMenuResult<T> {
  const [mention, setMention] = useState<MentionTrigger | null>(null)
  const [highlightIndex, setHighlightIndex] = useState(0)
  const matches = mention !== null ? matchesFor(mention.query) : []
  const open = mention !== null && (showEmpty || matches.length > 0)
  const availableIndices = matches.flatMap((item, index) => isUnavailable(item) ? [] : [index])
  const activeIndex = availableIndices.includes(highlightIndex) ? highlightIndex : (availableIndices[0] ?? -1)
  const listboxId = useId()

  function pick(item: T): void {
    if (mention === null || isUnavailable(item)) return
    const text = textFor(item)
    replaceRange(mention.start, mention.start + 1 + mention.query.length, text === null ? '' : `@${text} `)
    setMention(null)
    onPicked?.(item)
  }

  function onInput(value: string, caret: number): void {
    setMention(detectMentionTrigger(value, caret))
    setHighlightIndex(0)
  }

  function onKeyDown(e: KeyboardEvent<HTMLTextAreaElement>): boolean {
    if (!open) return false
    switch (e.key) {
      case 'ArrowDown':
        e.preventDefault()
        setHighlightIndex(availableIndices[(availableIndices.indexOf(activeIndex) + 1) % availableIndices.length] ?? -1)
        return true
      case 'ArrowUp':
        e.preventDefault()
        setHighlightIndex(availableIndices[(availableIndices.indexOf(activeIndex) - 1 + availableIndices.length) % availableIndices.length] ?? -1)
        return true
      case 'Tab': {
        if (e.shiftKey || activeIndex < 0 || e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) return false
        e.preventDefault()
        e.stopPropagation()
        const item = matches[activeIndex]
        if (item !== undefined) pick(item)
        return true
      }
      case 'Enter': {
        if (e.shiftKey || e.altKey || e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229) return false
        if (e.repeat) {
          e.preventDefault()
          return true
        }
        e.preventDefault()
        const item = matches[activeIndex]
        if (item !== undefined) pick(item)
        return true
      }
      case 'Escape':
        // stopPropagation keeps a surrounding modal open on the same press.
        e.preventDefault()
        e.stopPropagation()
        setMention(null)
        return true
      default:
        return false
    }
  }

  const inputAria = {
    role: 'combobox' as const,
    'aria-autocomplete': 'list' as const,
    'aria-expanded': open,
    'aria-controls': open ? listboxId : undefined,
    'aria-activedescendant': open && activeIndex >= 0 ? mentionOptionId(listboxId, activeIndex) : undefined,
  }
  return { query: mention?.query ?? null, matches, open, highlightIndex: activeIndex, setHighlightIndex, onInput, onKeyDown, pick, listboxId, inputAria }
}

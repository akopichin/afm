import { useLayoutEffect, useRef, type ReactElement } from 'react'
import type { AssistantProfile } from '../../types/assistant-profile'
import { mentionOptionId } from './use-mention-menu'
import { MeshAvatar } from '../team/MeshAvatar'

export type MentionItem = {
  id: string
  // Text after `@` when it differs from id (a mesh participant's short alias).
  handle?: string
  title: string
  unavailable?: boolean
  unavailableReason?: string
  description?: string
  kind?: string
}

export type MentionGroup<T extends MentionItem> = {
  // Empty string renders no heading row.
  label: string
  items: T[]
}

export type MentionMenuProps<T extends MentionItem> = {
  groups: MentionGroup<T>[]
  // Flat index across all groups, in render order.
  highlightIndex: number
  onHover: (index: number) => void
  onSelect: (item: T) => void
  ariaLabel: string
  heading?: string
  emptyMessage?: string
  showGroupLabels?: boolean
  // The textarea points at this listbox id.
  id?: string
}

const MENU_GAP = 9
const VIEWPORT_MARGIN = 12
const MAX_MENU_HEIGHT = 560
const MENU_WIDTH = 420

export function mentionText(item: MentionItem): string {
  return item.handle !== undefined && item.handle !== '' ? item.handle : item.id
}

// The one `@mention` popup for the side agent and the feed composer.
export function MentionMenu<T extends MentionItem>({ groups, highlightIndex, onHover, onSelect, ariaLabel, heading = ariaLabel, emptyMessage, showGroupLabels = true, id }: MentionMenuProps<T>): ReactElement | null {
  const listRef = useRef<HTMLUListElement | null>(null)
  // Fixed positioning escapes the scroll pane while staying in the modal's focus boundary.
  useLayoutEffect(() => {
    const list = listRef.current
    const anchor = list?.parentElement
    if (list === null || anchor === null || anchor === undefined) return
    const place = (): void => {
      const rect = anchor.getBoundingClientRect()
      const width = Math.min(MENU_WIDTH, window.innerWidth - VIEWPORT_MARGIN * 2)
      list.style.width = `${width}px`
      list.style.maxHeight = `${Math.max(0, Math.min(MAX_MENU_HEIGHT, rect.top - MENU_GAP - VIEWPORT_MARGIN))}px`
      list.style.left = `${Math.max(VIEWPORT_MARGIN, Math.min(rect.left, window.innerWidth - width - VIEWPORT_MARGIN))}px`
      list.style.top = `${Math.max(VIEWPORT_MARGIN, rect.top - list.getBoundingClientRect().height - MENU_GAP)}px`
    }
    place()
    window.addEventListener('resize', place)
    window.addEventListener('scroll', place, true)
    const observer = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(place)
    observer?.observe(anchor)
    return () => {
      window.removeEventListener('resize', place)
      window.removeEventListener('scroll', place, true)
      observer?.disconnect()
    }
  })
  const total = groups.reduce((n, g) => n + g.items.length, 0)
  if (total === 0 && emptyMessage === undefined) return null

  let cursor = -1
  return (
    <ul ref={listRef} id={id} className="assistant-mention-menu" role="listbox" aria-label={ariaLabel}>
      <li className="assistant-mention-heading" role="presentation">{heading} · ↑ ↓ to choose · Enter to add</li>
      {total === 0 && <li className="assistant-mention-empty" role="presentation">{emptyMessage}</li>}
      {groups.flatMap((group) => {
        const rows: ReactElement[] = []
        if (showGroupLabels && group.label !== '') {
          rows.push(
            <li key={`${group.label}__hdr`} className="assistant-mention-group-label" role="presentation">
              {group.label}
            </li>,
          )
        }
        for (const item of group.items) {
          cursor += 1
          const index = cursor
          rows.push(
            <li
              key={item.id}
              id={id !== undefined ? mentionOptionId(id, index) : undefined}
              role="option"
              aria-selected={index === highlightIndex}
              aria-disabled={item.unavailable || undefined}
              className={`assistant-mention-item${index === highlightIndex ? ' active' : ''}${item.unavailable ? ' is-unavailable' : ''}`}
            >
              <button
                type="button"
                className="assistant-mention-option"
                disabled={item.unavailable}
                title={item.unavailableReason}
                onMouseEnter={() => onHover(index)}
                // preventDefault keeps focus and caret in the textarea; click selects, so keyboard works too.
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => onSelect(item)}
              >
                <MeshAvatar name={item.title} kind={item.kind ?? 'helper'} />
                <span className="assistant-mention-person">
                  <span className="assistant-mention-title">{item.title}</span>
                  {item.description && <span className="assistant-mention-description">{item.description}</span>}
                </span>
                <span className="assistant-mention-id">@{mentionText(item)}</span>
                {item.unavailable === true && !item.description && (
                  <span className="assistant-mention-unavailable" title={item.unavailableReason}>
                    Unavailable
                  </span>
                )}
              </button>
            </li>,
          )
        }
        return rows
      })}
    </ul>
  )
}

export type AssistantMentionMenuProps = {
  // Already filtered by the caller.
  profiles: AssistantProfile[]
  highlightIndex: number
  onHover: (index: number) => void
  onSelect: (profile: AssistantProfile) => void
  id?: string
}

// A mention addresses a role (profile), never a running task instance.
export function AssistantMentionMenu({ profiles, highlightIndex, onHover, onSelect, id }: AssistantMentionMenuProps): ReactElement | null {
  const items = profiles.map((p) => ({ ...p, unavailable: !p.available, unavailableReason: p.unavailableReason }))
  return (
    <MentionMenu
      groups={[{ label: '', items }]}
      highlightIndex={highlightIndex}
      onHover={onHover}
      onSelect={(item) => {
        const original = profiles.find((p) => p.id === item.id)
        if (original !== undefined) onSelect(original)
      }}
      ariaLabel="Mention a role"
      id={id}
    />
  )
}

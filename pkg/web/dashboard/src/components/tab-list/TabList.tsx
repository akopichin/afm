import { useRef, type KeyboardEvent, type ReactElement, type ReactNode } from 'react'

export type TabItem<T extends string> = { id: T; label: ReactNode }

export type TabListProps<T extends string> = {
  idPrefix: string
  tabs: TabItem<T>[]
  selected: T
  onSelect: (id: T) => void
  ariaLabel: string
  className: string
  tabClassName: string
}

function tabId(idPrefix: string, id: string): string {
  return `${idPrefix}-tab-${id}`
}

function panelId(idPrefix: string, id: string): string {
  return `${idPrefix}-panel-${id}`
}

export function tabPanelProps(idPrefix: string, id: string): { role: 'tabpanel'; id: string; 'aria-labelledby': string } {
  return { role: 'tabpanel', id: panelId(idPrefix, id), 'aria-labelledby': tabId(idPrefix, id) }
}

function nextTabIndex(key: string, current: number, count: number): number | null {
  switch (key) {
    case 'ArrowRight':
      return (current + 1) % count
    case 'ArrowLeft':
      return (current - 1 + count) % count
    case 'Home':
      return 0
    case 'End':
      return count - 1
    default:
      return null
  }
}

// WAI-ARIA tab list: roving tabindex, arrows/Home/End move and select (automatic activation).
export function TabList<T extends string>({ idPrefix, tabs, selected, onSelect, ariaLabel, className, tabClassName }: TabListProps<T>): ReactElement {
  const buttonsRef = useRef<(HTMLButtonElement | null)[]>([])

  function onKeyDown(e: KeyboardEvent<HTMLButtonElement>, index: number): void {
    const next = nextTabIndex(e.key, index, tabs.length)
    const tab = next === null ? undefined : tabs[next]
    if (next === null || tab === undefined) return
    e.preventDefault()
    buttonsRef.current[next]?.focus()
    onSelect(tab.id)
  }

  return (
    <div className={className} role="tablist" aria-label={ariaLabel}>
      {tabs.map((tab, index) => {
        const active = tab.id === selected
        return (
          <button
            key={tab.id}
            ref={(node) => {
              buttonsRef.current[index] = node
            }}
            type="button"
            role="tab"
            id={tabId(idPrefix, tab.id)}
            aria-selected={active}
            aria-controls={active ? panelId(idPrefix, tab.id) : undefined}
            tabIndex={active ? 0 : -1}
            className={`${tabClassName}${active ? ' active' : ''}`}
            onClick={() => onSelect(tab.id)}
            onKeyDown={(e) => onKeyDown(e, index)}
          >
            {tab.label}
          </button>
        )
      })}
    </div>
  )
}

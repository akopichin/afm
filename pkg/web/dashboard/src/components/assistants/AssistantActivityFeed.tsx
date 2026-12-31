import { useCallback, useLayoutEffect, useRef, type ReactElement, type ReactNode } from 'react'
import type { AssistantActivity } from '../../hooks/use-assistant-activity'
import { useStickToBottom } from '../../hooks/use-stick-to-bottom'
import { formatEventGap } from '../feed-workspace'
import { JumpToLatestButton } from '../jump-to-latest'
import { AssistantActivityRow } from './AssistantActivityRow'

type AssistantActivityFeedProps = {
  activity: AssistantActivity
  empty: ReactNode
  children?: ReactNode
}

const CAPPED_NOTE = 'Showing the latest 2000 actions. Earlier actions are not shown.'

// The caller keys it by (run, task), so a task switch resets scroll.
export function AssistantActivityFeed({ activity, empty, children }: AssistantActivityFeedProps): ReactElement {
  const { rows, hasOlder, loadingOlder, olderCapped, loadOlder } = activity
  const feed = useStickToBottom<HTMLDivElement>()
  const scrollNode = useRef<HTMLDivElement | null>(null)
  const edgeNote = useRef<HTMLDivElement | null>(null)
  // First visible row and its position; each commit puts it back there.
  const anchor = useRef<{ id: string; top: number } | null>(null)
  // A removed focused row drops focus to the page.
  const focused = useRef<Element | null>(null)
  const focusEdgeNote = useRef(false)

  const attachScrollNode = useCallback(
    (node: HTMLDivElement | null) => {
      scrollNode.current = node
      feed.ref(node)
    },
    [feed.ref], // stable setter: the callback ref is not re-attached each render
  )

  const rememberAnchor = useCallback(() => {
    const node = scrollNode.current
    const row = node === null ? null : firstVisibleRow(node)
    anchor.current = node === null || row === null ? null : { id: row.dataset.eventId ?? '', top: row.offsetTop - node.scrollTop }
  }, [])

  // Not gated on visible rows: a tail of closure records shows none, yet older actions exist.
  const showOlderButton = hasOlder && !olderCapped
  const showEdgeNote = rows.length > 0 && !showOlderButton
  useLayoutEffect(() => {
    if (!showEdgeNote || !focusEdgeNote.current) return
    focusEdgeNote.current = false
    // Move focus only if nothing else took it.
    if (document.activeElement === document.body) edgeNote.current?.focus({ preventScroll: true })
  }, [showEdgeNote])

  // Keeps the reader's rows still on changes above. While following the end, a stale anchor would pull the view back.
  useLayoutEffect(() => {
    const node = scrollNode.current
    if (node === null) return
    const previous = feed.stick ? null : anchor.current
    const row = previous === null ? null : findRow(node, previous.id)
    if (previous !== null && row !== null) node.scrollTop += row.offsetTop - node.scrollTop - previous.top
    const lostFocus = focused.current !== null && !focused.current.isConnected
    if (lostFocus && document.activeElement === document.body) node.focus({ preventScroll: true })
    if (lostFocus) focused.current = null
    rememberAnchor()
  })

  function onLoadOlder(): void {
    if (loadingOlder) return
    feed.release()
    focusEdgeNote.current = true
    loadOlder()
  }

  return (
    <div
      className="assistant-activity-scroll"
      role="region"
      aria-label="Helper activity"
      tabIndex={0}
      ref={attachScrollNode}
      onScroll={rememberAnchor}
      onFocus={(event) => { focused.current = event.target }}
      onBlur={(event) => { if (event.target.isConnected) focused.current = null }}
    >
      {showOlderButton && (
        <button
          type="button"
          className="assistant-activity-older"
          aria-busy={loadingOlder}
          aria-disabled={loadingOlder}
          onClick={onLoadOlder}
        >
          {loadingOlder ? 'Loading older activity…' : 'Load older activity'}
        </button>
      )}
      {showEdgeNote && (
        <div className="assistant-activity-older-note" tabIndex={-1} ref={edgeNote}>
          {olderCapped ? CAPPED_NOTE : 'Start of activity'}
        </div>
      )}
      {rows.length === 0 ? (
        empty
      ) : (
        rows.map((row, index) => {
          const { entry } = row
          const previous = rows[index - 1]?.entry
          return (
            <AssistantActivityRow
              key={row.key}
              rowKey={row.key}
              entry={entry}
              state={row.state}
              durationMs={row.durationMs}
              gap={formatEventGap(Date.parse(entry.occurredAt), previous === undefined ? NaN : Date.parse(previous.occurredAt))}
              firstEvent={previous === undefined && !hasOlder}
              onBeforeExpand={feed.release}
            />
          )
        })
      )}
      {children}
      {!feed.stick && <JumpToLatestButton onClick={feed.jumpToBottom} />}
    </div>
  )
}

function findRow(scroll: HTMLElement, eventId: string): HTMLElement | null {
  return Array.from(scroll.children).find((child): child is HTMLElement => child instanceof HTMLElement && child.dataset.eventId === eventId) ?? null
}

function firstVisibleRow(scroll: HTMLElement): HTMLElement | null {
  const rows = Array.from(scroll.children).filter((child): child is HTMLElement => child instanceof HTMLElement && child.dataset.eventId !== undefined)
  return rows.find((row) => row.offsetTop + row.offsetHeight > scroll.scrollTop) ?? null
}

import type { CSSProperties, ReactElement } from 'react'
import {
  assistantBlockingExplanation,
  assistantTaskStatusLabel,
  type AssistantTask,
  type AssistantTaskNode,
} from '../../types/assistant-task'

// Only the visual indent is capped; the tree depth is not.
const MAX_VISUAL_DEPTH = 4

type AssistantTaskRowProps = {
  node: AssistantTaskNode
  depth: number
  selectedTaskId: string | null
  expanded: ReadonlySet<string>
  onToggleExpand: (taskId: string) => void
  onSelect: (taskId: string) => void
  // The stage's flat task list, only to resolve a parent title.
  allTasks?: AssistantTask[]
}

// Flat sibling <li>s: a nested <ul> would stretch the stage's box and break .stage-connector offsets.
export function AssistantTaskRow({
  node,
  depth,
  selectedTaskId,
  expanded,
  onToggleExpand,
  onSelect,
  allTasks,
}: AssistantTaskRowProps): ReactElement {
  const hasChildren = node.children.length > 0
  const isExpanded = expanded.has(node.id)
  const indent = Math.min(depth, MAX_VISUAL_DEPTH)
  const label = assistantTaskStatusLabel(node)
  // null for advisory and waived tasks.
  const blockingText = assistantBlockingExplanation(node, allTasks ?? [])

  return (
    <>
      <li
        className={`assistant-task-item${node.id === selectedTaskId ? ' active' : ''}`}
        data-task-id={node.id}
        data-status={node.status}
        style={{ '--assistant-depth': indent } as CSSProperties}
      >
        {/* The expand toggle is a sibling: no nested interactive elements. */}
        <button type="button" className="assistant-task-row" title={label} onClick={() => onSelect(node.id)}>
          <span
            className="assistant-task-status-dot"
            data-status={node.status}
            data-quota={node.status === 'queued' && node.quota !== undefined ? 'true' : undefined}
            aria-hidden="true"
          />
          <span className="assistant-task-label">
            <span className="assistant-task-title">{node.title !== '' ? node.title : node.profileId}</span>
            {/* Text, not just color. */}
            <span className="assistant-task-mode" data-mode={node.mode}>
              {node.mode === 'required' ? 'Required' : 'Advisory'}
            </span>
            {blockingText !== null && (
              <span className="assistant-task-blocks" title={blockingText}>
                {blockingText}
              </span>
            )}
            <span className="assistant-task-status-sr">{label}</span>
          </span>
        </button>
        {hasChildren && (
          <button
            type="button"
            className="assistant-toggle"
            aria-label={isExpanded ? `Collapse helper tasks under ${node.title !== '' ? node.title : node.profileId}` : `Expand helper tasks under ${node.title !== '' ? node.title : node.profileId}`}
            aria-expanded={isExpanded}
            onClick={(e) => {
              e.stopPropagation() // не триггерить onSelect клика по строке
              onToggleExpand(node.id)
            }}
          >
            <span aria-hidden="true">{isExpanded ? '▾' : '▸'}</span>
          </button>
        )}
      </li>
      {hasChildren &&
        isExpanded &&
        node.children.map((child) => (
          <AssistantTaskRow
            key={child.id}
            node={child}
            depth={depth + 1}
            selectedTaskId={selectedTaskId}
            expanded={expanded}
            onToggleExpand={onToggleExpand}
            onSelect={onSelect}
            allTasks={allTasks}
          />
        ))}
    </>
  )
}

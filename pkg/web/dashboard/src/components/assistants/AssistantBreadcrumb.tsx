import type { ReactElement } from 'react'
import type { AssistantTask } from '../../types/assistant-task'

type AssistantBreadcrumbProps = {
  // Root first, including the selected task.
  chain: AssistantTask[]
  // null when collaboration is off or not loaded yet: no "of N".
  maxDepth: number | null
}

// Renders nothing for a root task.
export function AssistantBreadcrumb({ chain, maxDepth }: AssistantBreadcrumbProps): ReactElement | null {
  if (chain.length <= 1) return null

  const current = chain[chain.length - 1] as AssistantTask
  const immediateParent = chain[chain.length - 2] as AssistantTask
  const depth = current.depth

  return (
    <nav className="assistant-breadcrumb" aria-label="Delegation chain">
      <ol className="assistant-breadcrumb-chain">
        {chain.map((t, i) => {
          const label = t.title !== '' ? t.title : t.profileId
          const isImmediateParent = t.id === immediateParent.id
          const isCurrent = i === chain.length - 1
          return (
            <li
              key={t.id}
              className="assistant-breadcrumb-item"
              data-immediate-parent={isImmediateParent ? 'true' : undefined}
              data-current={isCurrent ? 'true' : undefined}
            >
              {i > 0 && (
                <span className="assistant-breadcrumb-sep" aria-hidden="true">
                  →
                </span>
              )}
              <span>{label}</span>
            </li>
          )
        })}
      </ol>
      <span className="assistant-breadcrumb-depth">
        Depth {depth}
        {maxDepth !== null ? ` of ${maxDepth}` : ''}
      </span>
    </nav>
  )
}

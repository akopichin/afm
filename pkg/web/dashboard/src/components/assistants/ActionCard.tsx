import type { ReactElement } from 'react'

export type ActionCardProps = {
  roleTitle: string
  stageTitle: string
  title: string
  instruction: string
  // Fixed by the profile's configuration, never a per-request choice.
  executor: string
  executorTitle?: string
  mode?: 'advisory' | 'required'
  // Depth budget left after this task is created. Without depth data the row is omitted, not shown as 0/0.
  maxDepth?: number
  remainingDepth?: number
  atDepthLimit?: boolean
}

export function ActionCard({ roleTitle, stageTitle, title, instruction, executor, executorTitle, mode = 'advisory', maxDepth, remainingDepth, atDepthLimit = false }: ActionCardProps): ReactElement {
  return (
    <div className="action-card">
      <dl className="action-card-fields">
        <dt>Role</dt>
        <dd>{roleTitle}</dd>
        <dt>Configured executor</dt>
        <dd title={executorTitle}>{executor}</dd>
        <dt>Stage</dt>
        <dd>{stageTitle}</dd>
        <dt>Task</dt>
        <dd>{title}</dd>
        <dt>Instruction</dt>
        <dd>{instruction}</dd>
        <dt>Mode</dt>
        <dd>{mode === 'required' ? 'Required' : 'Advisory'}</dd>
        <dt>Trigger</dt>
        <dd>One-shot</dd>
        {maxDepth !== undefined && remainingDepth !== undefined && (
          <>
            <dt>Delegation depth</dt>
            <dd>
              {maxDepth} max, {remainingDepth} remaining after this task
            </dd>
          </>
        )}
      </dl>
      {atDepthLimit ? (
        <p className="action-card-note action-card-note-warning" role="alert">
          This run is at its delegation depth limit — attaching a helper here is not allowed.
        </p>
      ) : (
        <p className="action-card-note">
          Any helper this task delegates to within its own work won&apos;t need a separate click per child.
        </p>
      )}
    </div>
  )
}

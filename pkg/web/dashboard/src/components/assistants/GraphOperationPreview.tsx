import type { ReactElement } from 'react'
import { ExecutorBadge } from '../ExecutorBadge'

// Decoupled from the wire type so the component is reusable.
export type GraphStagePreview = {
  id: string
  dependsOn: string[]
  command?: string
  commandName?: string
  extraDeps?: Record<string, string[]>
  warnings?: string[]
}

export type GraphOperationPreviewProps = {
  kind: 'insert_before' | 'append'
  // insert_before only; key into preview.extraDeps.
  targetId?: string
  preview: GraphStagePreview
}

function DepList({ ids, emptyLabel, addedIds }: { ids: string[]; emptyLabel: string; addedIds?: Set<string> }): ReactElement {
  if (ids.length === 0) {
    return <p className="graph-preview-deps-empty">{emptyLabel}</p>
  }
  return (
    <ul className="graph-preview-deps">
      {ids.map((id) => (
        <li key={id} className="graph-preview-dep" data-added={addedIds?.has(id) ? 'true' : undefined}>
          {id}
        </li>
      ))}
    </ul>
  )
}

function Executor({ preview }: { preview: GraphStagePreview }): ReactElement | null {
  if (preview.command === undefined || preview.command === '') return null
  return (
    <p className="graph-preview-executor">
      Executor: <ExecutorBadge command={preview.command} commandName={preview.commandName} className="graph-preview-executor-name" />
    </p>
  )
}

function Warnings({ warnings }: { warnings?: string[] }): ReactElement | null {
  if (!warnings || warnings.length === 0) return null
  return (
    <ul className="graph-preview-warnings" role="alert">
      {warnings.map((w) => (
        <li key={w} className="graph-preview-warning">
          {w}
        </li>
      ))}
    </ul>
  )
}

// For insert_before show the target's dependency diff, not just that a row appears.
export function GraphOperationPreview({ kind, targetId, preview }: GraphOperationPreviewProps): ReactElement {
  if (kind === 'insert_before') {
    const before = preview.dependsOn
    const added = (targetId !== undefined ? preview.extraDeps?.[targetId] : undefined) ?? []
    const after = [...before, ...added]
    const addedIds = new Set(added)
    return (
      <div className="graph-preview" data-kind="insert_before">
        <p className="graph-preview-summary">
          New stage <code>{preview.id}</code> will be inserted before <code>{targetId}</code>.
        </p>
        <div className="graph-preview-diff">
          <div className="graph-preview-diff-col" data-side="before">
            <div className="graph-preview-diff-label">Before — {targetId} depends on</div>
            <DepList ids={before} emptyLabel="nothing" />
          </div>
          <div className="graph-preview-diff-arrow" aria-hidden="true">
            →
          </div>
          <div className="graph-preview-diff-col" data-side="after">
            <div className="graph-preview-diff-label">After — {targetId} depends on</div>
            <DepList ids={after} emptyLabel="nothing" addedIds={addedIds} />
          </div>
        </div>
        <Executor preview={preview} />
        <Warnings warnings={preview.warnings} />
      </div>
    )
  }

  return (
    <div className="graph-preview" data-kind="append">
      <p className="graph-preview-summary">
        New stage <code>{preview.id}</code> will wait for:
      </p>
      <DepList ids={preview.dependsOn} emptyLabel="nothing — it starts immediately" />
      <Executor preview={preview} />
      <Warnings warnings={preview.warnings} />
    </div>
  )
}

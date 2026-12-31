import { type ReactElement } from 'react'
import type { ChangeList, ChangeEntry, ChangeStatus, TreeEntry } from '../../api/files-client'
import { FileCommentCount, noComments } from './FileCommentCount'

type ChangedFilesListProps = {
  result: ChangeList | null
  loading: boolean
  error: string | null
  onOpenFile: (entry: TreeEntry) => void
  onToggleSelect: (entry: TreeEntry) => void
  isSelected: (path: string) => boolean
  activePath: string | null
  showCheckboxes?: boolean
  commentCount?: (path: string) => number
}

const BADGE: Record<ChangeStatus, string> = { modified: 'M', added: 'A', deleted: 'D' }
// The visible badge letter is aria-hidden, so the accessible name carries the full status.
const STATUS_LABEL: Record<ChangeStatus, string> = { modified: 'Modified', added: 'Added', deleted: 'Deleted' }

function dirPrefix(path: string): string {
  const slash = path.lastIndexOf('/')
  return slash === -1 ? '' : path.slice(0, slash + 1)
}

// Цвет badge не единственный сигнал: буква M/A/D всегда видна.
export function ChangedFilesList({ result, error, onOpenFile, onToggleSelect, isSelected, activePath, showCheckboxes = true, commentCount = noComments }: ChangedFilesListProps): ReactElement {
  return (
    <div className="file-search-results" role="list" aria-label="Changed files">
      {error !== null ? (
        <div className="file-tree-hint file-tree-error">{error}</div>
      ) : result === null ? (
        <div className="file-tree-hint">Loading changes…</div>
      ) : result.entries.length === 0 ? (
        <div className="file-tree-hint">No changes</div>
      ) : (
        <>
          {result.entries.map((entry: ChangeEntry) => {
            const prefix = dirPrefix(entry.path)
            const badge = (
              <>
                <span className={`change-badge change-badge-${entry.status}`} aria-hidden="true">
                  {BADGE[entry.status]}
                </span>
                {/* Without this an added row sounds the same as a modified or deleted one. */}
                <span className="file-browser-sr-only">{STATUS_LABEL[entry.status]}: </span>
              </>
            )
            if (!entry.selectable) {
              return (
                <div key={entry.path} role="listitem" data-kind="file" className="file-tree-row file-search-row file-change-row-disabled">
                  {badge}
                  <span className="file-search-name">
                    {prefix !== '' && <span className="file-search-dir">{prefix}</span>}
                    <span className="file-tree-name">{entry.name}</span>
                  </span>
                  <FileCommentCount count={commentCount(entry.path)} />
                  <span className="file-change-reason">Deleted or unavailable in the working tree</span>
                </div>
              )
            }
            return (
              <div
                key={entry.path}
                role="listitem"
                data-kind="file"
                className={`file-tree-row file-search-row${activePath === entry.path ? ' active' : ''}`}
              >
                {showCheckboxes && (
                  <input
                    type="checkbox"
                    aria-label={`Select ${entry.path}`}
                    checked={isSelected(entry.path)}
                    onChange={() => onToggleSelect(entry)}
                  />
                )}
                <button type="button" className="file-search-open" onClick={() => onOpenFile(entry)}>
                  {badge}
                  <span className="file-search-name">
                    {prefix !== '' && <span className="file-search-dir">{prefix}</span>}
                    <span className="file-tree-name">{entry.name}</span>
                  </span>
                  <FileCommentCount count={commentCount(entry.path)} />
                </button>
              </div>
            )
          })}
          {result.truncated && <div className="file-tree-hint">Some changes are not shown</div>}
        </>
      )}
    </div>
  )
}

import { type ReactElement } from 'react'
import type { SearchResult, TreeEntry } from '../../api/files-client'
import { FileCommentCount, noComments } from './FileCommentCount'

type FileSearchResultsProps = {
  result: SearchResult | null
  loading: boolean
  error: string | null
  onOpenFile: (entry: TreeEntry) => void
  onToggleSelect: (entry: TreeEntry) => void
  isSelected: (path: string) => boolean
  activePath: string | null
  showCheckboxes?: boolean
  commentCount?: (path: string) => number
}

function dirPrefix(path: string): string {
  const slash = path.lastIndexOf('/')
  return slash === -1 ? '' : path.slice(0, slash + 1)
}

export function FileSearchResults({ result, loading, error, onOpenFile, onToggleSelect, isSelected, activePath, showCheckboxes = true, commentCount = noComments }: FileSearchResultsProps): ReactElement {
  if (error !== null) return <div className="file-tree-hint file-tree-error">{error}</div>
  if (loading && result === null) return <div className="file-tree-hint">Searching…</div>
  if (result === null) return <div className="file-tree-hint">Type to search</div>
  if (result.entries.length === 0) return <div className="file-tree-hint">No files match</div>

  return (
    <div className="file-search-results" role="list" aria-label="Search results">
      {result.entries.map((entry) => {
        const prefix = dirPrefix(entry.path)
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
              <span className="file-tree-icon file-tree-icon-file" aria-hidden="true">📄</span>
              <span className="file-search-name">
                {prefix !== '' && <span className="file-search-dir">{prefix}</span>}
                <span className="file-tree-name">{entry.name}</span>
              </span>
              <FileCommentCount count={commentCount(entry.path)} />
            </button>
          </div>
        )
      })}
      {result.truncated && <div className="file-tree-hint">Some matches may be hidden — refine your search</div>}
    </div>
  )
}

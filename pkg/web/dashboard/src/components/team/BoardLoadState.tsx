import type { ReactElement, ReactNode } from 'react'
import type { MeshBoard } from '../../hooks/use-mesh'

type BoardLoadStateProps = {
  board: MeshBoard
  children: ReactNode
}

// Keeps "no tasks" apart from "not loaded"; content stays in one position in ready and stale, so it never remounts.
export function BoardLoadState({ board, children }: BoardLoadStateProps): ReactElement {
  if (board.status === 'loading') {
    return (
      <div className="team-board-empty empty-hint" role="status">
        Loading board…
      </div>
    )
  }
  if (board.status === 'error') return <BoardFailure board={board} message="Board unavailable — could not load the tasks." />
  return (
    <>
      {board.status === 'stale' && <BoardFailure board={board} message="The board may be out of date — the last refresh failed." />}
      {children}
    </>
  )
}

function BoardFailure({ board, message }: { board: MeshBoard; message: string }): ReactElement {
  return (
    <div className="team-board-error" role="alert">
      {message}{' '}
      <button type="button" className="btn btn-cancel" onClick={() => void board.reload()}>
        Retry
      </button>
    </div>
  )
}

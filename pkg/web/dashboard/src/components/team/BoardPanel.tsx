import { useState, type ReactElement } from 'react'
import type { MeshParticipant } from '../../api/mesh-client'
import type { MeshBoard } from '../../hooks/use-mesh'
import { boardTasksOf, boardTopLevelOf, type BoardTaskStatus } from '../../lib/board-tasks'
import { BoardFactCard } from './BoardFactCard'
import { BOARD_STATUS_LABEL, BoardTaskCard, BoardTaskStatusBadge } from './BoardTaskCard'
import { BoardTaskDetails } from './BoardTaskDetails'
import { BoardTaskForm, boardTaskModeOf } from './BoardTaskForm'
import type { RunTeamListStage } from './RunTeamList'

const STATUSES: BoardTaskStatus[] = ['todo', 'in_progress', 'done']

export type BoardPanelProps = {
  board: MeshBoard
  participants: MeshParticipant[]
  stages: RunTeamListStage[]
  // Hidden: task details keep state but not focus or keys.
  active?: boolean
}

// Reports under "<task key>/<alias>" stay inside the task's card, never cards of their own.
export function BoardPanel({ board, participants, stages, active = true }: BoardPanelProps): ReactElement {
  const { entries } = board
  const tasks = boardTasksOf(board, participants)
  const taskByKey = new Map(tasks.map((t) => [t.key, t]))
  // Only the key: the dialog reads the latest poll and closes if the task is gone.
  const [openKey, setOpenKey] = useState<string | null>(null)
  const openTask = openKey === null ? undefined : taskByKey.get(openKey)
  // Legacy tasks are top-level entries; typed tasks are separate and lead the grid.
  const topLevel = boardTopLevelOf(board)
  const typedTasks = board.typedTasks ? tasks : []

  return (
    <div className="team-board">
      <BoardTaskForm participants={participants} stages={stages} mode={boardTaskModeOf(board)} onPosted={() => void board.reload()} />

      {topLevel.length === 0 && typedTasks.length === 0 ? (
        <div className="team-board-empty empty-hint">Nothing on the board yet — post a task for the agents.</div>
      ) : (
        <>
          {tasks.length > 0 && (
            <ul className="team-board-legend" aria-label="Statuses">
              {STATUSES.map((status) => {
                const count = tasks.filter((t) => t.status === status).length
                return (
                  <li key={status} aria-label={`${BOARD_STATUS_LABEL[status]}: ${count}`}>
                    <BoardTaskStatusBadge status={status} />
                    <span className="team-board-legend-count">{count}</span>
                  </li>
                )
              })}
            </ul>
          )}
          <ul className="team-board-list">
            {typedTasks.map((task) => (
              <li key={task.key}>
                <BoardTaskCard task={task} participants={participants} onOpen={(t) => setOpenKey(t.key)} />
              </li>
            ))}
            {topLevel.map((e) => {
              const task = taskByKey.get(e.key)
              if (task !== undefined) {
                return (
                  <li key={e.key}>
                    <BoardTaskCard task={task} participants={participants} onOpen={(t) => setOpenKey(t.key)} />
                  </li>
                )
              }
              return (
                <li key={e.key}>
                  <BoardFactCard fact={e} entries={entries} participants={participants} />
                </li>
              )
            })}
          </ul>
        </>
      )}

      {openTask !== undefined && (
        <BoardTaskDetails
          task={openTask}
          participants={participants}
          stages={stages}
          onChanged={() => void board.reload()}
          onClose={() => setOpenKey(null)}
          active={active}
        />
      )}
    </div>
  )
}

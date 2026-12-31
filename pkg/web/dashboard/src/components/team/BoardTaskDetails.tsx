import { useRef, useState, type ReactElement } from 'react'
import { MeshApiError, postMeshTask, type MeshBoardTaskAssignment, type MeshParticipant } from '../../api/mesh-client'
import { removeSubmittedText, useRetryableSubmit, useUnsettledChange } from '../../hooks/use-retryable-submit'
import { assignmentText, type BoardTask } from '../../lib/board-tasks'
import { useModalDialog } from '../../lib/focus-trap'
import { boardNotifyCandidates, participantLabel, senderLabel } from '../../lib/mesh-roster'
import { ASSIGNEE_STATE_LABEL, BoardTaskStatusBadge, findTaskCard, isTypedTask } from './BoardTaskCard'
import type { RunTeamListStage } from './RunTeamList'
import { MeshAvatar } from './MeshAvatar'

const TASK_CHANGED = 'Task changed, reloaded'

export type BoardTaskDetailsProps = {
  // From the live projection, so reports arriving while open show.
  task: BoardTask
  participants: MeshParticipant[]
  stages?: RunTeamListStage[]
  // Changed here or found stale: the caller reloads its board.
  onChanged?: () => void
  onClose: () => void
  // Team stays mounted while hidden: see useModalDialog.
  active?: boolean
}

export function BoardTaskDetails({ task, participants, stages = [], onChanged = () => {}, onClose, active = true }: BoardTaskDetailsProps): ReactElement {
  const modalRef = useRef<HTMLDivElement | null>(null)
  const typed = isTypedTask(task)
  const { title, description } = task

  // On close focus returns to the card the board shows now.
  useModalDialog(modalRef, onClose, () => findTaskCard(task.key), active)

  return (
    <div className="modal-overlay" role="dialog" aria-modal="true" aria-label="Task details">
      <div className="modal-content board-task-details" data-status={task.status} ref={modalRef}>
        <header className="board-task-details-top">
          <h2 className="board-task-details-title">{title}</h2>
          <button type="button" className="btn btn-quiet board-task-details-close" aria-label="Close task details" onClick={onClose}>
            ×
          </button>
        </header>
        <div className="board-task-details-body" role="region" aria-label="Task information" tabIndex={0}>
          <div className="board-task-details-meta">
            <BoardTaskStatusBadge status={task.status} />
            <span className="board-task-key">{task.key}</span>
            <span className="team-board-entry-version">v{task.version}</span>
            <p className="board-task-details-author">Posted by <span>{senderLabel(task.author, participants)}</span></p>
          </div>
          {description !== '' && <p className="board-task-details-description">{description}</p>}
          {typed ? (
            <TypedTaskBody task={task} participants={participants} stages={stages} onChanged={onChanged} />
          ) : (
            <LegacyTaskBody task={task} participants={participants} />
          )}
        </div>
      </div>
    </div>
  )
}

type BodyProps = { task: BoardTask; participants: MeshParticipant[] }

function LegacyTaskBody({ task, participants }: BodyProps): ReactElement {
  return (
    <>
      <ArtifactRefs refs={task.entry?.artifact_refs} label="Artifacts" />

      <h3 className="board-task-details-heading">Assignees</h3>
      {task.assignees.length === 0 ? (
        <p className="board-task-details-empty">Unassigned</p>
      ) : (
        <ul className="board-task-details-assignees" aria-label="Assignees">
          {task.assignees.map((a) => (
            <li key={a.id}>
              <MeshAvatar name={senderLabel(a.id, participants)} kind={participants.find((p) => p.id === a.id)?.kind ?? ''} />
              <span className="board-task-details-assignee-name">{senderLabel(a.id, participants)}</span>
              <span className="board-task-details-assignee-state">{ASSIGNEE_STATE_LABEL[a.state]}</span>
            </li>
          ))}
        </ul>
      )}

      <h3 className="board-task-details-heading">Reports</h3>
      {task.reports.length === 0 ? (
        <p className="board-task-details-empty">No reports yet.</p>
      ) : (
        <ul className="board-task-details-reports" aria-label="Reports">
          {task.reports.map((r) => (
            <li key={r.entry.key} className="team-board-report">
              <span className="team-board-report-author">{senderLabel(r.entry.author_id, participants)}</span>
              <span className="team-board-report-status">{r.entry.status}</span>
              <ArtifactRefs refs={r.entry.artifact_refs} label={`${senderLabel(r.entry.author_id, participants)} report artifacts`} />
            </li>
          ))}
        </ul>
      )}

      <p className="board-task-details-note">Statuses are updated by agents.</p>
    </>
  )
}

function ArtifactRefs({ refs, label }: { refs: string[] | undefined; label: string }): ReactElement | null {
  if (refs === undefined || refs.length === 0) return null
  return (
    <ul className="team-board-entry-artifacts" aria-label={label}>
      {refs.map((ref) => (
        <li key={ref}>{ref}</li>
      ))}
    </ul>
  )
}

// Plain data: useRetryableSubmit compares intents by JSON.
type TaskChange = {
  action: 'assign' | 'release' | 'reopen'
  key: string
  expectedVersion: number
  assignmentId?: string
  to?: string
  text?: string
}

function isStaleRevision(err: unknown): boolean {
  return err instanceof MeshApiError && err.code === 'stale_revision'
}

function sameTarget(a: TaskChange, b: TaskChange): boolean {
  return a.action === b.action && a.key === b.key && a.assignmentId === b.assignmentId && a.to === b.to
}

function endedLabel(a: MeshBoardTaskAssignment, participants: MeshParticipant[]): string {
  const verb = a.ended === 'reopened' ? 'Reopened' : 'Released'
  const by = a.ended_by !== undefined && a.ended_by !== '' ? ` by ${senderLabel(a.ended_by, participants)}` : ''
  const reason = a.end_reason !== undefined && a.end_reason !== '' ? `: ${a.end_reason}` : ''
  return `${verb}${by}${reason}`
}

// Release applies to an active assignment not done yet.
function TypedTaskBody({ task, participants, stages, onChanged }: BodyProps & { stages: RunTeamListStage[]; onChanged: () => void }): ReactElement {
  const assignments = task.assignments ?? []
  const history = task.history ?? []
  const [assignTo, setAssignTo] = useState('')
  const [reason, setReason] = useState('')
  // So a change that resolves later keeps what was typed meanwhile.
  const reasonRef = useRef(reason)
  reasonRef.current = reason
  const submitter = useRetryableSubmit<TaskChange>('mesh-task', task.key)
  // Sent with unknown outcome: the same action resends it unchanged (a rebuilt Reopen would archive later assignments).
  const unsettled = useUnsettledChange<TaskChange>(sameTarget)

  const assignedIds = new Set(assignments.map((a) => a.participant_id))
  const candidates = boardNotifyCandidates(participants, stages).filter((p) => !assignedIds.has(p.id))
  const assignee = candidates.some((p) => p.id === assignTo) ? assignTo : ''
  const canReopen = assignments.length > 0 || history.length > 0
  // The server refuses to assign a done task.
  const canAssign = task.status !== 'done'

  function change(intent: Omit<TaskChange, 'key' | 'expectedVersion'>): void {
    if (submitter.pending) return
    const fresh: TaskChange = { ...intent, key: task.key, expectedVersion: task.version }
    const payload = unsettled.freeze(fresh)
    const submittedReason = payload.text ?? ''
    // A newer version was hit: reload the board.
    let stale = false
    const send = async (p: Readonly<TaskChange>, requestId: string) => {
      try {
        return await unsettled.track(() => postMeshTask({ requestId, ...p }))
      } catch (err) {
        if (!isStaleRevision(err)) throw err
        stale = true
        throw new Error(TASK_CHANGED)
      }
    }
    submitter.submit(payload, send, {
      onSuccess: () => {
        if (payload.action === 'assign') setAssignTo('')
        setReason(removeSubmittedText(reasonRef.current, submittedReason))
        onChanged()
      },
      onFailure: () => {
        if (stale) onChanged()
      },
    })
  }

  const reasonText = reason.trim() !== '' ? reason : undefined

  return (
    <>
      {task.note !== undefined && <p className="board-task-details-description board-task-details-progress">{task.note}</p>}

      <h3 className="board-task-details-heading">Assignees</h3>
      {assignments.length === 0 ? (
        <p className="board-task-details-empty">Unassigned</p>
      ) : (
        <ul className="board-task-details-assignees" aria-label="Assignees">
          {assignments.map((a) => {
            const name = senderLabel(a.participant_id, participants)
            const text = assignmentText(a)
            return (
              <li key={a.id}>
                <MeshAvatar name={name} kind={participants.find((p) => p.id === a.participant_id)?.kind ?? ''} />
                <div className="board-task-details-assignee-name">
                  {name}
                  {text !== undefined && <span className="board-task-details-assignee-text">{text}</span>}
                  <ArtifactRefs refs={a.artifact_refs} label={`${name} artifacts`} />
                </div>
                <span className="board-task-details-assignee-actions">
                  <span className="board-task-details-assignee-state">{ASSIGNEE_STATE_LABEL[a.state]}</span>
                  {a.state !== 'done' && (
                    <button
                      type="button"
                      className="btn btn-cancel board-task-details-action"
                      aria-label={`Release ${name}`}
                      disabled={submitter.pending}
                      onClick={() => change({ action: 'release', assignmentId: a.id, text: reasonText })}
                    >
                      Release
                    </button>
                  )}
                </span>
              </li>
            )
          })}
        </ul>
      )}

      {history.length > 0 && (
        <>
          <h3 className="board-task-details-heading">History</h3>
          <ul className="board-task-details-assignees" aria-label="History">
            {history.map((a) => {
              const name = senderLabel(a.participant_id, participants)
              const text = assignmentText(a)
              return (
                <li key={a.id}>
                  <MeshAvatar name={name} kind={participants.find((p) => p.id === a.participant_id)?.kind ?? ''} />
                  <div className="board-task-details-assignee-name">
                    {name}
                    {text !== undefined && <span className="board-task-details-assignee-text">{text}</span>}
                    <ArtifactRefs refs={a.artifact_refs} label={`${name} artifacts`} />
                  </div>
                  <span className="board-task-details-assignee-state">{endedLabel(a, participants)}</span>
                </li>
              )
            })}
          </ul>
        </>
      )}

      {canAssign && (
        <form
          className="board-task-details-assign"
          onSubmit={(e) => {
            e.preventDefault()
            if (assignee !== '') change({ action: 'assign', to: assignee })
          }}
        >
          <select aria-label="Assign to" value={assignee} onChange={(e) => setAssignTo(e.target.value)}>
            <option value="">Choose an agent</option>
            {candidates.map((p) => (
              <option key={p.id} value={p.id}>
                {participantLabel(p)}
              </option>
            ))}
          </select>
          <button type="submit" className="btn btn-send" disabled={submitter.pending || assignee === ''}>
            Assign
          </button>
        </form>
      )}

      <label className="team-board-field">
        <span>Reason</span>
        <textarea value={reason} onChange={(e) => setReason(e.target.value)} placeholder="Why release or reopen (optional)" rows={2} />
      </label>
      {canReopen && (
        <div className="board-task-details-reopen">
          <button type="button" className="btn btn-cancel" disabled={submitter.pending} onClick={() => change({ action: 'reopen', text: reasonText })}>
            Reopen
          </button>
        </div>
      )}

      {submitter.error !== null && (
        <div className="team-board-error" role="alert">
          {submitter.error}
        </div>
      )}
    </>
  )
}

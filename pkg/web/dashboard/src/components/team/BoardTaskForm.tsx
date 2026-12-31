import { useRef, useState, type ReactElement } from 'react'
import { postMeshTask, publishMeshBoard, type MeshParticipant } from '../../api/mesh-client'
import { removeSubmittedText, useRetryableSubmit, useUnsettledChange } from '../../hooks/use-retryable-submit'
import type { MeshBoard } from '../../hooks/use-mesh'
import { boardNotifyCandidates, participantLabel } from '../../lib/mesh-roster'
import type { RunTeamListStage } from './RunTeamList'

const TASK_PREFIX = 'task/'
const MAX_BOARD_NOTIFY = 16

// 'unknown' until the board's first load.
export type BoardTaskMode = 'unknown' | 'legacy' | 'typed'

export function boardTaskModeOf(board: MeshBoard): BoardTaskMode {
  if (board.status === 'loading' || board.status === 'error') return 'unknown'
  return board.typedTasks ? 'typed' : 'legacy'
}

// Plain data: useRetryableSubmit compares intents by JSON.
type TypedCreate = { key: string; title: string; description?: string; to?: string }

// A resend keeps both, so success removes only the text really sent.
type TypedAttempt = { create: TypedCreate; sentTitle: string; sentDetails: string }

export type BoardTaskFormProps = {
  participants: MeshParticipant[]
  stages: RunTeamListStage[]
  // 'typed': /api/mesh/tasks with one assignee; 'legacy': published with agents to notify.
  // 'unknown': posts nothing, so a typed run never gets a legacy publish before the board loads.
  mode: BoardTaskMode
  // draftRemains: text typed during the post is still in the form.
  onPosted: (draftRemains: boolean) => void
}

// Server limit (agentcomm.ValidBoardTaskKey).
const MAX_KEY_BYTES = 200
const utf8 = new TextEncoder()

// Cuts between code points.
function truncateToBytes(text: string, maxBytes: number): string {
  let bytes = 0
  let out = ''
  for (const char of text) {
    bytes += utf8.encode(char).length
    if (bytes > maxBytes) break
    out += char
  }
  return out
}

// Only the characters the server accepts in a task key.
function taskKey(title: string): string {
  const slug = truncateToBytes(
    title
      .toLowerCase()
      .trim()
      .replace(/[^\p{L}\p{N}._-]+/gu, '-')
      .replace(/^-+/, ''),
    MAX_KEY_BYTES - TASK_PREFIX.length,
  ).replace(/-+$/, '')
  return TASK_PREFIX + (slug !== '' ? slug : 'untitled')
}

// A new task is always Todo, agents own its status.
export function BoardTaskForm({ participants, stages, mode, onPosted }: BoardTaskFormProps): ReactElement {
  const typed = mode === 'typed'
  const [title, setTitle] = useState('')
  const [details, setDetails] = useState('')
  const [assignTo, setAssignTo] = useState('')
  // Opt-outs, so agents that appear later are notified too.
  const [uncheckedIds, setUncheckedIds] = useState<ReadonlySet<string>>(new Set())
  // A retry reuses the request id; an edited task is a new one.
  const submitter = useRetryableSubmit<{ key: string; status: string; notify: string[] }>('mesh-board')
  const typedSubmitter = useRetryableSubmit<TypedCreate>('mesh-task')
  // A create with a lost response is resent as it was, even if the assignee left the candidates.
  const unsettledCreate = useUnsettledChange<TypedAttempt>((a, b) => a.create.key === b.create.key)
  // A post that resolves later reads what was typed meanwhile.
  const draftRef = useRef({ title, details })
  draftRef.current = { title, details }

  const candidates = boardNotifyCandidates(participants, stages)
  const assignee = candidates.some((p) => p.id === assignTo) ? assignTo : ''
  const notifyIds = candidates.filter((p) => !uncheckedIds.has(p.id)).map((p) => p.id)
  // Server's agentcomm.MaxBoardNotify; a typed task notifies only its assignee.
  const tooManyNotified = !typed && notifyIds.length > MAX_BOARD_NOTIFY
  const pending = typed ? typedSubmitter.pending : submitter.pending
  const error = typed ? typedSubmitter.error : submitter.error

  function post(): void {
    const submittedTitle = title
    const submittedDetails = details
    const name = submittedTitle.trim()
    if (name === '' || tooManyNotified || mode === 'unknown') return
    const text = submittedDetails.trim()
    const key = taskKey(name)
    const clearSent = (sentTitle: string, sentDetails: string): void => {
      const restTitle = removeSubmittedText(draftRef.current.title, sentTitle)
      const restDetails = removeSubmittedText(draftRef.current.details, sentDetails)
      setTitle(restTitle)
      setDetails(restDetails)
      setAssignTo('')
      onPosted(restTitle.trim() !== '' || restDetails.trim() !== '')
    }
    if (typed) {
      const { create, sentTitle, sentDetails } = unsettledCreate.freeze({
        create: { key, title: name, description: text !== '' ? text : undefined, to: assignee !== '' ? assignee : undefined },
        sentTitle: submittedTitle,
        sentDetails: submittedDetails,
      })
      typedSubmitter.submit(
        create,
        (p, requestId) => unsettledCreate.track(() => postMeshTask({ requestId, action: 'create', ...p })),
        { onSuccess: () => clearSent(sentTitle, sentDetails) },
      )
      return
    }
    submitter.submit(
      {
        key,
        status: text !== '' ? `${name} — ${text}` : name,
        notify: notifyIds,
      },
      (p, requestId) => publishMeshBoard({ requestId, key: p.key, status: p.status, notify: [...p.notify] }),
      { onSuccess: () => clearSent(submittedTitle, submittedDetails) },
    )
  }

  function toggleNotify(id: string): void {
    setUncheckedIds((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  return (
    <form
      className="team-board-form"
      onSubmit={(e) => {
        e.preventDefault()
        post()
      }}
    >
      <label className="team-board-field">
        <span>Task</span>
        <input type="text" value={title} onChange={(e) => setTitle(e.target.value)} placeholder="e.g. CSV export" />
      </label>
      <label className="team-board-field">
        <span>Details</span>
        <textarea value={details} onChange={(e) => setDetails(e.target.value)} placeholder="What should the agents do?" rows={2} />
      </label>
      {typed && (
        <label className="team-board-field">
          <span>Assignee</span>
          <select aria-label="Assignee" value={assignee} onChange={(e) => setAssignTo(e.target.value)}>
            <option value="">Nobody yet</option>
            {candidates.map((p) => (
              <option key={p.id} value={p.id}>
                {participantLabel(p)}
              </option>
            ))}
          </select>
        </label>
      )}
      {!typed && candidates.length > 0 && (
        <fieldset className="team-board-notify">
          <legend>Notify</legend>
          {candidates.map((p) => (
            <label key={p.id} className="team-board-notify-option">
              <input type="checkbox" checked={!uncheckedIds.has(p.id)} onChange={() => toggleNotify(p.id)} />
              {participantLabel(p)}
            </label>
          ))}
          {tooManyNotified && (
            <p className="team-board-notify-limit" role="status">
              A task can notify at most {MAX_BOARD_NOTIFY} agents — untick {notifyIds.length - MAX_BOARD_NOTIFY}.
            </p>
          )}
        </fieldset>
      )}
      <div className="team-board-form-actions">
        <span className="team-board-hint">
          {typed ? 'An assigned agent is told about the task at once.' : 'Agents check the board between steps and report under the task.'}
        </span>
        <button type="submit" className="btn btn-send" disabled={pending || title.trim() === '' || tooManyNotified || mode === 'unknown'}>
          {pending ? 'Posting…' : 'Post task'}
        </button>
      </div>
      {error !== null && (
        <div className="team-board-error" role="alert">
          {error}
        </div>
      )}
    </form>
  )
}

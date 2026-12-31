import { useRef, useState, type ReactElement } from 'react'
import { attachAndSendMesh, type MeshAttachAndSendResult, type MeshParticipant } from '../../api/mesh-client'
import { useRetryableSubmit } from '../../hooks/use-retryable-submit'
import { describeExecutor, describeUnavailable, executorTitle, type AssistantProfile } from '../../types/assistant-profile'
import { useUnknownCommandName } from '../../lib/executor-label'
import { useModalDialog } from '../../lib/focus-trap'

export type AddRunAgentDialogProps = {
  profiles: AssistantProfile[]
  // The server's entry, else one named by the title, so it can be addressed before the next poll.
  onAttached: (result: MeshAttachAndSendResult, participant: MeshParticipant) => void
  onCancel: () => void
  originStage?: string
  // A hidden Team keeps the dialog and its text but must not take keys such as Escape.
  active?: boolean
}

// A standing run-scoped agent: scope "run", no stage id (as orchestrator.AddRunAgent).
export function AddRunAgentDialog({ profiles, onAttached, onCancel, originStage, active = true }: AddRunAgentDialogProps): ReactElement {
  const unknownPrefix = useUnknownCommandName()
  const available = profiles.filter((p) => p.available)
  const [chosenId, setChosenId] = useState('')
  const [title, setTitle] = useState('')
  const [instruction, setInstruction] = useState('')
  // Without one the agent is registered but starts no work.
  const [firstMessage, setFirstMessage] = useState('')
  const modalRef = useRef<HTMLDivElement | null>(null)
  // A retry reuses the request id, so a second click cannot attach twice; changed fields make a new one.
  const submitter = useRetryableSubmit<{ profileId: string; title: string; instruction: string; firstMessage: string }>('mesh-run-agent')

  const selected = available.find((p) => p.id === chosenId) ?? available[0] ?? null
  const unavailable = describeUnavailable(profiles)

  useModalDialog(modalRef, onCancel, undefined, active)

  const canSubmit = selected !== null && instruction.trim() !== '' && !submitter.pending

  function handleSubmit(): void {
    if (!canSubmit) return
    const profileId = selected.id
    const name = title.trim() !== '' ? title.trim() : selected.title
    submitter.submit(
      { profileId, title: title.trim(), instruction: instruction.trim(), firstMessage: firstMessage.trim() },
      (p, requestId) =>
        attachAndSendMesh({
          requestId,
          profileId: p.profileId,
          scope: 'run',
          title: p.title,
          instruction: p.instruction,
          ...(p.firstMessage !== '' ? { firstMessage: p.firstMessage } : {}),
          ...(originStage !== undefined ? { originStage } : {}),
        }),
      {
        onSuccess: (result) =>
          onAttached(result, result.participant ?? { id: result.participant_id, kind: 'run_agent', scope: 'run', display_name: name, reachable: true }),
      },
    )
  }

  return (
    <div className="modal-overlay" role="dialog" aria-modal="true" aria-label="Add run agent">
      <div className="modal-content add-run-agent-dialog" ref={modalRef}>
        <h2 className="add-run-agent-heading">Add a run-scoped agent</h2>
        {available.length === 0 ? (
          <p className="add-run-agent-empty">
            No agent profiles are available for this run.
            {unavailable !== '' && ` Unavailable — ${unavailable}.`}
          </p>
        ) : (
          <>
            <label className="add-run-agent-field">
              <span>Role</span>
              <select value={selected?.id ?? ''} onChange={(e) => setChosenId(e.target.value)}>
                {available.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.title}
                  </option>
                ))}
              </select>
            </label>
            {/* Read-only: executor comes from configuration, never a per-request choice. */}
            <dl className="add-run-agent-executor">
              <dt>Configured executor</dt>
              <dd title={selected === null ? undefined : executorTitle(selected, unknownPrefix)}>{selected === null ? '—' : describeExecutor(selected, unknownPrefix)}</dd>
            </dl>
            <label className="add-run-agent-field">
              <span>Title (optional)</span>
              <input type="text" value={title} onChange={(e) => setTitle(e.target.value)} placeholder="e.g. Standing QA reviewer" />
            </label>
            <label className="add-run-agent-field">
              <span>Instruction</span>
              <textarea
                value={instruction}
                onChange={(e) => setInstruction(e.target.value)}
                placeholder="What should this run agent do?"
                rows={4}
              />
            </label>
            <label className="add-run-agent-field">
              <span>First message (optional)</span>
              <textarea
                value={firstMessage}
                onChange={(e) => setFirstMessage(e.target.value)}
                placeholder="Starts the agent right away — e.g. what to look at first"
                rows={2}
              />
            </label>
          </>
        )}
        {submitter.error !== null && (
          <div className="add-run-agent-error" role="alert">
            Add run agent failed: {submitter.error}
          </div>
        )}
        <div className="modal-actions">
          <button type="button" className="btn btn-cancel" onClick={onCancel}>
            Cancel
          </button>
          <button type="button" className="btn btn-send" disabled={!canSubmit} onClick={handleSubmit}>
            {submitter.pending ? 'Adding…' : 'Add run agent'}
          </button>
        </div>
      </div>
    </div>
  )
}

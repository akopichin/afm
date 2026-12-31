import { useRef, useState, type ReactElement } from 'react'
import { attachAssistant, type AttachHelperRequest } from '../../api/run-client'
import { describeExecutor, describeUnavailable, executorTitle, type AssistantProfile } from '../../types/assistant-profile'
import { useUnknownCommandName } from '../../lib/executor-label'
import { useModalDialog } from '../../lib/focus-trap'
import { HELPER_TRIGGERS, HELPER_TRIGGER_LABELS } from '../../lib/helper-trigger'

export type AttachHelperDialogProps = {
  stageId: string
  stageTitle: string
  // Resolved in this stage's context, so the executor shown is the real one.
  profiles: AssistantProfile[]
  onAttached: (taskId: string) => void
  onCancel: () => void
}

export function AttachHelperDialog({ stageId, stageTitle, profiles, onAttached, onCancel }: AttachHelperDialogProps): ReactElement {
  const unknownPrefix = useUnknownCommandName()
  const available = profiles.filter((p) => p.available)
  const [chosenId, setChosenId] = useState('')
  const [title, setTitle] = useState('')
  const [instruction, setInstruction] = useState('')
  const [mode, setMode] = useState<AttachHelperRequest['mode']>('advisory')
  const [trigger, setTrigger] = useState<AttachHelperRequest['trigger']>('one_shot')
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const modalRef = useRef<HTMLDivElement | null>(null)

  useModalDialog(modalRef, onCancel)

  // Profiles load after the dialog opens.
  const selected = available.find((p) => p.id === chosenId) ?? available[0] ?? null
  const canSubmit = selected !== null && instruction.trim() !== '' && !submitting

  function handleSubmit(): void {
    if (!canSubmit) return
    const profileId = selected.id
    setSubmitting(true)
    setError(null)
    attachAssistant(stageId, { profileId, title: title.trim(), instruction: instruction.trim(), mode, trigger })
      .then(({ taskId }) => onAttached(taskId))
      .catch((err: unknown) => {
        setError(err instanceof Error ? err.message : 'request failed')
        setSubmitting(false)
      })
  }

  const unavailable = describeUnavailable(profiles)

  return (
    <div className="modal-overlay" role="dialog" aria-modal="true" aria-label="Attach helper">
      <div className="modal-content attach-helper-dialog" ref={modalRef}>
        <h2 className="attach-helper-heading">Attach helper to {stageTitle}</h2>
        {available.length === 0 ? (
          <p className="attach-helper-empty">
            No helper profiles are available for this stage.
            {unavailable !== '' && ` Unavailable — ${unavailable}.`}
          </p>
        ) : (
          <>
            <label className="attach-helper-field">
              <span>Role</span>
              <select value={selected?.id ?? ''} onChange={(e) => setChosenId(e.target.value)}>
                {available.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.title}
                  </option>
                ))}
              </select>
            </label>
            <dl className="add-run-agent-executor">
              <dt>Configured executor</dt>
              <dd title={selected === null ? undefined : executorTitle(selected, unknownPrefix)}>{selected === null ? '—' : describeExecutor(selected, unknownPrefix)}</dd>
            </dl>
            <label className="attach-helper-field">
              <span>Title (optional)</span>
              <input type="text" value={title} onChange={(e) => setTitle(e.target.value)} placeholder="e.g. Correctness review" />
            </label>
            <label className="attach-helper-field">
              <span>Instruction</span>
              <textarea
                value={instruction}
                onChange={(e) => setInstruction(e.target.value)}
                placeholder="What should this helper do?"
                rows={4}
              />
            </label>
            <div className="attach-helper-row">
              <label className="attach-helper-field">
                <span>Mode</span>
                <select value={mode} onChange={(e) => setMode(e.target.value as AttachHelperRequest['mode'])}>
                  <option value="advisory">Advisory (does not block the stage)</option>
                  <option value="required">Required (must pass to finish the stage)</option>
                </select>
              </label>
              <label className="attach-helper-field">
                <span>Trigger</span>
                <select value={trigger} onChange={(e) => setTrigger(e.target.value as AttachHelperRequest['trigger'])}>
                  {HELPER_TRIGGERS.map((value) => (
                    <option key={value} value={value}>{HELPER_TRIGGER_LABELS[value]}</option>
                  ))}
                </select>
              </label>
            </div>
            {trigger === 'pre_completion' && (
              <p className="attach-helper-hint">
                Runs after the stage agent finishes its turn, before verify. A required helper that answers needs changes sends the
                work back to the stage agent; an advisory helper never blocks.
              </p>
            )}
            {trigger === 'on_message' && (
              <p className="attach-helper-hint">
                The helper waits idle until it is sent a message; each message is one turn, and the helper stays attached afterwards.
              </p>
            )}
          </>
        )}
        {error !== null && (
          <div className="attach-helper-error" role="alert">
            Attach failed: {error}
          </div>
        )}
        <div className="modal-actions">
          <button type="button" className="btn btn-cancel" onClick={onCancel}>
            Cancel
          </button>
          <button type="button" className="btn btn-send" disabled={!canSubmit} onClick={handleSubmit}>
            {submitting ? 'Attaching…' : 'Attach helper'}
          </button>
        </div>
      </div>
    </div>
  )
}

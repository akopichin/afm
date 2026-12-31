import { useRef, useState, type ReactElement } from 'react'
import { ActionCard } from './ActionCard'
import { attachAndSendMesh, genMeshRequestId, type AttachAndSendMeshRequest, type MeshAttachAndSendResult } from '../../api/mesh-client'
import { describeExecutor, describeUnavailable, executorTitle, type AssistantProfile } from '../../types/assistant-profile'
import { useUnknownCommandName } from '../../lib/executor-label'
import { useModalDialog } from '../../lib/focus-trap'

export type AttachAssistantDialogProps = {
  profileId: string
  stageId: string
  // Omitted from the request when empty, so the server picks its default.
  title?: string
  // Sent as both Instruction and FirstMessage.
  instruction: string
  mode?: 'advisory' | 'required'
  profiles: AssistantProfile[]
  stages: { id: string; title: string }[]
  // Optional: without it the depth row is omitted.
  maxDepth?: number
  // The composer passes its own to control the request's lifecycle.
  send?: (req: AttachAndSendMeshRequest) => Promise<MeshAttachAndSendResult>
  onConfirmed: (result: MeshAttachAndSendResult) => void
  onCancel: () => void
}

export function AttachAssistantDialog({
  profileId, stageId, title, instruction, mode, profiles, stages, maxDepth, send = attachAndSendMesh, onConfirmed, onCancel,
}: AttachAssistantDialogProps): ReactElement {
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const modalRef = useRef<HTMLDivElement | null>(null)
  // Minted once per preview and reused on retries, so a retry cannot create a second attach.
  const requestIdRef = useRef(genMeshRequestId('mesh-attach-preview'))

  const profile = profiles.find((p) => p.id === profileId)
  const roleTitle = profile?.title ?? profileId
  const unknownPrefix = useUnknownCommandName()
  const executor = profile === undefined ? '—' : describeExecutor(profile, unknownPrefix)
  const stageTitle = stages.find((s) => s.id === stageId)?.title ?? stageId
  const displayTitle = title !== undefined && title.trim() !== '' ? title : roleTitle
  const remainingDepth = maxDepth === undefined ? undefined : maxDepth - 1
  const atDepthLimit = remainingDepth !== undefined && remainingDepth < 0
  // Profiles are polled, so the role can vanish after being picked. The depth warning must not hide that.
  const roleAvailable = profile?.available === true
  const canAttach = roleAvailable && !atDepthLimit
  const unavailableNote =
    profile === undefined
      ? `${profileId} is no longer in the profile list.`
      : describeUnavailable([profile])

  useModalDialog(modalRef, onCancel)

  function handleConfirm(): void {
    if (submitting || !canAttach) return
    setSubmitting(true)
    setError(null)
    send({
      requestId: requestIdRef.current,
      profileId,
      scope: 'stage',
      stageId,
      ...(title !== undefined && title.trim() !== '' ? { title: title.trim() } : {}),
      ...(mode !== undefined ? { mode } : {}),
      instruction,
      firstMessage: instruction,
    })
      .then((result) => onConfirmed(result))
      .catch((err: unknown) => {
        setError(err instanceof Error ? err.message : 'request failed')
        setSubmitting(false)
      })
  }

  return (
    <div className="modal-overlay" role="dialog" aria-modal="true" aria-label="Attach helper">
      <div className="modal-content attach-assistant-dialog" ref={modalRef}>
        <ActionCard
          roleTitle={roleTitle}
          stageTitle={stageTitle}
          title={displayTitle}
          instruction={instruction}
          executor={executor}
          executorTitle={profile === undefined ? undefined : executorTitle(profile, unknownPrefix)}
          mode={mode}
          maxDepth={maxDepth}
          remainingDepth={remainingDepth}
          atDepthLimit={atDepthLimit}
        />
        {!roleAvailable && (
          <div className="attach-assistant-error" role="alert">
            Cannot attach: {unavailableNote}
          </div>
        )}
        {error !== null && (
          <div className="attach-assistant-error" role="alert">
            Attach failed: {error}
          </div>
        )}
        <div className="modal-actions">
          <button type="button" className="btn btn-cancel" onClick={onCancel}>
            Cancel
          </button>
          <button
            type="button"
            className="btn btn-send"
            disabled={submitting || !canAttach}
            onClick={handleConfirm}
          >
            {submitting ? 'Attaching…' : 'Attach and send'}
          </button>
        </div>
      </div>
    </div>
  )
}

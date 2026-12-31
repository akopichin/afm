import type { ReactElement } from 'react'

export type ChatSendButtonProps = {
  // Доступное имя и подсказка.
  label: string
  // Without it the button is icon-only.
  visibleLabel?: string
  disabled: boolean
  onClick: () => void
  paused?: boolean
  sending?: boolean
  // A disabled button cannot be focused to explain why.
  describedBy?: string
}

export function ChatSendButton({ label, visibleLabel, disabled, onClick, paused = false, sending = false, describedBy }: ChatSendButtonProps): ReactElement {
  const name = sending ? 'Sending…' : label
  return (
    <button
      type="button"
      className={`chat-send${visibleLabel !== undefined ? ' chat-send--labelled' : ''}${paused ? ' paused' : ''}`}
      aria-label={name}
      aria-busy={sending}
      aria-describedby={describedBy}
      title={name}
      disabled={disabled || sending}
      onClick={onClick}
    >
      {visibleLabel !== undefined && <span>{sending ? 'Sending…' : visibleLabel}</span>}
      <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.9" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        {visibleLabel !== undefined ? <path d="M12 20V4m-7 7 7-7 7 7" /> : (
          <><path d="M22 2 11 13" /><path d="M22 2 15 22l-4-9-9-4 20-7Z" /></>
        )}
      </svg>
    </button>
  )
}

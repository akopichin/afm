import type { ReactElement, ReactNode } from 'react'

// Shared by every chat composer. Styles: chat-composer.css.

type ComposerCardProps = {
  paused?: boolean
  children: ReactNode
}

export function ComposerCard({ paused = false, children }: ComposerCardProps): ReactElement {
  return <div className={`chat-composer-row chat-composer-card${paused ? ' paused' : ''}`}>{children}</div>
}

type ComposerRecipientsProps = {
  // "To" or "Loop".
  label?: string
  ariaLabel?: string
  className?: string
  children: ReactNode
}

export function ComposerRecipients({ label = 'To', ariaLabel = 'Recipients', className, children }: ComposerRecipientsProps): ReactElement {
  return (
    <div className={`mesh-recipients chat-composer-recipients${className !== undefined ? ` ${className}` : ''}`} role="group" aria-label={ariaLabel}>
      <span className="mesh-recipients-label">{label}</span>
      {children}
    </div>
  )
}

export function ComposerHint({ note }: { note: string }): ReactElement {
  return (
    <div className="chat-composer-hint">
      <span>{note}</span>
      <span>Enter to send · Shift+Enter for a new line</span>
    </div>
  )
}

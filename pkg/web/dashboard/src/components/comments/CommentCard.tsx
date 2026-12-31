import type { ReactElement, ReactNode } from 'react'

export type CommentContext = 'plan' | 'question' | 'file' | 'review'

// Для aria-label кнопок: label либо заголовок в нижнем регистре.
export function subjectOf(title: string, label?: string): string {
  return label ?? title.charAt(0).toLowerCase() + title.slice(1)
}

// Всегда текст, не Markdown.
export function CommentQuote({ quote }: { quote: string }): ReactElement | null {
  if (quote === '') return null
  return (
    <div className="line-comment-quote">
      <span className="line-comment-quote-src">{quote}</span>
    </div>
  )
}

export type CommentCardProps = {
  title: string
  label?: string
  caption?: string
  line?: number
  quote: string
  text: string
  draft?: boolean
  // У черновика вместо неё Draft.
  status?: string
  onEdit?: () => void
  // Без него удаление только кнопкой в actions.
  onRemove?: () => void
  actions?: ReactNode
}

export function CommentCard({
  title,
  label,
  caption,
  line,
  quote,
  text,
  draft = false,
  status,
  onEdit,
  onRemove,
  actions,
}: CommentCardProps): ReactElement {
  const subject = subjectOf(title, label)
  return (
    <div className="line-comment-form line-comment-display comment-card" data-comment-ui="" data-comment-line={line}>
      <div className="comment-display-header">
        <span className="comment-title">{title}</span>
        {draft ? <span className="comment-draft-badge">Draft</span> : status !== undefined && <span className="comment-status">{status}</span>}
        {onRemove !== undefined && (
          <button type="button" className="comment-remove" aria-label={`Remove ${subject}`} title="Remove comment" onClick={onRemove}>
            ✕
          </button>
        )}
      </div>
      {caption !== undefined && <div className="comment-caption">{caption}</div>}
      <CommentQuote quote={quote} />
      <div className="comment-text">{text}</div>
      {(onEdit !== undefined || actions !== undefined) && (
        <div className="comment-actions">
          {onEdit !== undefined && (
            <button type="button" className="btn btn-edit" data-comment-edit="" aria-label={`Edit ${subject}`} onClick={onEdit}>
              Edit
            </button>
          )}
          {actions}
        </div>
      )}
    </div>
  )
}

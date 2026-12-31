import type { ReactElement } from 'react'
import { renderMarkdownCached } from './markdown'

type MarkdownRendererProps = {
  source: string
}

// Спецобработка (секции, чекбоксы, ссылки) в markdown.ts.
export function MarkdownRenderer({ source }: MarkdownRendererProps): ReactElement {
  return <div className="md" dangerouslySetInnerHTML={{ __html: renderMarkdownCached(source) }} />
}

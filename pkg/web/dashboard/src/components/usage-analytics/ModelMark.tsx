import type { ReactElement } from 'react'
import { modelColorStyle } from '../../lib/model-colors'

// Цвет не единственный носитель смысла, рядом всегда текст.
export function ModelMark({ ordinal }: { ordinal: number | null }): ReactElement {
  return <span className="usage-model-dot" style={modelColorStyle(ordinal)} aria-hidden="true" />
}

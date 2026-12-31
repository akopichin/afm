import { codeBlockLineRanges, createMarkdownCache } from '../plan-panel/markdown'


export type Segment = { type: 'md'; text: string } | { type: 'img'; name: string }

export const MAX_FEED_IMAGES = 20

// Charset имени тот же, что у валидатора имени артефакта на бэкенде.
const MARKER_RE = /^\[AFM image: ([A-Za-z0-9._-]+)\]$/

function splitImageMarkersUncached(text: string): Segment[] {
  const lines = text.split('\n')
  const segments: Segment[] = []
  let buffer: string[] = []
  let imageCount = 0

  // Маркер внутри кода (0-based строки markdown-it) это пример, а не картинка.
  const codeRanges = codeBlockLineRanges(text)
  const isCodeLine = (i: number): boolean => codeRanges.some(([start, end]) => i >= start && i < end)

  const flush = () => {
    if (buffer.length === 0) return
    const md = buffer.join('\n')
    buffer = []
    // Пробельные разделители между маркерами не дают пустых сегментов.
    if (md.trim() !== '') segments.push({ type: 'md', text: md })
  }

  lines.forEach((line, i) => {
    if (!isCodeLine(i) && imageCount < MAX_FEED_IMAGES) {
      const m = MARKER_RE.exec(line.trim())
      if (m !== null) {
        flush()
        segments.push({ type: 'img', name: m[1]! })
        imageCount++
        return
      }
    }
    buffer.push(line)
  })

  flush()
  return segments
}

// Сообщения ленты не меняются между рендерами, поэтому разбор кешируется.
export const splitImageMarkers = createMarkdownCache(splitImageMarkersUncached, { maxEntries: 500, maxChars: 2_000_000 })

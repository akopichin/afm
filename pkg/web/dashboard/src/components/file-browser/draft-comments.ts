// Клиентский черновик: агенту уходит только как текст из renderDraftComments.
export type DraftComment = {
  root: string
  path: string
  displayPath: string
  reference: string
  line: number // 1-based
  origLineText: string // строка исходника на момент коммента
  text: string
}

// JSON.stringify: без ложных коллизий между разными (root, path).
export function draftKey(root: string, path: string, line: number): string {
  return JSON.stringify([root, path, line])
}

// displayPath у разных корней может совпадать, поэтому ключ по (root, path).
export function fileGroupKey(root: string, path: string): string {
  return JSON.stringify([root, path])
}

export type SourceDrift = {
  currentText: string | null // null: строки больше нет
  moveTo: number | null // единственная строка с этой цитатой теперь
}

// Число строк как у отображаемого: пустой файл даёт ноль.
export function rawSourceLines(content: string): string[] {
  const body = content.replace(/\n$/, '')
  return body === '' ? [] : body.split('\n')
}

// Совпавшая строка не дрейф, даже если ETag новый.
export function sourceDrift(quote: string, line: number, rawLines: string[]): SourceDrift | null {
  const current = rawLines[line - 1]
  if (current === quote) return null
  const matches = quote === '' ? [] : rawLines.flatMap((text, index) => (text === quote ? [index + 1] : []))
  return { currentText: current ?? null, moveTo: matches.length === 1 ? (matches[0] ?? null) : null }
}

let fileCommentCounter = 0

// root/path/line редактируемы (re-anchor), поэтому в ID не входят.
export function newFileCommentKey(): string {
  fileCommentCounter += 1
  return `file:${fileCommentCounter}`
}

const QUOTE_LIMIT = 160

// Режем по code point, чтобы не ломать суррогатные пары.
function boundedQuote(line: string): string {
  const chars = Array.from(line)
  return chars.length <= QUOTE_LIMIT ? line : `${chars.slice(0, QUOTE_LIMIT).join('')}…`
}

function indentText(text: string): string {
  return text
    .replace(/\r\n?/g, '\n')
    .split('\n')
    .map((line) => (line === '' ? '' : `  ${line}`))
    .join('\n')
}

function compareStrings(a: string, b: string): number {
  return a < b ? -1 : a > b ? 1 : 0
}

// Цитата как JSON-строка и отступ у текста: ни код, ни комментарий не станут заголовком или адресатом.
export function renderDraftComments(drafts: DraftComment[]): string {
  if (drafts.length === 0) return ''

  const byFile = new Map<string, DraftComment[]>()
  for (const d of drafts) {
    const key = fileGroupKey(d.root, d.path)
    byFile.set(key, [...(byFile.get(key) ?? []), d])
  }
  const files = Array.from(byFile, ([key, group]) => ({ key, group: [...group].sort((a, b) => a.line - b.line) })).sort(
    (a, b) => compareStrings(a.group[0]?.displayPath ?? '', b.group[0]?.displayPath ?? '') || compareStrings(a.key, b.key),
  )

  let out = '## File comments\n'
  for (const { group } of files) {
    const [first] = group
    if (first === undefined) continue
    out += `\n### ${first.reference}  ${JSON.stringify(first.displayPath)}\n`
    for (const d of group) {
      out += `- Line ${d.line}; source: ${JSON.stringify(boundedQuote(d.origLineText))}\n${indentText(d.text)}\n`
    }
  }
  return out
}

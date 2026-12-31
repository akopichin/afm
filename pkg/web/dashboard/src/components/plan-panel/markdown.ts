import MarkdownIt from 'markdown-it'
import Token from 'markdown-it/lib/token.mjs'

const md = new MarkdownIt({ html: false, linkify: true })

// Через renderer, чтобы работало с dangerouslySetInnerHTML без доступа к DOM.
const renderLinkOpen =
  md.renderer.rules.link_open ??
  ((tokens, idx, options, _env, self) => self.renderToken(tokens, idx, options))

md.renderer.rules.link_open = (tokens, idx, options, env, self) => {
  const token = tokens[idx]
  if (token === undefined) {
    return renderLinkOpen(tokens, idx, options, env, self)
  }

  if (token.attrIndex('target') < 0) {
    token.attrPush(['target', '_blank'])
    token.attrPush(['rel', 'noopener'])
  }

  return renderLinkOpen(tokens, idx, options, env, self)
}

// Внешняя картинка из текста агента это канал эксфильтрации: браузер тянет URL при рендере.
const renderImage =
  md.renderer.rules.image ??
  ((tokens, idx, options, _env, self) => self.renderToken(tokens, idx, options))

// false для protocol-relative и любой явной схемы.
export function isSameOriginImageSrc(src: string): boolean {
  if (src === '' || src.startsWith('//')) return false
  if (/^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(src)) return false
  return true
}

md.renderer.rules.image = (tokens, idx, options, env, self) => {
  const token = tokens[idx]
  const src = token?.attrGet('src') ?? ''
  if (!isSameOriginImageSrc(src)) {
    return escapeHtml(token?.content ?? '')
  }
  return renderImage(tokens, idx, options, env, self)
}

export type SpecialSection = {
  css: string
  icon: string
  label: string
}

const SPECIAL_SECTIONS: Record<string, SpecialSection> = {
  '## Assumptions': { css: 'plan-section-assumptions', icon: '⚠', label: 'Assumptions' },
  '## Acceptance Criteria': { css: 'plan-section-criteria', icon: '✓', label: 'Acceptance Criteria' },
}

// 0-based [start,end); маркеры картинок внутри code-блока остаются текстом.
export function codeBlockLineRanges(text: string): Array<[number, number]> {
  const ranges: Array<[number, number]> = []
  for (const token of md.parse(text, {})) {
    if ((token.type === 'fence' || token.type === 'code_block') && token.map !== null) {
      ranges.push([token.map[0], token.map[1]])
    }
  }
  return ranges
}

export function renderMarkdown(text: string): string {
  if (text.trim() === '') return ''

  return decorateCheckboxes(splitAndRender(text))
}

export function renderPlainMarkdown(text: string): string {
  if (text.trim() === '') return ''
  return md.render(text)
}

type MarkdownCacheLimits = { maxEntries: number; maxChars: number }

// LRU: порядок вставки Map это свежесть; лимит по числу записей и сумме длин входа.
export function createMarkdownCache<T = string>(render: (text: string) => T, limits: MarkdownCacheLimits): (text: string) => T {
  const entries = new Map<string, T>()
  let totalChars = 0
  return (text) => {
    const cached = entries.get(text)
    if (cached !== undefined) {
      entries.delete(text)
      entries.set(text, cached)
      return cached
    }
    const html = render(text)
    if (text.length > limits.maxChars) return html
    entries.set(text, html)
    totalChars += text.length
    for (const [oldest] of entries) {
      if (entries.size <= limits.maxEntries && totalChars <= limits.maxChars) break
      entries.delete(oldest)
      totalChars -= oldest.length
    }
    return html
  }
}

const FEED_CACHE_LIMITS = { maxEntries: 500, maxChars: 2_000_000 }
export const renderPlainMarkdownCached = createMarkdownCache(renderPlainMarkdown, FEED_CACHE_LIMITS)
export const renderMarkdownCached = createMarkdownCache(renderMarkdown, FEED_CACHE_LIMITS)

export function escapeHtml(value: string): string {
  return value.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
}

export function isSpecialSection(line: string): SpecialSection | null {
  return SPECIAL_SECTIONS[line.trim()] ?? null
}

export function isHeading2(line: string): boolean {
  return line.trim().startsWith('## ')
}

function splitAndRender(text: string): string {
  const lines = text.split('\n')

  const out: string[] = []
  let buffer: string[] = []
  let inSection = false
  let inCode = false

  const flush = () => {
    if (buffer.length > 0) {
      out.push(md.render(buffer.join('\n')))
      buffer = []
    }
  }

  for (const line of lines) {
    if (line.trim().startsWith('```')) {
      inCode = !inCode
      buffer.push(line)
      continue
    }

    if (inCode) {
      buffer.push(line)
      continue
    }

    const section = SPECIAL_SECTIONS[line.trim()]
    if (section !== undefined) {
      flush()
      if (inSection) out.push('</div></div>')
      out.push(
        `<div class="plan-section-wrapper ${section.css}">` +
          `<h2 class="section-header">${section.icon} ${section.label}</h2>` +
          `<div class="plan-section-body">`,
      )
      inSection = true
      continue
    }

    if (inSection && isHeading2(line)) {
      flush()
      out.push('</div></div>')
      inSection = false
    }

    buffer.push(line)
  }

  flush()
  if (inSection) out.push('</div></div>')

  return out.join('')
}

function decorateCheckboxes(html: string): string {
  return html
    .replace(/\[x\]/g, '<span class="cb cb-done">&#10003;</span>')
    .replace(/\[ \]/g, '<span class="cb cb-open">&#9744;</span>')
}

// Отдельный экземпляр: правила fence и чекбоксов не влияют на остальные рендеры.
const anchoredMd = new MarkdownIt({ html: false, linkify: true })

// Те же правила безопасности, что у общего `md`: target/rel у внешних ссылок, без внешних картинок.
const anchoredLinkOpen =
  anchoredMd.renderer.rules.link_open ??
  ((tokens, idx, options, _env, self) => self.renderToken(tokens, idx, options))

anchoredMd.renderer.rules.link_open = (tokens, idx, options, env, self) => {
  const token = tokens[idx]
  if (token === undefined) {
    return anchoredLinkOpen(tokens, idx, options, env, self)
  }
  if (token.attrIndex('target') < 0) {
    token.attrPush(['target', '_blank'])
    token.attrPush(['rel', 'noopener'])
  }
  return anchoredLinkOpen(tokens, idx, options, env, self)
}

const anchoredImage =
  anchoredMd.renderer.rules.image ??
  ((tokens, idx, options, _env, self) => self.renderToken(tokens, idx, options))

anchoredMd.renderer.rules.image = (tokens, idx, options, env, self) => {
  const token = tokens[idx]
  const src = token?.attrGet('src') ?? ''
  if (!isSameOriginImageSrc(src)) {
    return escapeHtml(token?.content ?? '')
  }
  return anchoredImage(tokens, idx, options, env, self)
}

// Замена `[x]`/`[ ]` идёт в уже безопасном результате штатного рендерера.
const anchoredText =
  anchoredMd.renderer.rules.text ??
  ((tokens, idx) => escapeHtml(tokens[idx]?.content ?? ''))

anchoredMd.renderer.rules.text = (tokens, idx, options, env, self) => {
  return anchoredText(tokens, idx, options, env, self)
    .replace(/\[x\]/g, '<span class="cb cb-done">&#10003;</span>')
    .replace(/\[ \]/g, '<span class="cb cb-open">&#9744;</span>')
}

type AnchoredToken = ReturnType<typeof anchoredMd.parse>[number]

// Каждая строка кода получает свой якорь для комментария. escapedBody уже экранирован штатным рендерером.
function wrapCodeLines(escapedBody: string, codeLines: Array<number | null>): string {
  if (codeLines.length === 0) return ''
  const lines = escapedBody.split('\n')
  if (escapedBody.endsWith('\n')) lines.pop()
  return lines
    .map((line, i) => {
      const dataLine = codeLines[i] ?? null
      return dataLine === null
        ? `<span class="md-code-line">${line}</span>`
        : `<span class="md-code-line" ${anchorAttrString(dataLine)}>${line}</span>`
    })
    .join('')
}

function fenceMarkerRow(line: number, sourceLines: string[]): string {
  const source = escapeHtml((sourceLines[line - 1] ?? '').trim())
  return `<span class="md-code-line md-fence-line" ${anchorAttrString(line)}>${source}</span>`
}

// token.info и token.content напрямую не конкатенировать: XSS.
function wrapFenceRule(defaultRule: NonNullable<typeof anchoredMd.renderer.rules.fence>) {
  return (
    tokens: Parameters<typeof defaultRule>[0],
    idx: number,
    options: Parameters<typeof defaultRule>[2],
    env: unknown,
    self: Parameters<typeof defaultRule>[4],
  ): string => {
    const meta = tokens[idx]?.meta as CodeMeta | undefined
    const rendered = defaultRule(tokens, idx, options, env as never, self)
    if (meta === undefined) return rendered
    const { sourceLines } = env as AnchoredEnv
    const openRow = meta.dataLine === undefined ? '' : fenceMarkerRow(meta.dataLine, sourceLines)
    const closeRow = meta.closeLine === undefined ? '' : fenceMarkerRow(meta.closeLine, sourceLines)
    return rendered.replace(
      /(<code[^>]*>)([\s\S]*)(<\/code>)/,
      (_match, open: string, body: string, close: string) => open + openRow + wrapCodeLines(body, meta.codeLines) + closeRow + close,
    )
  }
}

const defaultFence =
  anchoredMd.renderer.rules.fence ??
  ((tokens, idx, options, _env, self) => self.renderToken(tokens, idx, options))
anchoredMd.renderer.rules.fence = wrapFenceRule(defaultFence)

const defaultCodeBlock =
  anchoredMd.renderer.rules.code_block ??
  ((tokens, idx, options, _env, self) => self.renderToken(tokens, idx, options))
anchoredMd.renderer.rules.code_block = wrapFenceRule(defaultCodeBlock)

// Разделитель таблицы (|---|---|) не имеет собственного элемента: даём ему тонкую строку в конце thead.
const defaultTheadClose =
  anchoredMd.renderer.rules.thead_close ??
  ((tokens, idx, options, _env, self) => self.renderToken(tokens, idx, options))

anchoredMd.renderer.rules.thead_close = (tokens, idx, options, env, self) => {
  const meta = tokens[idx]?.meta as TableRuleMeta | undefined
  const rule =
    meta === undefined
      ? ''
      : `<tr class="md-table-rule" ${anchorAttrString(meta.ruleLine)}><td colspan="${meta.columns}" data-row-line="${meta.ruleLine}"></td></tr>\n`
  return rule + defaultTheadClose(tokens, idx, options, env, self)
}

// gap: строка вне блоков (пустая, определение ссылки).
export type Block = { startLine: number; endLineExclusive: number; html: string; gap?: true }

// 'special': спец-секция плана с вырезанным заголовком.
export type Section = { kind: 'plain' | 'special'; special?: SpecialSection; blocks: Block[] }

// Исходные строки нужны правилу fence, чтобы показать строки-маркеры ```.
type AnchoredEnv = { sourceLines: string[] }

// 1-based; null: строка занята другим якорем.
type CodeMeta = { dataLine?: number; codeLines: Array<number | null>; closeLine?: number }
type TableRuleMeta = { ruleLine: number; columns: number }

// React этими атрибутами не владеет: их навешивает и снимает императивный слой.
function anchorAttrPairs(line: number): Array<[string, string]> {
  return [
    ['data-line', String(line)],
    ['tabindex', '-1'],
    ['aria-keyshortcuts', 'Enter'],
    ['aria-description', `Press Enter to comment on line ${line}`],
  ]
}

function anchorAttrString(line: number): string {
  return anchorAttrPairs(line)
    .map(([k, v]) => `${k}="${v}"`)
    .join(' ')
}

// <span>, а не <div>: строка может оказаться внутри <p>/<h1>.
function lineRowHtml(line: number, source: string): string {
  const blank = source.trim() === ''
  return (
    `<span class="md-line-row${blank ? ' md-line-blank' : ''}" ${anchorAttrString(line)}>` +
    `<span class="md-line-src">${escapeHtml(source)}</span></span>`
  )
}

function numberOnlyRowHtml(line: number): string {
  return `<span class="md-line-row" ${anchorAttrString(line)}></span>`
}

// Кандидаты якорей: open-токены под-элементов + self-closing hr и fence. Строки code_block якорятся построчно.
const OPEN_ANCHOR_CANDIDATES = new Set([
  'heading_open',
  'paragraph_open',
  'list_item_open',
  'blockquote_open',
  'tr_open',
])
const SELF_ANCHOR_CANDIDATES = new Set(['hr', 'fence'])

function isAnchorCandidate(token: AnchoredToken): boolean {
  if (token.map === null) return false
  if (OPEN_ANCHOR_CANDIDATES.has(token.type)) return token.nesting === 1 && !token.hidden
  if (SELF_ANCHOR_CANDIDATES.has(token.type)) return token.nesting === 0
  return false
}

// Вложенные кандидаты на других строках это самостоятельные якоря; занятые пишутся в covered (0-based).
function annotateBlockStarts(tokens: AnchoredToken[], covered: Set<number>): void {
  const bestByLine = new Map<number, number>()

  for (let i = 0; i < tokens.length; i++) {
    const token = tokens[i]
    if (token === undefined || !isAnchorCandidate(token)) continue
    const line = (token.map as [number, number])[0]
    const current = bestByLine.get(line)
    // Строгое `<`: при равном level остаётся первый.
    if (current === undefined || token.level < tokens[current]!.level) {
      bestByLine.set(line, i)
    }
  }

  for (const [line, idx] of bestByLine) {
    const token = tokens[idx]!
    const dataLine = line + 1
    covered.add(line)
    if (token.type === 'fence') {
      token.meta = { ...(token.meta ?? {}), dataLine }
    } else {
      for (const [k, v] of anchorAttrPairs(dataLine)) token.attrSet(k, v)
    }
  }
}

function contentLineCount(content: string): number {
  if (content === '') return 0
  return content.split('\n').length - (content.endsWith('\n') ? 1 : 0)
}

function annotateCodeLines(tokens: AnchoredToken[], covered: Set<number>): void {
  for (const token of tokens) {
    if ((token.type !== 'fence' && token.type !== 'code_block') || token.map === null) continue
    const [start, end] = token.map
    const first = token.type === 'fence' ? start + 1 : start
    const count = contentLineCount(token.content)
    const codeLines = Array.from({ length: count }, (_, i): number | null => {
      if (covered.has(first + i)) return null
      covered.add(first + i)
      return first + i + 1
    })
    const closeIndex = end - 1
    const closed = token.type === 'fence' && end - start === count + 2 && !covered.has(closeIndex)
    if (closed) covered.add(closeIndex)
    token.meta = { ...(token.meta ?? {}), codeLines, ...(closed ? { closeLine: end } : {}) }
  }
}

// <td> не видит data-line у <tr>, поэтому номер дублируется на первой ячейке для CSS.
function annotateTableRowPlates(tokens: AnchoredToken[]): void {
  let rowLine: string | null = null
  for (const token of tokens) {
    if (token.type === 'tr_open') {
      rowLine = token.attrGet('data-line')
    } else if (rowLine !== null && (token.type === 'th_open' || token.type === 'td_open')) {
      token.attrSet('data-row-line', rowLine)
      rowLine = null
    }
  }
}

function annotateTableRules(tokens: AnchoredToken[], covered: Set<number>): void {
  let headStart: number | null = null
  let columns = 0
  for (const token of tokens) {
    if (token.type === 'thead_open' && token.map !== null) {
      headStart = token.map[0]
      columns = 0
    } else if (token.type === 'th_open') {
      columns++
    } else if (token.type === 'thead_close' && headStart !== null && !covered.has(headStart + 1)) {
      covered.add(headStart + 1)
      token.meta = { ruleLine: headStart + 2, columns } satisfies TableRuleMeta
      headStart = null
    }
  }
}

function htmlInline(content: string): AnchoredToken {
  const token = new Token('html_inline', '', 0)
  token.content = content
  return token
}

const isLineBreak = (token: AnchoredToken): boolean => token.type === 'softbreak' || token.type === 'hardbreak'

const FIRST_LINE_OPEN = '<span class="md-first-line">'

// Тогда значок комментария не поставить в конец элемента: первая строка получает свою обёртку.
function hasBlocksAfterText(tokens: AnchoredToken[], index: number): boolean {
  const opener = tokens[index - 2]
  const paragraph = tokens[index - 1]
  if (paragraph?.type !== 'paragraph_open') return false
  if (opener?.type === 'blockquote_open') return true
  if (opener?.type !== 'list_item_open') return false
  if (!paragraph.hidden || tokens[index + 2]?.type !== 'list_item_close') return true
  return (opener.map?.[1] ?? 0) > (paragraph.map?.[1] ?? 0)
}

// Если переносов меньше строк (многострочный code-span), текст не трогаем: пустые якоря с номером.
function annotateContinuationLines(tokens: AnchoredToken[], covered: Set<number>): void {
  tokens.forEach((token, index) => {
    if (token.type !== 'inline' || token.map === null || token.children === null) return
    const [start, end] = token.map
    if (end - start < 2) {
      if (hasBlocksAfterText(tokens, index)) token.children = [htmlInline(FIRST_LINE_OPEN), ...token.children, htmlInline('</span>')]
      return
    }
    const breaks = token.children.filter(isLineBreak).length
    if (breaks !== end - start - 1) {
      for (let line = start + 1; line < end; line++) {
        if (covered.has(line)) continue
        covered.add(line)
        token.children.push(htmlInline(numberOnlyRowHtml(line + 1)))
      }
      return
    }
    if (Array.from({ length: breaks }, (_, i) => start + i + 1).some((line) => covered.has(line))) return

    const children: AnchoredToken[] = [htmlInline(FIRST_LINE_OPEN)]
    const openTags: AnchoredToken[] = []
    let line = start
    for (const child of token.children) {
      if (!isLineBreak(child)) {
        children.push(child)
        if (child.nesting === 1) openTags.push(child)
        else if (child.nesting === -1) openTags.pop()
        continue
      }
      for (const open of [...openTags].reverse()) children.push(htmlInline(`</${open.tag}>`))
      children.push(htmlInline('</span>'))
      // Строки уже блоки: <br> дал бы лишнюю пустую строку.
      children.push(child.type === 'hardbreak' ? htmlInline('\n') : child)
      line++
      covered.add(line)
      children.push(htmlInline(`<span class="md-cont-line" ${anchorAttrString(line + 1)}>`), ...openTags)
    }
    children.push(htmlInline('</span>'))
    token.children = children
  })
}

function rowToken(line: number, level: number, sourceLines: string[]): AnchoredToken {
  const token = new Token('html_block', '', 0)
  token.content = lineRowHtml(line + 1, sourceLines[line] ?? '')
  token.map = [line, line + 1]
  token.level = level
  token.meta = { row: true }
  return token
}

// Пустые, определения ссылок и подчёркивание setext идут заглушками в самый внутренний контейнер.
function insertUncoveredRows(tokens: AnchoredToken[], covered: Set<number>, sourceLines: string[], lineCount: number): AnchoredToken[] {
  const pending: number[] = []
  for (let line = 0; line < lineCount; line++) if (!covered.has(line)) pending.push(line)

  const out: AnchoredToken[] = []
  const open: AnchoredToken[] = []
  let next = 0
  const flushBefore = (limit: number): void => {
    while (next < pending.length && pending[next]! < limit) {
      out.push(rowToken(pending[next]!, open.length, sourceLines))
      next++
    }
  }

  for (const token of tokens) {
    if (token.type !== 'inline') {
      if (token.nesting === -1) {
        const opener = open.pop()
        if (opener?.map) flushBefore(opener.map[1])
      } else if (token.map !== null) {
        flushBefore(token.map[0])
      }
    }
    out.push(token)
    if (token.nesting === 1) open.push(token)
  }
  flushBefore(Infinity)
  return out
}

// Блок не рвём: без heading_open остались бы висячие inline и heading_close.
type TopBlockRange = { open: number; closeExclusive: number; map: [number, number] }

function topBlockRanges(tokens: ReturnType<typeof anchoredMd.parse>): TopBlockRange[] {
  const ranges: TopBlockRange[] = []
  let i = 0
  while (i < tokens.length) {
    const token = tokens[i]
    if (token === undefined || token.level !== 0) {
      i++
      continue
    }
    if (token.nesting === 1) {
      let j = i + 1
      while (j < tokens.length && !(tokens[j]!.level === 0 && tokens[j]!.nesting === -1)) j++
      if (token.map !== null) ranges.push({ open: i, closeExclusive: j + 1, map: token.map })
      i = j + 1
    } else if (token.nesting === 0) {
      if (token.map !== null) ranges.push({ open: i, closeExclusive: i + 1, map: token.map })
      i++
    } else {
      i++
    }
  }
  return ranges
}

// Один парс всего текста, чтобы token.map были глобальными: у каждой строки ровно один data-line.
export function renderAnchoredSections(
  text: string,
  opts: { specialSections: boolean },
): Section[] {
  if (text.trim() === '') return []

  const lines = text.split('\n')
  const lineCount = text.endsWith('\n') ? lines.length - 1 : lines.length
  const env: AnchoredEnv = { sourceLines: lines }
  const parsed = anchoredMd.parse(text, env)

  const covered = new Set<number>()
  annotateBlockStarts(parsed, covered)
  annotateTableRowPlates(parsed)
  annotateCodeLines(parsed, covered)
  annotateTableRules(parsed, covered)
  annotateContinuationLines(parsed, covered)
  const tokens = insertUncoveredRows(parsed, covered, lines, lineCount)

  const renderBlockRange = (range: TopBlockRange): Block => {
    const slice = tokens.slice(range.open, range.closeExclusive)
    const isRow = tokens[range.open]?.meta?.row === true
    return {
      startLine: range.map[0] + 1,
      endLineExclusive: range.map[1] + 1,
      html: anchoredMd.renderer.render(slice, anchoredMd.options, env),
      ...(isRow ? { gap: true as const } : {}),
    }
  }

  const ranges = topBlockRanges(tokens)

  if (!opts.specialSections) {
    return [{ kind: 'plain', blocks: ranges.map(renderBlockRange) }]
  }

  const sections: Section[] = []
  let current: Section = { kind: 'plain', blocks: [] }

  const pushCurrent = () => {
    // 'special' сохраняем и без блоков: заголовок и обёртка должны отрисоваться.
    if (current.kind === 'special' || current.blocks.length > 0) sections.push(current)
  }

  for (const range of ranges) {
    const rawLine = lines[range.map[0]] ?? ''
    const special = isSpecialSection(rawLine)
    if (special !== null) {
      // Heading спец-секции вырезается; его строка остаётся комментируемой заглушкой.
      pushCurrent()
      current = { kind: 'special', special, blocks: [] }
      for (let line = range.map[0]; line < range.map[1]; line++) {
        const row = rowToken(line, 0, lines)
        current.blocks.push({
          startLine: line + 1,
          endLineExclusive: line + 2,
          html: anchoredMd.renderer.render([row], anchoredMd.options, env),
          gap: true,
        })
      }
      continue
    }
    // Спец-секцию закрывает следующий H2 любого вида.
    if (current.kind === 'special' && isHeading2(rawLine)) {
      pushCurrent()
      current = { kind: 'plain', blocks: [] }
    }
    current.blocks.push(renderBlockRange(range))
  }
  pushCurrent()

  return sections
}

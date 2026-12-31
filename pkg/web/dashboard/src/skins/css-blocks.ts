// Reads what skin CSS rules declare, without the browser cascade.

export type Block = { prelude: string; body: string }
export type Rule = { media: string; selectors: string[]; body: string }

// An at-rule keeps its raw body so it can be parsed again.
export function blocks(css: string): Block[] {
  const source = css.replace(/\/\*[\s\S]*?\*\//g, '')
  const found: Block[] = []
  let depth = 0
  let start = 0
  let bodyStart = 0
  for (let i = 0; i < source.length; i++) {
    if (source[i] === '{') {
      if (depth === 0) bodyStart = i + 1
      depth++
    } else if (source[i] === '}') {
      depth--
      if (depth === 0) {
        found.push({ prelude: source.slice(start, bodyStart - 1).trim(), body: source.slice(bodyStart, i) })
        start = i + 1
      }
    }
  }
  return found
}

const selectorsOf = (prelude: string): string[] => prelude.split(',').map((s) => s.replace(/\s+/g, ' ').trim())

// A later declaration wins.
export function valueOf(body: string, property: string): string | undefined {
  let value: string | undefined
  for (const declaration of body.split(';')) {
    const colon = declaration.indexOf(':')
    if (colon > 0 && declaration.slice(0, colon).trim() === property) value = declaration.slice(colon + 1).trim()
  }
  return value
}

// Exact top-level selector; the last declaring rule wins.
export function declared(css: string, selector: string, property: string): string | undefined {
  let value: string | undefined
  for (const { prelude, body } of blocks(css)) {
    if (prelude.startsWith('@') || !selectorsOf(prelude).includes(selector)) continue
    value = valueOf(body, property) ?? value
  }
  return value
}

export const media = (css: string, query: string): string =>
  blocks(css)
    .filter((b) => b.prelude === `@media ${query}`)
    .map((b) => b.body)
    .join('\n')

// query '' at the top level.
export function rules(css: string, query = ''): Rule[] {
  return blocks(css).flatMap(({ prelude, body }) => {
    if (prelude.startsWith('@media')) return rules(body, prelude.slice('@media'.length).trim())
    if (prelude.startsWith('@')) return []
    return [{ media: query, selectors: selectorsOf(prelude), body }]
  })
}

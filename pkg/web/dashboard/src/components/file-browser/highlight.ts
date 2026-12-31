import hljs from 'highlight.js/lib/core'
import bash from 'highlight.js/lib/languages/bash'
import go from 'highlight.js/lib/languages/go'
import javascript from 'highlight.js/lib/languages/javascript'
import markdown from 'highlight.js/lib/languages/markdown'
import python from 'highlight.js/lib/languages/python'
import typescript from 'highlight.js/lib/languages/typescript'
import yaml from 'highlight.js/lib/languages/yaml'

hljs.registerLanguage('go', go)
hljs.registerLanguage('typescript', typescript)
hljs.registerLanguage('javascript', javascript)
hljs.registerLanguage('python', python)
hljs.registerLanguage('yaml', yaml)
hljs.registerLanguage('markdown', markdown)
hljs.registerLanguage('bash', bash)

export function escapeHtml(source: string): string {
  return source.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
}

export function highlight(language: string, source: string): string {
  if (language === 'plain' || !hljs.getLanguage(language)) {
    return escapeHtml(source)
  }
  return hljs.highlight(source, { language }).value
}

export function splitHighlightedLines(html: string, source: string): string[] {
  // Same line count as the backend: one trailing newline trimmed, an empty file has 0 lines.
  if (source === '') return []
  // A source of only "\n" is 0 lines.
  const trimmed = source.endsWith('\n') ? source.slice(0, -1) : source
  if (trimmed === '') return []
  const rawLines = html.split('\n')
  if (source.endsWith('\n')) rawLines.pop()
  const openTags: string[] = []
  const tagRe = /<span class="[^"]*">|<\/span>/g

  return rawLines.map((rawLine) => {
    let line = openTags.join('')
    let lastIndex = 0
    tagRe.lastIndex = 0
    let match: RegExpExecArray | null
    while ((match = tagRe.exec(rawLine)) !== null) {
      line += rawLine.slice(lastIndex, match.index) + match[0]
      lastIndex = match.index + match[0].length
      if (match[0] === '</span>') {
        openTags.pop()
      } else {
        openTags.push(match[0])
      }
    }
    line += rawLine.slice(lastIndex)
    line += '</span>'.repeat(openTags.length)
    return line
  })
}

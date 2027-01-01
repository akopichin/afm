import { describe, expect, test } from 'vitest'
import { escapeHtml, highlight, splitHighlightedLines } from './highlight'

describe('highlight', () => {
  test('highlights yaml', () => {
    const html = highlight('yaml', 'name: build')
    expect(html).toContain('hljs-attr')
  })

  test('highlights markdown', () => {
    const html = highlight('markdown', '# Title')
    expect(html).toContain('hljs-section')
  })

  test('highlights bash', () => {
    const html = highlight('bash', 'echo "$HOME"')
    expect(html).toContain('hljs-built_in')
  })

  test('falls back to escaped plain text for language "plain"', () => {
    const html = highlight('plain', '<b>hi</b>')
    expect(html).toBe('&lt;b&gt;hi&lt;/b&gt;')
  })

  test('falls back to escaped plain text for an unregistered language', () => {
    const html = highlight('rust', 'fn main() {}')
    expect(html).toBe(escapeHtml('fn main() {}'))
  })

  test('escapeHtml escapes &, <, >', () => {
    expect(escapeHtml('a & b < c > d')).toBe('a &amp; b &lt; c &gt; d')
  })
})

describe('splitHighlightedLines', () => {
  test('splits plain (no-tag) HTML one entry per line', () => {
    expect(splitHighlightedLines('a\nb\nc', 'a\nb\nc')).toEqual(['a', 'b', 'c'])
  })

  test('a span fully contained in one line stays on that line only', () => {
    const html = 'x<span class="hljs-keyword">go</span>y\nplain'
    expect(splitHighlightedLines(html, 'xgoy\nplain')).toEqual(['x<span class="hljs-keyword">go</span>y', 'plain'])
  })

  test('re-balances a span that spans multiple lines so every line is self-contained', () => {
    const html = 'a<span class="hljs-comment">/*\nmulti\nline*/</span>b'
    expect(splitHighlightedLines(html, 'a/*\nmulti\nline*/b')).toEqual([
      'a<span class="hljs-comment">/*</span>',
      '<span class="hljs-comment">multi</span>',
      '<span class="hljs-comment">line*/</span>b',
    ])
  })

  // Matches the backend's note validation line count.
  test('drops the phantom trailing line for a file ending in a newline', () => {
    expect(splitHighlightedLines('a\nb\n', 'a\nb\n')).toEqual(['a', 'b'])
  })

  test('an empty file has zero lines (matches the backend)', () => {
    expect(splitHighlightedLines('', '')).toEqual([])
  })

  // The trailing-line decision comes from the source, not the HTML.
  test('multi-line token with a trailing source newline yields one line, not two', () => {
    const html = '<span class="hljs-comment">/* hi\n</span>'
    expect(splitHighlightedLines(html, '/* hi\n')).toEqual(['<span class="hljs-comment">/* hi</span>'])
  })

  test('a source of only a newline has zero lines', () => {
    expect(splitHighlightedLines('\n', '\n')).toEqual([])
  })
})

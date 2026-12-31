import { describe, it, expect } from 'vitest'
import runMetricsCss from '../../../skins/base/run-metrics.css?raw'

// Braces are balanced to get past nested rules. jsdom does not evaluate @media, so the stylesheet is read.
function extractMediaBlock(css: string, query: string): string {
  const start = css.indexOf(`@media (${query})`)
  if (start === -1) return ''
  const openBrace = css.indexOf('{', start)
  if (openBrace === -1) return ''
  let depth = 0
  for (let i = openBrace; i < css.length; i++) {
    if (css[i] === '{') depth++
    else if (css[i] === '}') {
      depth -= 1
      if (depth === 0) return css.slice(openBrace + 1, i)
    }
  }
  return ''
}

// At 900px metrics wrap instead of hiding behind the "..." popover.
describe('run-metrics.css narrow-viewport contract (T7.6)', () => {
  const narrow = extractMediaBlock(runMetricsCss, 'max-width: 900px')

  it('has a narrow-viewport (900px) block', () => {
    expect(narrow).not.toBe('')
  })

  it('wraps the metrics bar instead of hiding metrics', () => {
    expect(narrow).toMatch(/flex-wrap:\s*wrap/)
  })

  it('does not hide the metrics bar or any individual tile at the narrow breakpoint', () => {
    expect(narrow).not.toMatch(/\.run-metrics\s*>\s*\.metric\s*\{[^}]*display:\s*none/)
    expect(narrow).not.toMatch(/data-metric="(idle|backoff|tokens|cost)"[^{]*\{[^}]*display:\s*none/)
  })

  it('does not hide the metric labels at the narrow breakpoint (Started/Elapsed/... stay named)', () => {
    expect(narrow).not.toMatch(/\.metric-label\s*\{[^}]*display:\s*none/)
  })

  it('the medium tiers above 900px still fold secondary metrics behind "..." (unchanged design)', () => {
    const medium = extractMediaBlock(runMetricsCss, 'max-width: 1279px')
    expect(medium).toMatch(/data-metric="idle"/)
    expect(medium).toMatch(/display:\s*none/)
  })
})

// On a phone Started and Backoff fold behind the "⋯" popover.
describe('run-metrics.css phone contract (F7)', () => {
  const phone = extractMediaBlock(runMetricsCss, 'max-width: 600px')

  it('has a phone (600px) block', () => {
    expect(phone).not.toBe('')
  })

  it('keeps one row instead of wrapping', () => {
    expect(phone).toMatch(/flex-wrap:\s*nowrap/)
  })

  it('folds only Started and Backoff', () => {
    expect(phone).toMatch(/data-metric="started"\][^{]*,\s*\n?\s*\.run-metrics\s*>\s*\.metric\[data-metric="backoff"\]\s*\{\s*display:\s*none/)
    expect(phone).not.toMatch(/data-metric="(elapsed|idle|tokens|cost)"[^{]*\{[^}]*display:\s*none/)
  })

  it('centers the tiles so the 44px tappable ones share a line with Elapsed/Idle', () => {
    expect(phone).toMatch(/\.run-metrics > \.metric \{[^}]*align-items:\s*center/)
    expect(phone).not.toMatch(/\.run-metrics > \.metric \{[^}]*align-items:\s*baseline/)
  })

  it('shows the "⋯" button as a borderless 44px touch target', () => {
    expect(phone).toMatch(/\.metrics-more\s*\{[^}]*border-color:\s*transparent/)
    expect(phone).toMatch(/\.metrics-more\s*\{[^}]*display:\s*inline-flex[^}]*width:\s*44px[^}]*height:\s*44px/)
  })
})

// Without icons the label is the only name a metric has.
describe('run-metrics.css labels', () => {
  it('never hides the metric labels in the medium tier', () => {
    expect(extractMediaBlock(runMetricsCss, 'max-width: 1279px')).not.toMatch(/\.metric-label\s*\{[^}]*display:\s*none/)
  })
})

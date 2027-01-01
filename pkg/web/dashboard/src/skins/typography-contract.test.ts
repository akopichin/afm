import { describe, it, expect } from 'vitest'
import headerCss from '../../skins/base/header.css?raw'
import layoutCss from '../../skins/base/layout.css?raw'
import stagesListCss from '../../skins/base/stages-list.css?raw'
import feedWorkspaceCss from '../../skins/base/feed-workspace.css?raw'
import meshCss from '../../skins/base/mesh.css?raw'
import chatComposerCss from '../../public/chat-composer.css?raw'
import gogaCss from '../../skins/goga/index.css?raw'
import { declared, media } from './css-blocks'

// Sizes come from min-height and padding, never a fixed height, so wrapped text can grow.

describe('typography contract — run header', () => {
  it('on a phone wraps an 18px run name beside a 28px logo', () => {
    const phone = media(headerCss, '(max-width: 600px)')
    expect(declared(phone, '.gh-flow-name', 'font-size')).toBe('18px')
    expect(declared(phone, '.gh-flow-name', 'white-space')).toBe('normal')
    expect(declared(phone, '.gh-mark', 'width')).toBe('28px')
    expect(declared(media(gogaCss, '(max-width: 600px)'), '.gh-mark', 'width')).toBe('22px')
  })
  it('on a phone a long run name takes at most two lines so the Feed keeps its height', () => {
    const phone = media(headerCss, '(max-width: 600px)')
    expect(declared(phone, '.gh-flow-name', '-webkit-line-clamp')).toBe('2')
    expect(declared(phone, '.gh-flow-name', 'line-clamp')).toBe('2')
    expect(declared(phone, '.gh-flow-name', 'overflow')).toBe('hidden')
  })
})

describe('typography contract — headings share one 16/24/600 style', () => {
  const heading = (css: string, selector: string): string[] =>
    ['font-size', 'line-height', 'font-weight'].map((property) => declared(css, selector, property) ?? 'unset')

  it.each([
    ['Stages', stagesListCss, '#stages-panel h2'],
    ['workspace tab', layoutCss, '.workspace-tab'],
    ['run conversations tab', layoutCss, '.run-conversations-toggle'],
    ['People', meshCss, '.team-roster-title'],
  ])('%s is 16px / 24px / 600', (_name, css, selector) => {
    expect(heading(css, selector)).toEqual(['16px', '24px', '600'])
  })

  it('an active tab keeps the same weight, so switching tabs does not shift the strip', () => {
    expect(declared(layoutCss, '.workspace-tab.active', 'font-weight')).toBeUndefined()
  })
})

describe('typography contract — compact service areas', () => {
  it.each([
    ['run header', headerCss, '.global-header'],
    ['workspace tabs', layoutCss, '.workspace-tabs'],
    ['stage bar', layoutCss, '.workspace-header'],
    ['filters', feedWorkspaceCss, '.feed-filter-row'],
    ['feed composer', feedWorkspaceCss, '.feed-composer'],
  ])('%s has no fixed height', (_name, css, selector) => {
    expect(declared(css, selector, 'height')).toBeUndefined()
  })
})

describe('typography contract — Feed and composer text', () => {
  it('the composer input is 15px, 16px on a phone (no iOS zoom)', () => {
    expect(declared(chatComposerCss, '.chat-composer-card .chat-composer-input', 'font-size')).toBe('15px')
    expect(declared(media(chatComposerCss, '(max-width: 600px)'), '.chat-composer-card .chat-composer-input', 'font-size')).toBe('16px')
  })
})

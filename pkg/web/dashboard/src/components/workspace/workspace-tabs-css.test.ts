import { describe, it, expect } from 'vitest'
import layoutCss from '../../../skins/base/layout.css?raw'

// Tabs have no icon-only fallback, so no breakpoint may hide .workspace-tab-label.
describe('layout.css workspace-tab-label narrow-viewport contract (T7.6)', () => {
  it('never collapses a tab label behind display:none at any breakpoint', () => {
    expect(layoutCss).not.toMatch(/\.workspace-tab-label\s*\{[^}]*display:\s*none/)
  })

  it('lets the tab strip scroll horizontally instead of shrinking labels away', () => {
    expect(layoutCss).toMatch(/\.workspace-topbar \.workspace-tabs\s*\{[^}]*overflow-x:\s*auto/)
  })
})

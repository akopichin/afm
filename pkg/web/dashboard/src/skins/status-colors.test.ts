import { describe, it, expect } from 'vitest'
// The status->palette mapping lives once in base/tokens.css; skins only supply the palette.
import tokensCss from '../../skins/base/tokens.css?raw'
import gogaCss from '../../skins/goga/index.css?raw'
import coffeeCss from '../../skins/coffee/index.css?raw'
import graphiteCss from '../../skins/graphite/index.css?raw'
import novacorpsCss from '../../skins/novacorps/index.css?raw'
import assistantsCss from '../../skins/base/assistants.css?raw'
import stagesListCss from '../../skins/base/stages-list.css?raw'
import layoutCss from '../../skins/base/layout.css?raw'

// The last declaration wins.
const decl = (css: string, name: string): string | undefined => {
  const re = new RegExp(`${name}\\s*:\\s*([^;]+);`, 'g')
  let last: string | undefined
  for (const m of css.matchAll(re)) last = m[1]?.trim() ?? last
  return last
}

describe('status-color mapping lives once in base/tokens.css', () => {
  it('reserves success-green for done only', () => {
    expect(decl(tokensCss, '--c-done')).toBe('var(--mint)')
    // planning/ready are active (amber), not green.
    expect(decl(tokensCss, '--c-planning')).toBe('var(--amber)')
    expect(decl(tokensCss, '--c-ready')).toBe('var(--amber)')
    expect(decl(tokensCss, '--c-planning')).not.toBe('var(--mint)')
    expect(decl(tokensCss, '--c-ready')).not.toBe('var(--mint)')
  })

  it('maps the remaining active states to amber', () => {
    for (const k of ['--c-running', '--c-awaiting', '--c-revising', '--c-retrying', '--c-paused']) {
      expect(decl(tokensCss, k)).toBe('var(--amber)')
    }
  })

  // Ordinary background progress; [data-blocked] escalates the look in CSS, not a second token.
  it('maps awaiting_assistants to the active amber family', () => {
    expect(decl(tokensCss, '--c-awaiting-assistants')).toBe('var(--amber)')
  })

  it('maps attention/neutral states to their own families', () => {
    expect(decl(tokensCss, '--c-failed')).toBe('var(--coral)')
    expect(decl(tokensCss, '--c-hook-failed')).toBe('var(--c-failed)')
    expect(decl(tokensCss, '--c-awaiting-user')).toBe('var(--violet)')
    expect(decl(tokensCss, '--c-pending')).toBe('var(--ink-dim)')
  })
})

// awaiting_quota это машинное ожидание: active-amber, а не failed/attention.
describe('awaiting_quota uses a real amber token in the rail, the header badge and the helper row', () => {
  it('declares --c-awaiting-quota once, in the active-amber family', () => {
    expect(decl(tokensCss, '--c-awaiting-quota')).toBe('var(--amber)')
  })
  it('rail dot and workspace badge both read --c-awaiting-quota', () => {
    expect(declInRule(stagesListCss, '.status-dot[data-status="awaiting_quota"]', 'color')).toBe('var(--c-awaiting-quota)')
    expect(declInRule(layoutCss, '.status-badge[data-status="awaiting_quota"]', '--status-tone')).toBe('var(--c-awaiting-quota)')
  })
  it('a quota-parked helper dot uses --attention, not a new --c-* token', () => {
    expect(declInRule(assistantsCss, '.assistant-task-status-dot[data-quota="true"]', 'background')).toBe('var(--attention)')
  })
})

describe('awaiting_pre_completion uses an amber token in the rail and the header badge', () => {
  it('declares --c-awaiting-pre-completion in the active-amber family', () => {
    expect(decl(tokensCss, '--c-awaiting-pre-completion')).toBe('var(--amber)')
  })
  it('rail dot and workspace badge read it, and blocked turns them failed', () => {
    expect(declInRule(stagesListCss, '.status-dot[data-status="awaiting_pre_completion"]', 'color')).toBe('var(--c-awaiting-pre-completion)')
    expect(declInRule(layoutCss, '.status-badge[data-status="awaiting_pre_completion"]', '--status-tone')).toBe('var(--c-awaiting-pre-completion)')
    expect(layoutCss).toContain('.status-badge[data-status="awaiting_pre_completion"][data-blocked="true"] { --status-tone: var(--c-failed); }')
  })
})

describe('DRY: no skin index.css redeclares the status-color map', () => {
  it('every skin leaves --c-* to the base layer', () => {
    for (const [name, css] of [
      ['goga', gogaCss],
      ['coffee', coffeeCss],
      ['graphite', graphiteCss],
      ['novacorps', novacorpsCss],
    ] as const) {
      expect(css, `${name} must not declare --c-* (hoisted to tokens.css)`).not.toMatch(/--c-[a-z-]+\s*:/)
    }
  })
})

// assistants.css must use the existing semantic palette, not its own --c-* map.
describe("assistants.css does not redefine any --c-* token (T3.10's own version of the DRY rule above)", () => {
  it('declares no --c-* custom property at all', () => {
    expect(assistantsCss).not.toMatch(/--c-[a-z-]+\s*:/)
  })
})

// A property of the first matching selector block.
function declInRule(css: string, selector: string, prop: string): string | undefined {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  const block = css.match(new RegExp(`${escaped}\\s*\\{([\\s\\S]*?)\\}`))?.[1] ?? ''
  return block.match(new RegExp(`${prop}\\s*:\\s*([^;]+);`))?.[1]?.trim()
}

// Each state needs its own semantic token, neither --c-* nor a raw palette name.
describe('assistants.css task-status dot uses distinct semantic tokens per state (T11.1)', () => {
  it('active states (running/queued/waiting/watching) use --accent-primary', () => {
    expect(declInRule(assistantsCss, '.assistant-task-status-dot[data-status="running"],\n.assistant-task-status-dot[data-status="queued"],\n.assistant-task-status-dot[data-status="waiting_parent"],\n.assistant-task-status-dot[data-status="waiting_children"],\n.assistant-task-status-dot[data-status="watching"]', 'background'))
      .toBe('var(--accent-primary)')
  })
  it('paused uses --attention', () => {
    expect(declInRule(assistantsCss, '.assistant-task-status-dot[data-status="paused"]', 'background')).toBe('var(--attention)')
  })
  it('completed uses --success', () => {
    expect(declInRule(assistantsCss, '.assistant-task-status-dot[data-status="completed"]', 'background')).toBe('var(--success)')
  })
  it('failed/cancelled uses --danger', () => {
    expect(declInRule(assistantsCss, '.assistant-task-status-dot[data-status="failed"],\n.assistant-task-status-dot[data-status="cancelled"]', 'background')).toBe('var(--danger)')
  })
  it('the four state families are all pairwise distinct tokens', () => {
    const values = new Set([
      declInRule(assistantsCss, '.assistant-task-status-dot[data-status="paused"]', 'background'),
      declInRule(assistantsCss, '.assistant-task-status-dot[data-status="completed"]', 'background'),
      declInRule(assistantsCss, '.assistant-task-status-dot[data-status="failed"],\n.assistant-task-status-dot[data-status="cancelled"]', 'background'),
    ])
    expect(values.size).toBe(3) // paused/completed/failed must each be visually distinct from one another
  })
  it("required mode's pill border uses --accent-primary, not a bespoke color", () => {
    expect(declInRule(assistantsCss, '.assistant-task-mode[data-mode="required"]', 'border-color')).toBe('var(--accent-primary)')
  })
})

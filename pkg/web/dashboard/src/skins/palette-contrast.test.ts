import { describe, expect, it } from 'vitest'
import tokensCss from '../../skins/base/tokens.css?raw'
import {
  COST_RAIL_TEXT_TOKENS,
  DIALOG_TEXT_TOKENS,
  MEASURED_TEXT_TOKENS,
  MODES,
  NEUTRAL_TEXT_TOKENS,
  SKINS,
  TONE_TEXT_TOKENS,
  colorOf,
  contrast,
  paletteOf,
  type Vars,
} from './palette'

// WCAG contrast of the dashboard's semantic pairs in every skin x mode palette.

const SURFACES = ['--surface-canvas', '--surface-raised', '--surface-overlay', '--surface-agent-message', '--surface-user-message', '--surface-tool']
const SOLID_SURFACES = ['--surface-canvas', '--surface-raised']
const FILLED_STATUSES = ['--c-planning', '--c-awaiting', '--c-revising', '--c-running', '--c-done', '--c-failed', '--c-retrying', '--c-awaiting-user', '--c-paused']

type Check = { fg: string; bg: string; min: number }

// 4.5 is WCAG AA text; 3 is AA for large text, glyphs and UI boundaries.
const CHECKS: Check[] = [
  ...SURFACES.flatMap((bg) => NEUTRAL_TEXT_TOKENS.map((fg) => ({ fg, bg, min: 4.5 }))),
  // Before any tint.
  ...SURFACES.flatMap((bg) => TONE_TEXT_TOKENS.map((fg) => ({ fg, bg, min: 4.5 }))),
  ...SOLID_SURFACES.flatMap((bg) => [
    { fg: '--text-placeholder', bg, min: 4.5 },
    { fg: '--text-disabled', bg, min: 3 },
    { fg: '--control-border', bg, min: 3 },
    { fg: '--focus-ring', bg, min: 3 },
    ...['--attention', '--success', '--danger', '--accent-primary', '--c-pending', '--c-awaiting-user'].map((fg) => ({ fg, bg, min: 4.5 })),
    ...['--c-pending', ...FILLED_STATUSES].map((fg) => ({ fg, bg, min: 3 })),
  ]),
  // Dialogs and the file picker sit on the overlay surface.
  ...['--control-border', '--accent-primary'].map((fg) => ({ fg, bg: '--surface-overlay', min: 3 })),
  // Filled rail node: number and check in canvas colour on the status fill.
  ...FILLED_STATUSES.map((bg) => ({ fg: '--surface-canvas', bg, min: 4.5 })),
  // Primary buttons draw canvas text on the fill and hover fill (a filter would lighten the text too).
  ...['--accent-primary', '--success', '--accent-primary-hover', '--success-hover'].map((bg) => ({ fg: '--surface-canvas', bg, min: 4.5 })),
  // File-status badges M, A, D.
  ...['--attention', '--success', '--danger'].map((bg) => ({ fg: '--surface-raised', bg, min: 4.5 })),
  ...['todo', 'in-progress', 'done'].map((kind) => ({ fg: `--task-${kind}`, bg: `--task-${kind}-bg`, min: 4.5 })),
]

describe('skin x mode palettes keep AA contrast for the semantic pairs', () => {
  it('measures every token the stylesheets may paint as text', () => {
    const measuredElsewhere = [...DIALOG_TEXT_TOKENS, ...COST_RAIL_TEXT_TOKENS]
    expect(MEASURED_TEXT_TOKENS.filter((token) => !CHECKS.some(({ fg }) => fg === token) && !measuredElsewhere.includes(token))).toEqual([])
  })

  for (const [skin, css] of Object.entries(SKINS)) {
    for (const mode of MODES) {
      it(`${skin} ${mode}`, () => {
        const vars = paletteOf(css, mode)
        const failures = CHECKS.flatMap(({ fg, bg, min }) => {
          const ratio = contrast(fg, [bg], vars)
          return ratio >= min ? [] : [`${fg} on ${bg}: ${ratio.toFixed(2)} < ${min}`]
        })
        expect(failures).toEqual([])
      })
    }
  }
})

// Tints use the -rgb tokens, so they must equal the tone.
const RGB_TONES = ['--accent-primary', '--attention', '--success', '--danger']

describe('--*-rgb tint tokens equal the resolved tone in every palette', () => {
  for (const [skin, css] of Object.entries(SKINS)) {
    for (const mode of MODES) {
      it(`${skin} ${mode}`, () => {
        const vars = paletteOf(css, mode)
        const mismatches = RGB_TONES.flatMap((tone) => {
          const { r, g, b } = colorOf(vars, tone)
          const declared = vars.get(`${tone}-rgb`)?.replace(/\s+/g, '')
          return declared === `${r},${g},${b}` ? [] : [`${tone}-rgb is ${declared ?? 'undeclared'}, ${tone} is ${r},${g},${b}`]
        })
        expect(mismatches).toEqual([])
      })
    }
  }
})

// skins-contract.test.ts caps tints at this alpha, so measuring at the cap covers all selectors.
const TINT_BUDGET = 0.18
// E.g. a selected row inside an attention card.
const STACKED_TINTS = [0.1, 0.16]
// Only secondary is measured on washes: muted is swapped for it. Coffee plan rows use these alphas.
const PLAN_ROW_WASH_ALPHAS = [0.06, 0.09, 0.14]

// Opaque colour plus translucent layers.
const TEXT_SURFACES: [string, string[]][] = [
  ['canvas', ['--surface-canvas']],
  ['raised', ['--surface-raised']],
  ['overlay', ['--surface-overlay']],
  ['tool', ['--surface-tool']],
  ['user message', ['--surface-user-message']],
  ['agent message', ['--surface-agent-message']],
]
const HOVER = '--surface-hover'

// Mirrors the CSS recipe for a tone without a --*-text token.
const toneText = (tone: string): string => `color-mix(in srgb, var(${tone}) var(--tone-text-mix), var(--text-primary))`

type ToneText = { label: string; fg: string; tone: string }

const STATUS_TONES = [...tokensCss.matchAll(/^\s*(--c-[\w-]+):/gm)].map((m) => m[1]!)

const TONE_TEXTS: ToneText[] = [
  { label: '--accent-text', fg: '--accent-text', tone: '--accent-primary' },
  { label: '--attention-text', fg: '--attention-text', tone: '--attention' },
  { label: '--success-text', fg: '--success-text', tone: '--success' },
  { label: '--danger-text', fg: '--danger-text', tone: '--danger' },
  ...[...STATUS_TONES, '--cost-warning'].map((tone) => ({ label: `${tone} recipe`, fg: toneText(tone), tone })),
]
const ALL_TONES = TONE_TEXTS.map(({ tone }) => tone)
// --violet is the awaiting-user colour.
const WASH_TONES = [...RGB_TONES, '--c-awaiting-user']
// Selected and unread rows and Team reply quotes; the user surface never gets this wash.
const ROW_WASH_ALPHA = 0.1
const QUOTE_WASH_ALPHA = 0.08
const PANE_SURFACES = ['canvas', 'raised', 'overlay']

// From the -rgb token when the tone has one, as the CSS paints it.
function tintOf(vars: Vars, tone: string, alpha: number): string {
  if (RGB_TONES.includes(tone)) return `rgba(var(${tone}-rgb), ${alpha})`
  const { r, g, b } = colorOf(vars, tone)
  return `rgba(${r}, ${g}, ${b}, ${alpha})`
}

describe('small text keeps AA on every surface under a tint at the alpha budget', () => {
  for (const [skin, css] of Object.entries(SKINS)) {
    for (const mode of MODES) {
      it(`${skin} ${mode}`, () => {
        const vars = paletteOf(css, mode)
        const failures: string[] = []
        const measure = (label: string, fg: string, surface: string, layers: string[]): void => {
          const ratio = contrast(fg, layers, vars)
          if (ratio < 4.5) failures.push(`${label} on ${surface}: ${ratio.toFixed(2)} < 4.5`)
        }
        for (const [surface, base] of TEXT_SURFACES) {
          for (const { label, fg, tone } of TONE_TEXTS) {
            measure(`${label} on own tint`, fg, surface, [...base, tintOf(vars, tone, TINT_BUDGET)])
            measure(`${label} on stacked own tints`, fg, surface, [...base, ...STACKED_TINTS.map((a) => tintOf(vars, tone, a))])
          }
          for (const tone of ALL_TONES) {
            measure(`--text-primary on ${tone} tint`, '--text-primary', surface, [...base, tintOf(vars, tone, TINT_BUDGET)])
          }
          // Tone text must also hold on the washes of other tones (hovered or commented file lines).
          for (const { label, fg } of TONE_TEXTS.slice(0, TONE_TEXT_TOKENS.length)) {
            if (surface === 'user message') break
            for (const tone of RGB_TONES) {
              measure(`${label} on a ${tone} wash`, fg, surface, [...base, tintOf(vars, tone, TINT_BUDGET)])
            }
          }
          for (const text of ['--text-muted', '--text-secondary']) {
            measure(`${text} on a hover`, text, surface, [...base, HOVER])
          }
          for (const tone of WASH_TONES) {
            measure(`--text-secondary on a ${tone} wash`, '--text-secondary', surface, [...base, tintOf(vars, tone, TINT_BUDGET)])
            // A user bubble has only the plain tint above.
            if (surface === 'user message') continue
            measure(`--text-secondary on a hovered ${tone} wash`, '--text-secondary', surface, [...base, HOVER, tintOf(vars, tone, TINT_BUDGET)])
            measure(`--text-secondary on stacked ${tone} washes`, '--text-secondary', surface, [...base, ...STACKED_TINTS.map((a) => tintOf(vars, tone, a))])
          }
          for (const alpha of PLAN_ROW_WASH_ALPHAS) {
            measure(`--text-secondary on a plan row ${alpha} attention wash`, '--text-secondary', surface, [...base, tintOf(vars, '--attention', alpha)])
          }
          if (surface !== 'user message') {
            measure('--text-secondary on a quote wash', '--text-secondary', surface, [...base, tintOf(vars, '--accent-primary', QUOTE_WASH_ALPHA)])
          }
          if (PANE_SURFACES.includes(surface)) {
            measure('--text-secondary on a row wash', '--text-secondary', surface, [...base, tintOf(vars, '--accent-primary', ROW_WASH_ALPHA)])
          }
        }
        expect(failures).toEqual([])
      })
    }
  }
})

// Literals per palette, so measured where painted.
describe('skin-specific text tokens keep AA where they are painted', () => {
  // Dialog violet, or the accent in graphite.
  const DIALOG_SURFACES = ['--surface-canvas', '--surface-raised', '--surface-overlay']
  const dialogWashTone = (skin: string): string => (skin === 'graphite' ? '--accent-primary' : '--c-awaiting-user')
  // On a hovered or selected row the figure turns to the strong token.
  const RAIL_SURFACES = ['--surface-canvas', '--surface-raised', '--surface-overlay']
  for (const [skin, css] of Object.entries(SKINS)) {
    for (const mode of MODES) {
      it(`${skin} ${mode}`, () => {
        const vars = paletteOf(css, mode)
        const failures: string[] = []
        const measure = (label: string, fg: string, layers: string[]): void => {
          const ratio = contrast(fg, layers, vars)
          if (ratio < 4.5) failures.push(`${label}: ${ratio.toFixed(2)} < 4.5`)
        }
        for (const surface of DIALOG_SURFACES) {
          for (const fg of DIALOG_TEXT_TOKENS) {
            measure(`${fg} on ${surface}`, fg, [surface])
            measure(`${fg} on ${surface} under a dialog wash`, fg, [surface, tintOf(vars, dialogWashTone(skin), TINT_BUDGET)])
          }
        }
        for (const surface of RAIL_SURFACES) {
          measure(`--cost-rail on ${surface}`, '--cost-rail', [surface])
          measure(`--cost-rail-strong on ${surface}`, '--cost-rail-strong', [surface])
          measure(`--cost-rail-strong on ${surface} under a hover`, '--cost-rail-strong', [surface, HOVER])
          for (const tone of ['--accent-primary', '--attention']) {
            measure(`--cost-rail-strong on ${surface} under a ${tone} wash`, '--cost-rail-strong', [surface, tintOf(vars, tone, TINT_BUDGET)])
          }
        }
        expect(failures).toEqual([])
      })
    }
  }
})

// Task fill has a fixed hue in every skin; the card swaps muted for secondary.
describe('skin text tokens keep AA on the board task fills', () => {
  for (const [skin, css] of Object.entries(SKINS)) {
    for (const mode of MODES) {
      it(`${skin} ${mode}`, () => {
        const vars = paletteOf(css, mode)
        const failures = ['todo', 'in-progress', 'done'].flatMap((kind) =>
          ['--text-primary', '--text-secondary'].flatMap((fg) => {
            const ratio = contrast(fg, [`--task-${kind}-bg`], vars)
            return ratio >= 4.5 ? [] : [`${fg} on --task-${kind}-bg: ${ratio.toFixed(2)} < 4.5`]
          }),
        )
        expect(failures).toEqual([])
      })
    }
  }
})

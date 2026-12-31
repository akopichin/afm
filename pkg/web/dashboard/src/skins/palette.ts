import tokensCss from '../../skins/base/tokens.css?raw'
import graphiteCss from '../../skins/graphite/index.css?raw'
import gogaCss from '../../skins/goga/index.css?raw'
import coffeeCss from '../../skins/coffee/index.css?raw'
import novacorpsCss from '../../skins/novacorps/index.css?raw'

// Resolves each palette as the cascade does and measures WCAG contrast over translucent layers.

export type Rgba = { r: number; g: number; b: number; a: number }
export type Vars = Map<string, string>

export const SKINS = { graphite: graphiteCss, goga: gogaCss, coffee: coffeeCss, novacorps: novacorpsCss }
export const MODES = ['dark', 'light'] as const

// Tokens used as bare text `color:`; skins-contract.test.ts fails on any skin token used so but missing here.
export const NEUTRAL_TEXT_TOKENS = ['--text-primary', '--text-secondary', '--text-muted', '--ink', '--ink-hi']
export const DIALOG_TEXT_TOKENS = ['--qa-answer', '--dialog-option-text']
export const COST_RAIL_TEXT_TOKENS = ['--cost-rail', '--cost-rail-strong']
// The tone pulled toward the text colour, never pure.
export const TONE_TEXT_TOKENS = ['--accent-text', '--attention-text', '--success-text', '--danger-text']
export const MEASURED_TEXT_TOKENS = [
  ...NEUTRAL_TEXT_TOKENS,
  ...DIALOG_TEXT_TOKENS,
  ...COST_RAIL_TEXT_TOKENS,
  ...TONE_TEXT_TOKENS,
  '--text-placeholder',
  '--text-disabled',
  '--surface-canvas',
  '--surface-raised',
]

// Exact selector only.
function declarationsOf(css: string, selector: string): Vars {
  const vars: Vars = new Map()
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  for (const block of css.matchAll(new RegExp(`(?:^|\\n)${escaped}\\s*\\{([\\s\\S]*?)\\n\\}`, 'g'))) {
    for (const decl of block[1]!.matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)) vars.set(decl[1]!, decl[2]!.trim())
  }
  return vars
}

export function paletteOf(skinCss: string, mode: (typeof MODES)[number]): Vars {
  return new Map([
    ...declarationsOf(tokensCss, ':root'),
    ...declarationsOf(tokensCss, `:root[data-theme="${mode}"]`),
    ...declarationsOf(skinCss, `:root[data-theme="${mode}"]`),
  ])
}

function substituteVars(vars: Vars, text: string, depth = 0): string {
  if (depth > 8) throw new Error(`var() nesting too deep in ${text}`)
  return text.replace(/var\((--[\w-]+)\)/g, (_, name: string) => {
    const raw = vars.get(name)
    if (raw === undefined) throw new Error(`${name} is not declared`)
    return substituteVars(vars, raw, depth + 1)
  })
}

// Commas outside parentheses.
function splitTopLevel(text: string): string[] {
  const parts: string[] = []
  let depth = 0
  let from = 0
  for (let i = 0; i < text.length; i++) {
    if (text[i] === '(') depth++
    else if (text[i] === ')') depth--
    else if (text[i] === ',' && depth === 0) {
      parts.push(text.slice(from, i).trim())
      from = i + 1
    }
  }
  parts.push(text.slice(from).trim())
  return parts
}

function parseLiteral(value: string): Rgba {
  const hex = value.match(/^#([0-9a-f]{3}|[0-9a-f]{6})$/i)
  if (hex) {
    const h = hex[1]!.length === 3 ? hex[1]!.replace(/./g, (c) => c + c) : hex[1]!
    return { r: parseInt(h.slice(0, 2), 16), g: parseInt(h.slice(2, 4), 16), b: parseInt(h.slice(4, 6), 16), a: 1 }
  }
  const rgb = value.match(/^rgba?\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)\s*(?:,\s*([\d.]+)\s*)?\)$/)
  if (rgb) return { r: +rgb[1]!, g: +rgb[2]!, b: +rgb[3]!, a: rgb[4] === undefined ? 1 : +rgb[4] }
  const oklch = value.match(/^oklch\(\s*([\d.]+)%\s+([\d.]+)\s+([\d.]+)\s*\)$/)
  if (oklch) return oklchToRgba(+oklch[1]! / 100, +oklch[2]!, +oklch[3]!)
  throw new Error(`unsupported color: ${value}`)
}

// Björn Ottosson's matrices, clipped to the gamut.
export function oklchToRgba(lightness: number, chroma: number, hueDeg: number): Rgba {
  const hue = (hueDeg * Math.PI) / 180
  const a = chroma * Math.cos(hue)
  const b = chroma * Math.sin(hue)
  const l = (lightness + 0.3963377774 * a + 0.2158037573 * b) ** 3
  const m = (lightness - 0.1055613458 * a - 0.0638541728 * b) ** 3
  const s = (lightness - 0.0894841775 * a - 1.291485548 * b) ** 3
  const encode = (linear: number): number => {
    const clipped = Math.min(1, Math.max(0, linear))
    const gamma = clipped <= 0.0031308 ? 12.92 * clipped : 1.055 * clipped ** (1 / 2.4) - 0.055
    return Math.round(gamma * 255)
  }
  return {
    r: encode(4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s),
    g: encode(-1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s),
    b: encode(-0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s),
    a: 1,
  }
}

// About 0.02 is just noticeable.
export function oklabDistance(x: Rgba, y: Rgba): number {
  const lab = ({ r, g, b }: Rgba): [number, number, number] => {
    const lin = (c: number): number => {
      const v = c / 255
      return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4
    }
    const [lr, lg, lb] = [lin(r), lin(g), lin(b)]
    const l = Math.cbrt(0.4122214708 * lr + 0.5363325363 * lg + 0.0514459929 * lb)
    const m = Math.cbrt(0.2119034982 * lr + 0.6806995451 * lg + 0.1073969566 * lb)
    const s = Math.cbrt(0.0883024619 * lr + 0.2817188376 * lg + 0.6299787005 * lb)
    return [
      0.2104542553 * l + 0.793617785 * m - 0.0040720468 * s,
      1.9779984951 * l - 2.428592205 * m + 0.4505937099 * s,
      0.0259040371 * l + 0.7827717662 * m - 0.808675766 * s,
    ]
  }
  const [l1, a1, b1] = lab(x)
  const [l2, a2, b2] = lab(y)
  return Math.hypot(l1 - l2, a1 - a2, b1 - b2)
}

// Only the forms the dashboard CSS uses.
function parseColor(value: string): Rgba {
  const mix = value.match(/^color-mix\(\s*in srgb\s*,([\s\S]*)\)$/)
  if (!mix) return parseLiteral(value)
  const [first, second] = splitTopLevel(mix[1]!).map((arg) => {
    const m = arg.match(/^([\s\S]*?)(?:\s+([\d.]+)%)?$/)!
    return { color: parseColor(m[1]!.trim()), share: m[2] === undefined ? undefined : +m[2] / 100 }
  })
  const share = first!.share ?? 1 - (second!.share ?? 0.5)
  const mixChannel = (a: number, b: number): number => Math.round(a * share + b * (1 - share))
  return {
    r: mixChannel(first!.color.r, second!.color.r),
    g: mixChannel(first!.color.g, second!.color.g),
    b: mixChannel(first!.color.b, second!.color.b),
    a: 1,
  }
}

// A token name or a CSS expression.
export function colorOf(vars: Vars, token: string): Rgba {
  return parseColor(substituteVars(vars, token.startsWith('--') ? `var(${token})` : token))
}

function over(top: Rgba, bottom: Rgba): Rgba {
  const mix = (t: number, b: number): number => Math.round(t * top.a + b * (1 - top.a))
  return { r: mix(top.r, bottom.r), g: mix(top.g, bottom.g), b: mix(top.b, bottom.b), a: 1 }
}

function luminance({ r, g, b }: Rgba): number {
  const lin = (c: number): number => {
    const s = c / 255
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4
  }
  return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b)
}

// Layers bottom-first: a solid surface, then tints.
export function contrast(fg: string, layers: string[], vars: Vars): number {
  const back = layers.map((layer) => colorOf(vars, layer)).reduce((below, layer) => over(layer, below))
  const front = over(colorOf(vars, fg), back)
  const [hi, lo] = [luminance(front), luminance(back)].sort((a, b) => b - a)
  return (hi! + 0.05) / (lo! + 0.05)
}

import type { CSSProperties } from 'react'

// По color_ordinal с сервера, не меняется от фильтров и перезагрузки. После 12 токенов хью идёт золотым углом.
export const PALETTE_SIZE = 12
export const EXTENDED_FIRST_ORDINAL = PALETTE_SIZE

const GOLDEN_ANGLE_DEG = 137.508
const FIRST_EXTENDED_HUE_DEG = 40

export function extendedHue(ordinal: number): number {
  return ((ordinal - EXTENDED_FIRST_ORDINAL) * GOLDEN_ANGLE_DEG + FIRST_EXTENDED_HUE_DEG) % 360
}

export function modelColor(ordinal: number | null): string {
  if (ordinal === null || !Number.isInteger(ordinal) || ordinal < 0) return 'var(--model-color-unknown)'
  if (ordinal < PALETTE_SIZE) return `var(--model-color-${ordinal})`
  return `oklch(var(--model-extra-lightness) var(--model-extra-chroma) ${extendedHue(ordinal).toFixed(1)})`
}

// Все метки модели рисуются из --model-color.
export function modelColorStyle(ordinal: number | null): CSSProperties {
  return { '--model-color': modelColor(ordinal) } as CSSProperties
}

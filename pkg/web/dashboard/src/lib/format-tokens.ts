export function formatTokensCompact(n: number): string {
  const sign = n < 0 ? '-' : ''
  const abs = Math.abs(n)
  if (abs < 1000) return String(n)
  // 999_950: с него abs/1000 округлилось бы в «1000K».
  if (abs < 999_950) return `${sign}${trimTrailingZero(abs / 1000)}K`
  return `${sign}${trimTrailingZero(abs / 1_000_000)}M`
}

function trimTrailingZero(value: number): string {
  const rounded = Math.round(value * 10) / 10
  return Number.isInteger(rounded) ? String(rounded) : rounded.toFixed(1)
}

// Источник: CostView из GET /api/status (pkg/server/stageview.go).

export type Coverage = 'full' | 'partial' | 'none'

export type TokenBreakdown = {
  uncachedInput: number
  cacheRead: number
  cacheWrite5m: number
  cacheWrite1h: number
  cacheWriteOther: number
  output: number
  reasoningOutput: number
  totalTokens: number
  cacheWriteTotal: number
  cacheHitRatio: number | null
}

export type CostSummary = {
  displayCost: string
  coverage: Coverage
  estimatedCostUsd: number
  metered: number
  pricedInvocations: number
  unpriced: number
  unmetered: number
  models: string[]
} & TokenBreakdown & {
  phases: Record<string, number>
}

export type Attribution =
  | { kind: 'stage'; stageId: string }
  | { kind: 'run_overhead' }
  | { kind: 'unknown' }

export type CoverageIssue = {
  kind: 'unpriced' | 'unmetered'
  attribution: Attribution
  phase: string
  channel: string
  model: string
  reason: string
  count: number
}

export type AccountingState =
  | { supported: false }
  // false (дефолт бэкенда) прячет деньги всюду; токены видны всегда.
  | { supported: true; health: 'ok' | 'unavailable'; hasData: boolean; showMoney: boolean }

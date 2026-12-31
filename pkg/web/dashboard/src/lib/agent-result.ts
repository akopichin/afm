// Агент по ошибке вставил в сообщение свой JSON-контракт: показываем summary и вердикт вместо сырого JSON.

export type AgentResultBody = {
  // pass | needs_changes | inconclusive; absent for a neutral advisory report.
  verdict?: string
  summary: string
}

const VERDICTS = ['pass', 'needs_changes', 'inconclusive']

// Only an exact v1 result object, else null.
export function parseAgentResultBody(body: string): AgentResultBody | null {
  const text = body.trim()
  if (!text.startsWith('{')) return null
  let value: unknown
  try {
    value = JSON.parse(text)
  } catch {
    return null
  }
  if (typeof value !== 'object' || value === null) return null
  const v = value as Record<string, unknown>
  if (v.schema_version !== 1 || v.kind !== 'result' || typeof v.summary !== 'string') return null
  if (v.verdict === undefined) return { summary: v.summary }
  if (typeof v.verdict !== 'string' || !VERDICTS.includes(v.verdict)) return null
  return { verdict: v.verdict, summary: v.summary }
}

// A human's text is never reinterpreted.
export function messageText(body: string, fromAgent: boolean): string {
  return (fromAgent ? parseAgentResultBody(body)?.summary : undefined) ?? body
}

export function verdictLabel(verdict: string): string {
  switch (verdict) {
    case 'pass':
      return 'Pass'
    case 'needs_changes':
      return 'Needs changes'
    default:
      return 'Inconclusive'
  }
}


export type MentionTrigger = {
  // Index of the '@' that opened the mention.
  start: number
  // Never contains whitespace: a space ends the mention.
  query: string
}

// The '@' must start the text or follow whitespace, so "user@example.com" does not open the menu.
export function detectMentionTrigger(value: string, caret: number): MentionTrigger | null {
  const upTo = value.slice(0, caret)
  const at = upTo.lastIndexOf('@')
  if (at === -1) return null
  const query = upTo.slice(at + 1)
  if (/\s/.test(query)) return null
  const before = at === 0 ? '' : upTo.charAt(at - 1)
  if (before !== '' && !/\s/.test(before)) return null
  return { start: at, query }
}

// An empty query matches everything.
export function filterMentionProfiles<T extends { id: string; title: string; handle?: string }>(profiles: T[], query: string): T[] {
  if (query === '') return profiles
  const q = query.toLowerCase()
  return profiles.filter(
    (p) => p.id.toLowerCase().includes(q) || p.title.toLowerCase().includes(q) || (p.handle?.toLowerCase().includes(q) ?? false),
  )
}

export type MentionGroup<T extends { id: string; title: string }> = {
  label: string
  items: T[]
}

// Groups the query leaves empty are dropped.
export function filterMentionGroups<T extends { id: string; title: string }>(
  groups: MentionGroup<T>[],
  query: string,
): MentionGroup<T>[] {
  return groups
    .map((g) => ({ label: g.label, items: filterMentionProfiles(g.items, query) }))
    .filter((g) => g.items.length > 0)
}

// Recipients are derived from the text at send time, so deleting a mention un-addresses it.
export function draftMentions(draft: string, handle: string): boolean {
  return handle !== '' && mentionPattern(handle).test(draft)
}

// Group 1 is what precedes the handle.
function mentionPattern(handle: string): RegExp {
  const escaped = handle.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  return new RegExp(`(^|\\s)@${escaped}(?=$|[\\s.,;:!?)])`, 'i')
}

// Also drops the space after it.
export function removeMention(draft: string, handle: string): string {
  return draft.replace(new RegExp(mentionPattern(handle).source + '\\s?', 'i'), (_, lead: string) => lead)
}

// follow — намерение читателя, а не геометрия: scroll без жеста (коррекции списка, вытеснение) его не меняет.

export const FOLLOW_NEAR_BOTTOM_PX = 40

export type FollowEvent =
  // user: направление недавнего жеста, null — прокрутил не он.
  | { type: 'scroll'; nearBottom: boolean; user: 'up' | 'down' | null }
  | { type: 'expanded' }
  | { type: 'collapsed'; nearBottom: boolean }
  | { type: 'jump-to-latest' }
  | { type: 'navigate' }
  | { type: 'reset' }

export function followReducer(following: boolean, event: FollowEvent): boolean {
  switch (event.type) {
    case 'scroll':
      if (event.user === 'down' && event.nearBottom) return true
      if (event.user === 'up' && !event.nearBottom) return false
      return following
    case 'expanded':
    case 'navigate':
      return false
    case 'collapsed':
      // Только после раскладки: до неё геометрия старая.
      return event.nearBottom ? true : following
    case 'jump-to-latest':
    case 'reset':
      return true
  }
}

// Тот же порог, что atBottomThreshold списка.
export function isNearBottom(scroller: { scrollHeight: number; scrollTop: number; clientHeight: number }): boolean {
  return scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight < FOLLOW_NEAR_BOTTOM_PX
}

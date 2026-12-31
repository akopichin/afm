// Recorded by the Virtuoso stand-in of the test setup. `move` may scroll the scroller with a real scroll event.
export const listCalls = { scrolls: [] as unknown[], mounts: [] as unknown[], move: null as ((location: unknown) => void) | null }
// Non-enumerable, so the locations still compare as a plain array.
Object.defineProperty(listCalls.scrolls, 'push', {
  value(this: unknown[], ...locations: unknown[]): number {
    const length = Array.prototype.push.apply(this, locations)
    for (const location of locations) listCalls.move?.(location)
    return length
  },
})

export const resetListCalls = (): void => {
  listCalls.scrolls.length = 0
  listCalls.mounts.length = 0
  listCalls.move = null
}

export const moveScroller = (scroller: HTMLElement, top: number): void => {
  scroller.scrollTop = top
  scroller.dispatchEvent(new Event('scroll'))
}

export const lastScroll = (): unknown => listCalls.scrolls[listCalls.scrolls.length - 1]
export const lastMount = (): unknown => listCalls.mounts[listCalls.mounts.length - 1]

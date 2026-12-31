// The unit whose top the reader keeps in place.
const FEED_ITEM_SELECTOR = '[data-feed-item], [data-message-id]'

function childNearest(parent: Element, line: number): Element | null {
  let nearest: Element | null = null
  let nearestDistance = Infinity
  for (const child of Array.from(parent.children)) {
    const { top, bottom, height } = child.getBoundingClientRect()
    // Hidden nodes and decorative leaves are not what the reader looks at.
    if (height === 0 || (child.childElementCount === 0 && !child.matches(FEED_ITEM_SELECTOR))) continue
    const distance = Math.max(top - line, line - bottom, 0)
    if (distance < nearestDistance) {
      nearest = child
      nearestDistance = distance
    }
  }
  return nearest
}

// Across groups: the container on the line may hold its messages farther than a neighbouring group's.
function itemNearest(scroller: Element, line: number): Element | null {
  let nearest: Element | null = null
  let nearestDistance = Infinity
  for (const item of Array.from(scroller.querySelectorAll(FEED_ITEM_SELECTOR))) {
    // A container, not a unit.
    if (item.querySelector(FEED_ITEM_SELECTOR) !== null) continue
    const { top, bottom, height } = item.getBoundingClientRect()
    if (height === 0) continue
    const distance = Math.max(top - line, line - bottom, 0)
    if (distance < nearestDistance) {
      nearest = item
      nearestDistance = distance
    }
  }
  return nearest
}

// The reader looks at the middle; a width change re-wraps everything around it.
export function readingElement(scroller: HTMLElement): Element | null {
  if (scroller.clientHeight === 0) return null
  const middle = scroller.getBoundingClientRect().top + scroller.clientHeight / 2
  let element = itemNearest(scroller, middle)
  // A message taller than the Feed is too coarse to hold.
  while (element !== null && element.getBoundingClientRect().height > scroller.clientHeight) {
    const deeper = childNearest(element, middle)
    if (deeper === null) break
    element = deeper
  }
  return element
}

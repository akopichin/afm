import '@testing-library/jest-dom/vitest'
import { createElement, forwardRef, useContext, useState } from 'react'
import { vi } from 'vitest'
import { listCalls } from './list-spy'

// react-resizable-panels v4 требует ResizeObserver.
class ResizeObserverStub {
  observe(): void {
  }
  unobserve(): void {
  }
  disconnect(): void {
  }
}

if (!('ResizeObserver' in globalThis)) {
  globalThis.ResizeObserver = ResizeObserverStub
}

// jsdom не реализует scrollIntoView.
HTMLElement.prototype.scrollIntoView = function (): void {
}

// jsdom has no element scrolling; the virtual list uses scrollBy.
for (const method of ['scrollBy', 'scrollTo'] as const) {
  if (typeof Element.prototype[method] !== 'function') Element.prototype[method] = (): void => {}
}

// jsdom has no URL.createObjectURL/revokeObjectURL.
if (typeof URL.createObjectURL !== 'function') {
  URL.createObjectURL = (): string => 'blob:mock-url'
}
if (typeof URL.revokeObjectURL !== 'function') {
  URL.revokeObjectURL = (): void => {
  }
}

// jsdom не реализует matchMedia: всегда desktop, с полным набором методов.
if (typeof window.matchMedia !== 'function') {
  window.matchMedia = (query: string): MediaQueryList =>
    ({
      matches: false,
      media: query,
      onchange: null,
      addEventListener: (): void => {},
      removeEventListener: (): void => {},
      addListener: (): void => {},
      removeListener: (): void => {},
      dispatchEvent: (): boolean => false,
    }) as unknown as MediaQueryList
}

// Without layout Virtuoso renders no rows: give a viewport that fits all, unless a test sets VirtuosoMockContext.
// initialTopMostItemIndex is dropped: under the mock it renders nothing.
vi.mock('react-virtuoso', async (importOriginal) => {
  const actual = await importOriginal<typeof import('react-virtuoso')>()
  const Virtuoso = forwardRef(function MockedVirtuoso(props: Record<string, unknown>, ref) {
    const own = useContext(actual.VirtuosoMockContext)
    const { initialTopMostItemIndex: initial, ...rest } = props
    useState(() => listCalls.mounts.push(initial))
    const spiedRef = (handle: { scrollToIndex: (location: unknown) => void; __spied?: boolean } | null): void => {
      if (handle !== null && handle.__spied !== true) {
        const original = handle.scrollToIndex.bind(handle)
        handle.__spied = true
        handle.scrollToIndex = (location) => {
          listCalls.scrolls.push(location)
          original(location)
        }
      }
      if (typeof ref === 'function') ref(handle)
      else if (ref !== null) ref.current = handle
    }
    const list = createElement(actual.Virtuoso as never, { ...rest, ref: spiedRef } as never)
    return own !== undefined ? list : createElement(actual.VirtuosoMockContext.Provider, { value: { viewportHeight: 20000, itemHeight: 20 } }, list)
  })
  return { ...actual, Virtuoso }
})

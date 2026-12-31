import { StrictMode } from 'react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { render, screen } from '@testing-library/react'
import { useAutoGrowTextarea } from './use-auto-grow-textarea'

class MockResizeObserver {
  callback: ResizeObserverCallback
  constructor(callback: ResizeObserverCallback) {
    this.callback = callback
  }
  observe() {}
  disconnect() {}
  unobserve() {}
  trigger() {
    this.callback([] as unknown as ResizeObserverEntry[], this as unknown as ResizeObserver)
  }
}

let lastObserver: MockResizeObserver | null = null

function TestComponent({ value, maxHeight }: { value: string; maxHeight: number }) {
  const ref = useAutoGrowTextarea(value, maxHeight)
  return <textarea ref={ref} data-testid="textarea" defaultValue={value} />
}

function TestComponentWithSibling({ value, maxHeight }: { value: string; maxHeight: number }) {
  const ref = useAutoGrowTextarea(value, maxHeight)
  return (
    <>
      <textarea ref={ref} data-testid="textarea" defaultValue={value} />
      <button data-testid="next-sibling">Add</button>
    </>
  )
}

function ConditionalTestComponent({
  show,
  value,
  maxHeight,
}: {
  show: boolean
  value: string
  maxHeight: number
}) {
  const ref = useAutoGrowTextarea(value, maxHeight)
  if (!show) return null
  return <textarea ref={ref} data-testid="textarea" defaultValue={value} />
}

describe('useAutoGrowTextarea', () => {
  beforeEach(() => {
    lastObserver = null
    vi.stubGlobal(
      'ResizeObserver',
      class extends MockResizeObserver {
        constructor(callback: ResizeObserverCallback) {
          super(callback)
          lastObserver = this
        }
      },
    )
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('leaves a hidden field alone and measures it when it is shown again', () => {
    const { rerender } = render(<TestComponent value="three lines" maxHeight={400} />)
    const textarea = screen.getByTestId('textarea') as HTMLTextAreaElement
    const layout = { scrollHeight: 90, clientHeight: 90 }
    Object.defineProperty(textarea, 'scrollHeight', { get: () => layout.scrollHeight, configurable: true })
    Object.defineProperty(textarea, 'clientHeight', { get: () => layout.clientHeight, configurable: true })
    rerender(<TestComponent value="three lines and more" maxHeight={400} />)
    expect(textarea.style.height).toBe('90px')

    Object.assign(layout, { scrollHeight: 0, clientHeight: 0 })
    rerender(<TestComponent value="more" maxHeight={400} />)
    expect(textarea.style.height).toBe('90px')

    Object.assign(layout, { scrollHeight: 40, clientHeight: 40 })
    lastObserver?.trigger()
    expect(textarea.style.height).toBe('40px')
  })

  it('re-measures an unchanged draft shown again after its width changed while hidden', () => {
    const { rerender } = render(<TestComponent value="draft" maxHeight={400} />)
    const textarea = screen.getByTestId('textarea') as HTMLTextAreaElement
    const layout = { scrollHeight: 90, clientHeight: 90 }
    Object.defineProperty(textarea, 'scrollHeight', { get: () => layout.scrollHeight, configurable: true })
    Object.defineProperty(textarea, 'clientHeight', { get: () => layout.clientHeight, configurable: true })
    rerender(<TestComponent value="draft text" maxHeight={400} />)
    expect(textarea.style.height).toBe('90px')

    Object.assign(layout, { scrollHeight: 0, clientHeight: 0 })
    lastObserver?.trigger()
    // A narrower window wraps onto more lines.
    Object.assign(layout, { scrollHeight: 210, clientHeight: 90 })
    lastObserver?.trigger()
    expect(textarea.style.height).toBe('210px')
  })

  it('grows height to scrollHeight as the value changes', () => {
    const { rerender } = render(<TestComponent value="" maxHeight={400} />)
    const textarea = screen.getByTestId('textarea') as HTMLTextAreaElement

    Object.defineProperty(textarea, 'scrollHeight', { value: 120, configurable: true })

    rerender(<TestComponent value="some text" maxHeight={400} />)

    expect(textarea.style.height).toBe('120px')
  })

  it('does NOT scrollIntoView on mount, but DOES on a later value change (typing)', () => {
    const spy = vi.spyOn(HTMLElement.prototype, 'scrollIntoView').mockImplementation(() => {})
    try {
      const { rerender } = render(<TestComponent value="" maxHeight={400} />)
      const textarea = screen.getByTestId('textarea') as HTMLTextAreaElement
      // Mount must not scroll the page.
      expect(spy).not.toHaveBeenCalled()

      Object.defineProperty(textarea, 'scrollHeight', { value: 120, configurable: true })
      rerender(<TestComponent value="typed" maxHeight={400} />)
      expect(spy).toHaveBeenCalled()
    } finally {
      spy.mockRestore()
    }
  })

  it('does NOT scrollIntoView on mount even under StrictMode (layout effect replay)', () => {
    // A "first effect run" counter would flip under StrictMode and let the replay scroll.
    const spy = vi.spyOn(HTMLElement.prototype, 'scrollIntoView').mockImplementation(() => {})
    try {
      render(
        <StrictMode>
          <TestComponent value="" maxHeight={400} />
        </StrictMode>,
      )
      expect(spy).not.toHaveBeenCalled()
    } finally {
      spy.mockRestore()
    }
  })

  it('clamps growth at maxHeightPx', () => {
    const { rerender } = render(<TestComponent value="" maxHeight={400} />)
    const textarea = screen.getByTestId('textarea') as HTMLTextAreaElement

    Object.defineProperty(textarea, 'scrollHeight', { value: 999, configurable: true })

    rerender(<TestComponent value="a very long comment" maxHeight={400} />)

    expect(textarea.style.height).toBe('400px')
  })

  it('locks out auto-grow after a manual resize, and stays put on further value changes', () => {
    const { rerender } = render(<TestComponent value="" maxHeight={400} />)
    const textarea = screen.getByTestId('textarea') as HTMLTextAreaElement

    Object.defineProperty(textarea, 'scrollHeight', { value: 120, configurable: true })
    rerender(<TestComponent value="first draft" maxHeight={400} />)
    expect(textarea.style.height).toBe('120px')

    textarea.style.height = '250px'
    lastObserver?.trigger()

    Object.defineProperty(textarea, 'scrollHeight', { value: 500, configurable: true })

    rerender(<TestComponent value="first draft, now much longer" maxHeight={400} />)

    expect(textarea.style.height).toBe('250px')
  })

  it('resets the lock once the value goes back to empty', () => {
    const { rerender } = render(<TestComponent value="" maxHeight={400} />)
    const textarea = screen.getByTestId('textarea') as HTMLTextAreaElement

    Object.defineProperty(textarea, 'scrollHeight', { value: 120, configurable: true })
    rerender(<TestComponent value="first draft" maxHeight={400} />)

    textarea.style.height = '250px'
    lastObserver?.trigger()

    rerender(<TestComponent value="first draft, locked" maxHeight={400} />)
    expect(textarea.style.height).toBe('250px')

    Object.defineProperty(textarea, 'scrollHeight', { value: 90, configurable: true })

    rerender(<TestComponent value="" maxHeight={400} />)

    rerender(<TestComponent value="a fresh comment" maxHeight={400} />)

    expect(textarea.style.height).toBe('90px')
  })

  it('scrolls the next sibling (action button) into view instead of the textarea itself', () => {
    const { rerender } = render(<TestComponentWithSibling value="" maxHeight={400} />)
    const textarea = screen.getByTestId('textarea') as HTMLTextAreaElement
    const sibling = screen.getByTestId('next-sibling') as HTMLButtonElement

    const textareaSpy = vi.spyOn(textarea, 'scrollIntoView')
    const siblingSpy = vi.spyOn(sibling, 'scrollIntoView')

    Object.defineProperty(textarea, 'scrollHeight', { value: 400, configurable: true })
    rerender(<TestComponentWithSibling value="a long comment that grows the box" maxHeight={400} />)

    expect(siblingSpy).toHaveBeenCalledWith({ block: 'nearest', inline: 'nearest' })
    expect(textareaSpy).not.toHaveBeenCalled()
  })

  it('falls back to scrolling the textarea itself when it has no next sibling', () => {
    const { rerender } = render(<TestComponent value="" maxHeight={400} />)
    const textarea = screen.getByTestId('textarea') as HTMLTextAreaElement
    const textareaSpy = vi.spyOn(textarea, 'scrollIntoView')

    Object.defineProperty(textarea, 'scrollHeight', { value: 120, configurable: true })
    rerender(<TestComponent value="some text" maxHeight={400} />)

    expect(textareaSpy).toHaveBeenCalledWith({ block: 'nearest', inline: 'nearest' })
  })

  it('engages the manual-resize lock even when the textarea mounts after the hook first runs', () => {
    const { rerender } = render(<ConditionalTestComponent show={false} value="" maxHeight={400} />)
    expect(screen.queryByTestId('textarea')).toBeNull()

    // Late mount, as in PlanPanel/DialogChannel.
    rerender(<ConditionalTestComponent show={true} value="" maxHeight={400} />)
    const textarea = screen.getByTestId('textarea') as HTMLTextAreaElement

    Object.defineProperty(textarea, 'scrollHeight', { value: 120, configurable: true })
    rerender(<ConditionalTestComponent show={true} value="first draft" maxHeight={400} />)
    expect(textarea.style.height).toBe('120px')

    textarea.style.height = '250px'
    lastObserver?.trigger()

    Object.defineProperty(textarea, 'scrollHeight', { value: 500, configurable: true })

    rerender(<ConditionalTestComponent show={true} value="first draft, now much longer" maxHeight={400} />)
    expect(textarea.style.height).toBe('250px')
  })
})

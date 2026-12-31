import { StrictMode } from 'react'
import { renderHook, act } from '@testing-library/react'
import { describe, it, expect } from 'vitest'
import { useEnteringLast } from './use-entering-last'

const run = (sig: string | null, token: string | null) =>
  renderHook(({ s, t }) => useEnteringLast(s, t), { initialProps: { s: sig, t: token }, wrapper: StrictMode })

describe('useEnteringLast', () => {
  it('does not animate on the first render (baseline)', () => {
    const { result } = run('h3', 's1')
    expect(result.current.animate).toBe(false)
  })

  // useEventFeed loads history async, so the first non-empty render comes after mount with the same token.
  it('does NOT animate the async initial history load (null -> history), then animates a live append', () => {
    const { result, rerender } = run(null, 's1')
    rerender({ s: 'h2', t: 's1' })
    expect(result.current.animate).toBe(false)
    rerender({ s: 'L1', t: 's1' })
    expect(result.current.animate).toBe(true)
  })

  it('animates when the last message changes (new live message)', () => {
    const { result, rerender } = run('a', 's1')
    rerender({ s: 'b', t: 's1' })
    expect(result.current.animate).toBe(true)
  })

  it('does NOT animate when the last message is unchanged (re-sync, same newest content)', () => {
    const { result, rerender } = run('a', 's1')
    rerender({ s: 'b', t: 's1' })
    act(() => result.current.onEntered())
    rerender({ s: 'b', t: 's1' })              // re-sync leaves the newest content identical
    expect(result.current.animate).toBe(false)
  })

  it('does NOT animate an identical repeat of the current last message (owner rule)', () => {
    const { result, rerender } = run('x', 's1')
    rerender({ s: 'x', t: 's1' })
    expect(result.current.animate).toBe(false)
  })

  it('re-baselines on resetToken (scope) change — no animation on switch', () => {
    const { result, rerender } = run('a', 's1')
    rerender({ s: 'z', t: 's2' })              // stage switch: new last, but baseline
    expect(result.current.animate).toBe(false)
    rerender({ s: 'z2', t: 's2' })
    expect(result.current.animate).toBe(true)
  })

  it('onEntered clears the flag and it stays cleared until the next change', () => {
    const { result, rerender } = run('a', 's1')
    rerender({ s: 'b', t: 's1' })
    expect(result.current.animate).toBe(true)
    act(() => result.current.onEntered())
    expect(result.current.animate).toBe(false)
    rerender({ s: 'b', t: 's1' })
    expect(result.current.animate).toBe(false)
    rerender({ s: 'c', t: 's1' })
    expect(result.current.animate).toBe(true)
  })

  it('re-arms for a newer message that supersedes one still animating', () => {
    const { result, rerender } = run('a', 's1')
    rerender({ s: 'b', t: 's1' })
    rerender({ s: 'c', t: 's1' })              // c supersedes before b finished
    expect(result.current.animate).toBe(true)
  })

  it('stays armed across several rapid appends (b -> c -> d, no onEntered between)', () => {
    const { result, rerender } = run('a', 's1')
    rerender({ s: 'b', t: 's1' })
    rerender({ s: 'c', t: 's1' })
    rerender({ s: 'd', t: 's1' })
    expect(result.current.animate).toBe(true)
  })

  it('does NOT animate a non-null -> null transition within the same scope (signature guard)', () => {
    const { result, rerender } = run('a', 's1')
    rerender({ s: null, t: 's1' })             // last row disappears (feed emptied) — not an append
    expect(result.current.animate).toBe(false)
  })

  it('onEntered is a harmless no-op when nothing is animating', () => {
    const { result } = run('a', 's1')
    expect(result.current.animate).toBe(false)
    act(() => result.current.onEntered())
    expect(result.current.animate).toBe(false)
  })
})

import { StrictMode } from 'react'
import { act, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { usePauseOnFocus } from './use-pause-on-focus'

function makeDeferred<T = void>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

function makeDeps() {
  const log: string[] = []
  const pauseStage = vi.fn((id: string) => {
    log.push(`pause:${id}`)
    return Promise.resolve()
  })
  const continueStage = vi.fn((id: string) => {
    log.push(`continue:${id}`)
    return Promise.resolve()
  })
  const reviseStage = vi.fn((id: string, t: string) => {
    log.push(`revise:${id}:${t}`)
    return Promise.resolve()
  })
  return { log, pauseStage, continueStage, reviseStage }
}

describe('usePauseOnFocus', () => {
  beforeEach(() => {
    localStorage.clear()
    vi.spyOn(console, 'error').mockImplementation(() => {})
  })
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('reads the persisted preference from localStorage on mount', () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const deps = makeDeps()
    const { result } = renderHook(() => usePauseOnFocus(deps))
    expect(result.current.enabled).toBe(true)
  })

  it('defaults to disabled when nothing is stored', () => {
    const deps = makeDeps()
    const { result } = renderHook(() => usePauseOnFocus(deps))
    expect(result.current.enabled).toBe(false)
  })

  it('setEnabled persists the preference to localStorage', () => {
    const deps = makeDeps()
    const { result } = renderHook(() => usePauseOnFocus(deps))
    act(() => result.current.setEnabled(true))
    expect(result.current.enabled).toBe(true)
    expect(localStorage.getItem('afm.pauseOnFocus')).toBe('true')
    act(() => result.current.setEnabled(false))
    expect(localStorage.getItem('afm.pauseOnFocus')).toBe('false')
  })

  it('onFocus with enabled + running pauses and marks the stage owned', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const deps = makeDeps()
    const { result } = renderHook(() => usePauseOnFocus(deps))
    await act(async () => result.current.onFocus('s1', 'running'))
    expect(deps.pauseStage).toHaveBeenCalledWith('s1')
    expect(result.current.isOwned('s1')).toBe(true)
  })

  it('onFocus does nothing when disabled', async () => {
    const deps = makeDeps()
    const { result } = renderHook(() => usePauseOnFocus(deps))
    await act(async () => result.current.onFocus('s1', 'running'))
    expect(deps.pauseStage).not.toHaveBeenCalled()
    expect(result.current.isOwned('s1')).toBe(false)
  })

  it('onFocus does nothing when the stage is not running', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const deps = makeDeps()
    const { result } = renderHook(() => usePauseOnFocus(deps))
    await act(async () => result.current.onFocus('s1', 'paused'))
    expect(deps.pauseStage).not.toHaveBeenCalled()
    expect(result.current.isOwned('s1')).toBe(false)
  })

  it('handleSend when owned continues THEN revises, in order, and clears ownership', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const deps = makeDeps()
    const { result } = renderHook(() => usePauseOnFocus(deps))
    await act(async () => result.current.onFocus('s1', 'running'))
    deps.log.length = 0

    await act(async () => {
      await result.current.handleSend('s1', 'do X')
    })

    expect(deps.log).toEqual(['continue:s1', 'revise:s1:do X'])
    expect(result.current.isOwned('s1')).toBe(false)
  })

  it('handleSend when not owned calls only reviseStage', async () => {
    const deps = makeDeps()
    const { result } = renderHook(() => usePauseOnFocus(deps))
    await act(async () => {
      await result.current.handleSend('s1', 'plain note')
    })
    expect(deps.continueStage).not.toHaveBeenCalled()
    expect(deps.reviseStage).toHaveBeenCalledWith('s1', 'plain note')
  })

  it('handleSend re-throws when reviseStage rejects (draft preserved)', async () => {
    const deps = makeDeps()
    deps.reviseStage.mockRejectedValueOnce(new Error('409'))
    const { result } = renderHook(() => usePauseOnFocus(deps))
    await expect(result.current.handleSend('s1', 'note')).rejects.toThrow('409')
  })

  it('onBlur with an empty draft continues and clears when owned', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const deps = makeDeps()
    const { result } = renderHook(() => usePauseOnFocus(deps))
    await act(async () => result.current.onFocus('s1', 'running'))
    await act(async () => result.current.onBlur('s1', false))
    expect(deps.continueStage).toHaveBeenCalledWith('s1')
    expect(result.current.isOwned('s1')).toBe(false)
  })

  it('onBlur with a draft does nothing', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const deps = makeDeps()
    const { result } = renderHook(() => usePauseOnFocus(deps))
    await act(async () => result.current.onFocus('s1', 'running'))
    await act(async () => result.current.onBlur('s1', true))
    expect(deps.continueStage).not.toHaveBeenCalled()
    expect(result.current.isOwned('s1')).toBe(true)
  })

  it('resumeNow continues and clears ownership', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const deps = makeDeps()
    const { result } = renderHook(() => usePauseOnFocus(deps))
    await act(async () => result.current.onFocus('s1', 'running'))
    await act(async () => result.current.resumeNow('s1'))
    expect(deps.continueStage).toHaveBeenCalledWith('s1')
    expect(result.current.isOwned('s1')).toBe(false)
  })

  it('setEnabled(false) continues every currently-owned stage', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const deps = makeDeps()
    const { result } = renderHook(() => usePauseOnFocus(deps))
    await act(async () => result.current.onFocus('s1', 'running'))
    await act(async () => result.current.onFocus('s2', 'running'))
    expect(result.current.isOwned('s1')).toBe(true)
    expect(result.current.isOwned('s2')).toBe(true)

    await act(async () => result.current.setEnabled(false))
    expect(deps.continueStage).toHaveBeenCalledWith('s1')
    expect(deps.continueStage).toHaveBeenCalledWith('s2')
    expect(result.current.isOwned('s1')).toBe(false)
    expect(result.current.isOwned('s2')).toBe(false)
  })


  it('handleSend awaits an in-flight pause before continue/revise (High #1: no revise before pause)', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const log: string[] = []
    const paused = makeDeferred()
    const pauseStage = vi.fn((id: string) => {
      log.push(`pause:${id}`)
      return paused.promise
    })
    const continueStage = vi.fn((id: string) => {
      log.push(`continue:${id}`)
      return Promise.resolve()
    })
    const reviseStage = vi.fn((id: string, t: string) => {
      log.push(`revise:${id}:${t}`)
      return Promise.resolve()
    })
    const { result } = renderHook(() => usePauseOnFocus({ pauseStage, continueStage, reviseStage }))

    act(() => result.current.onFocus('s1', 'running'))
    expect(result.current.hasActiveOp('s1')).toBe(true)

    await act(async () => {
      const sending = result.current.handleSend('s1', 'do X')
      expect(log).toEqual(['pause:s1'])
      paused.resolve()
      await sending
    })

    // Порядок строго pause -> continue -> revise.
    expect(log).toEqual(['pause:s1', 'continue:s1', 'revise:s1:do X'])
    // Владение снимает промис, а не polling.
    expect(result.current.hasActiveOp('s1')).toBe(false)
  })

  it('onBlur (empty draft) before pause resolves still resumes once pause settles (High #1)', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const paused = makeDeferred()
    const pauseStage = vi.fn(() => paused.promise)
    const continueStage = vi.fn(() => Promise.resolve())
    const reviseStage = vi.fn(() => Promise.resolve())
    const { result } = renderHook(() => usePauseOnFocus({ pauseStage, continueStage, reviseStage }))

    act(() => result.current.onFocus('s1', 'running'))
    let blurring!: Promise<unknown>
    act(() => {
      result.current.onBlur('s1', false)
      // Resume не должен опередить pause.
      expect(continueStage).not.toHaveBeenCalled()
    })
    await act(async () => {
      blurring = Promise.resolve()
      paused.resolve()
      await blurring
      await Promise.resolve()
    })

    expect(continueStage).toHaveBeenCalledWith('s1')
    // Владение снимает reconcile по observed running.
    expect(result.current.isOwned('s1')).toBe(false)
    act(() => result.current.reconcile([{ id: 's1', status: 'running' }]))
    expect(result.current.hasActiveOp('s1')).toBe(false)
  })

  it('setEnabled(false) before pause resolves still resumes the stage once pause settles (High #1)', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const paused = makeDeferred()
    const pauseStage = vi.fn(() => paused.promise)
    const continueStage = vi.fn(() => Promise.resolve())
    const reviseStage = vi.fn(() => Promise.resolve())
    const { result } = renderHook(() => usePauseOnFocus({ pauseStage, continueStage, reviseStage }))

    act(() => result.current.onFocus('s1', 'running'))
    act(() => {
      result.current.setEnabled(false)
      expect(continueStage).not.toHaveBeenCalled()
    })
    await act(async () => {
      paused.resolve()
      await Promise.resolve()
      await Promise.resolve()
    })

    expect(continueStage).toHaveBeenCalledWith('s1')
    expect(result.current.isOwned('s1')).toBe(false)
    act(() => result.current.reconcile([{ id: 's1', status: 'running' }]))
    expect(result.current.hasActiveOp('s1')).toBe(false)
  })

  it('handleSend tolerates a stale continue rejection and still delivers the note (Medium #3)', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const pauseStage = vi.fn(() => Promise.resolve())
    // Внешний Continue: continue отвечает 400, но заметка должна доставиться.
    const continueStage = vi.fn(() => Promise.reject(new Error('400 not paused')))
    const reviseStage = vi.fn(() => Promise.resolve())
    const { result } = renderHook(() => usePauseOnFocus({ pauseStage, continueStage, reviseStage }))

    await act(async () => result.current.onFocus('s1', 'running'))
    await act(async () => {
      await result.current.handleSend('s1', 'note')
    })

    expect(reviseStage).toHaveBeenCalledWith('s1', 'note')
    expect(result.current.hasActiveOp('s1')).toBe(false)
  })

  it('handleSend keeps ownership when the resume fails and revise cannot proceed (High #2, retry-able)', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const pauseStage = vi.fn(() => Promise.resolve())
    const continueStage = vi.fn(() => Promise.reject(new Error('continue failed')))
    const reviseStage = vi.fn(() => Promise.reject(new Error('revise failed')))
    const { result } = renderHook(() => usePauseOnFocus({ pauseStage, continueStage, reviseStage }))

    await act(async () => result.current.onFocus('s1', 'running'))
    expect(result.current.isOwned('s1')).toBe(true)

    await act(async () => {
      await expect(result.current.handleSend('s1', 'note')).rejects.toThrow('revise failed')
    })

    // Владение сохраняется для повтора.
    expect(result.current.hasActiveOp('s1')).toBe(true)
    expect(result.current.isOwned('s1')).toBe(true)
  })

  it('reconcile: a stale pre-pause running snapshot does NOT drop ownership; a genuine external Continue does (High stale-running)', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const deps = makeDeps()
    const { result } = renderHook(() => usePauseOnFocus(deps))
    await act(async () => result.current.onFocus('s1', 'running'))
    expect(result.current.isOwned('s1')).toBe(true)

    // Устаревший до-паузный 'running' не снимает владение, иначе композер схлопнулся бы.
    act(() => result.current.reconcile([{ id: 's1', status: 'running' }]))
    expect(result.current.isOwned('s1')).toBe(true)

    act(() => result.current.reconcile([{ id: 's1', status: 'paused' }]))
    expect(result.current.isOwned('s1')).toBe(true)

    act(() => result.current.reconcile([{ id: 's1', status: 'running' }]))
    expect(result.current.hasActiveOp('s1')).toBe(false)
  })

  it('resume is single-flight: blur then Resume-now fire only ONE continueStage', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const resumed = makeDeferred()
    const pauseStage = vi.fn(() => Promise.resolve())
    const continueStage = vi.fn(() => resumed.promise as Promise<void>)
    const reviseStage = vi.fn(() => Promise.resolve())
    const { result } = renderHook(() => usePauseOnFocus({ pauseStage, continueStage, reviseStage }))
    await act(async () => result.current.onFocus('s1', 'running'))

    // «Resume now» это blur плюс клик: должен уйти один запрос.
    await act(async () => {
      result.current.onBlur('s1', false)
      result.current.resumeNow('s1')
      await Promise.resolve()
    })
    expect(continueStage).toHaveBeenCalledTimes(1)
    await act(async () => {
      resumed.resolve()
      await Promise.resolve()
    })
  })

  it('continue-success + revise-failure clears ownership (no false paused banner) — High #2', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const pauseStage = vi.fn(() => Promise.resolve())
    const continueStage = vi.fn(() => Promise.resolve())
    const reviseStage = vi.fn(() => Promise.reject(new Error('revise 500')))
    const { result } = renderHook(() => usePauseOnFocus({ pauseStage, continueStage, reviseStage }))
    await act(async () => result.current.onFocus('s1', 'running'))
    await act(async () => {
      await expect(result.current.handleSend('s1', 'note')).rejects.toThrow('revise 500')
    })
    expect(result.current.hasActiveOp('s1')).toBe(false)
  })

  it('toggle-off during an in-flight send does not resurrect ownership after revise fails — High #1/gen', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const revised = makeDeferred()
    const pauseStage = vi.fn(() => Promise.resolve())
    const continueStage = vi.fn(() => Promise.resolve())
    const reviseStage = vi.fn(() => revised.promise)
    const { result } = renderHook(() => usePauseOnFocus({ pauseStage, continueStage, reviseStage }))
    await act(async () => result.current.onFocus('s1', 'running'))

    let sending!: Promise<void>
    await act(async () => {
      sending = result.current.handleSend('s1', 'x').catch(() => {})
      await Promise.resolve()
    })
    await act(async () => {
      result.current.setEnabled(false)
      await Promise.resolve()
    })
    // Просроченный revise не должен воскресить владение.
    await act(async () => {
      revised.reject(new Error('late revise'))
      await sending
      await Promise.resolve()
    })
    expect(result.current.hasActiveOp('s1')).toBe(false)
  })

  it('toggle-off after a successful Send-continue issues NO second continue and does not strand ownership (round5 High)', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const revised = makeDeferred()
    const pauseStage = vi.fn(() => Promise.resolve())
    // Любой второй continue отвечает 400.
    let continueCalls = 0
    const continueStage = vi.fn(() => {
      continueCalls += 1
      return continueCalls === 1 ? Promise.resolve() : Promise.reject(new Error('400 not paused'))
    })
    const reviseStage = vi.fn(() => revised.promise)
    const { result } = renderHook(() => usePauseOnFocus({ pauseStage, continueStage, reviseStage }))
    await act(async () => result.current.onFocus('s1', 'running'))

    let sending!: Promise<void>
    await act(async () => {
      sending = result.current.handleSend('s1', 'x').catch(() => {})
      await Promise.resolve()
      await Promise.resolve() // дать continue (успех) развязаться → resumedRef.add
    })
    await act(async () => {
      result.current.setEnabled(false)
      await Promise.resolve()
    })
    await act(async () => {
      revised.resolve()
      await sending
      await Promise.resolve()
    })
    expect(continueStage).toHaveBeenCalledTimes(1)
    expect(result.current.hasActiveOp('s1')).toBe(false)
  })

  it('reconcile does NOT touch an in-flight (resuming) stage — promises drive it, not polling', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const revised = makeDeferred()
    const pauseStage = vi.fn(() => Promise.resolve())
    const continueStage = vi.fn(() => Promise.resolve())
    const reviseStage = vi.fn(() => revised.promise)
    const { result } = renderHook(() => usePauseOnFocus({ pauseStage, continueStage, reviseStage }))
    await act(async () => result.current.onFocus('s1', 'running'))
    let sending!: Promise<void>
    await act(async () => {
      sending = result.current.handleSend('s1', 'x')
      await Promise.resolve()
    })
    // Иначе композер размонтировался бы во время Send.
    expect(result.current.hasActiveOp('s1')).toBe(true)
    act(() => result.current.reconcile([{ id: 's1', status: 'running' }]))
    expect(result.current.hasActiveOp('s1')).toBe(true)
    await act(async () => {
      revised.resolve()
      await sending
    })
    expect(result.current.hasActiveOp('s1')).toBe(false)
  })

  it('reconcile clears ownership on a terminal status (done)', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const deps = makeDeps()
    const { result } = renderHook(() => usePauseOnFocus(deps))
    await act(async () => result.current.onFocus('s1', 'running'))

    act(() => result.current.reconcile([{ id: 's1', status: 'done' }]))
    expect(result.current.isOwned('s1')).toBe(false)
  })

  it('reconcile leaves ownership intact while the stage stays paused', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const deps = makeDeps()
    const { result } = renderHook(() => usePauseOnFocus(deps))
    await act(async () => result.current.onFocus('s1', 'running'))

    act(() => result.current.reconcile([{ id: 's1', status: 'paused' }]))
    expect(result.current.isOwned('s1')).toBe(true)
  })

  it('setEnabled(false) issues exactly ONE continue per owned stage under StrictMode double-invoke (Low #5)', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const deps = makeDeps()
    const { result } = renderHook(() => usePauseOnFocus(deps), { wrapper: StrictMode })
    await act(async () => result.current.onFocus('s1', 'running'))
    await act(async () => result.current.onFocus('s2', 'running'))

    await act(async () => result.current.setEnabled(false))

    // Повтор апдейтера в StrictMode не даёт лишних запросов.
    expect(deps.continueStage).toHaveBeenCalledTimes(2)
    expect(deps.continueStage).toHaveBeenCalledWith('s1')
    expect(deps.continueStage).toHaveBeenCalledWith('s2')
  })

  it('hasActiveOp stays true from focus through an in-flight send, false only after it resolves (High #2)', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const revised = makeDeferred()
    const pauseStage = vi.fn(() => Promise.resolve())
    const continueStage = vi.fn(() => Promise.resolve())
    const reviseStage = vi.fn(() => revised.promise)
    const { result } = renderHook(() => usePauseOnFocus({ pauseStage, continueStage, reviseStage }))

    await act(async () => result.current.onFocus('s1', 'running'))
    expect(result.current.hasActiveOp('s1')).toBe(true)

    let sending!: Promise<void>
    await act(async () => {
      sending = result.current.handleSend('s1', 'x')
      await Promise.resolve()
    })
    expect(result.current.hasActiveOp('s1')).toBe(true)

    await act(async () => {
      revised.resolve()
      await sending
    })
    expect(result.current.hasActiveOp('s1')).toBe(false)
  })

  it('shouldSuppressAttention mirrors hasActiveOp', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const deps = makeDeps()
    const { result } = renderHook(() => usePauseOnFocus(deps))
    expect(result.current.shouldSuppressAttention('s1')).toBe(false)
    await act(async () => result.current.onFocus('s1', 'running'))
    expect(result.current.shouldSuppressAttention('s1')).toBe(true)
  })

  it.each(['none', 'resume', 'send'] as const)('invalidates a pending pause and its queued %s on a new run', async (queued) => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const oldPause = makeDeferred()
    const newPause = makeDeferred()
    const deps = makeDeps()
    deps.pauseStage.mockReturnValueOnce(oldPause.promise).mockReturnValueOnce(newPause.promise)
    const { result, rerender } = renderHook(({ runEpoch }) => usePauseOnFocus({ ...deps, runEpoch }), { initialProps: { runEpoch: 0 } })
    act(() => result.current.onFocus('s1', 'running'))
    let sent: Promise<void> | undefined
    act(() => {
      if (queued === 'resume') result.current.resumeNow('s1')
      if (queued === 'send') sent = result.current.handleSend('s1', 'old note')
    })
    rerender({ runEpoch: 1 })
    expect(result.current.hasActiveOp('s1')).toBe(false)
    expect(result.current.isOwned('s1')).toBe(false)
    await act(async () => result.current.resumeNow('s1'))
    expect(deps.continueStage).not.toHaveBeenCalled()
    act(() => result.current.onFocus('s1', 'running'))
    expect(deps.pauseStage).toHaveBeenCalledTimes(2)
    await act(async () => { oldPause.resolve(); await sent })
    expect(result.current.isOwned('s1')).toBe(false)
    expect(result.current.hasActiveOp('s1')).toBe(true)
    expect(deps.continueStage).not.toHaveBeenCalled()
    expect(deps.reviseStage).not.toHaveBeenCalled()
    await act(async () => result.current.resumeNow('s1'))
    expect(deps.continueStage).not.toHaveBeenCalled()
    await act(async () => newPause.resolve())
    expect(deps.continueStage).toHaveBeenCalledTimes(1)
    expect(result.current.hasActiveOp('s1')).toBe(false)
  })

  it.each(['resolve', 'reject'] as const)('ignores an old Continue %s after the new run owns the same stage', async (outcome) => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const oldContinue = makeDeferred()
    const deps = makeDeps()
    deps.continueStage.mockReturnValueOnce(oldContinue.promise)
    const { result, rerender } = renderHook(({ runEpoch }) => usePauseOnFocus({ ...deps, runEpoch }), { initialProps: { runEpoch: 0 } })
    await act(async () => result.current.onFocus('s1', 'running'))
    let sent!: Promise<void>
    await act(async () => { sent = result.current.handleSend('s1', 'old note') })
    expect(deps.continueStage).toHaveBeenCalledTimes(1)
    rerender({ runEpoch: 1 })
    await act(async () => result.current.onFocus('s1', 'running'))
    expect(result.current.isOwned('s1')).toBe(true)
    await act(async () => {
      if (outcome === 'resolve') oldContinue.resolve()
      else oldContinue.reject(new Error('old run'))
      await sent
    })
    expect(result.current.isOwned('s1')).toBe(true)
    expect(deps.reviseStage).not.toHaveBeenCalled()
    await act(async () => result.current.resumeNow('s1'))
    expect(deps.continueStage).toHaveBeenCalledTimes(2)
    expect(result.current.hasActiveOp('s1')).toBe(false)
  })

  it('ignores an old Pause rejection while the new run is waiting for its own Pause', async () => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const oldPause = makeDeferred()
    const newPause = makeDeferred()
    const deps = makeDeps()
    deps.pauseStage.mockReturnValueOnce(oldPause.promise).mockReturnValueOnce(newPause.promise)
    const { result, rerender } = renderHook(({ runEpoch }) => usePauseOnFocus({ ...deps, runEpoch }), { initialProps: { runEpoch: 0 } })
    act(() => result.current.onFocus('s1', 'running'))
    rerender({ runEpoch: 1 })
    act(() => result.current.onFocus('s1', 'running'))
    await act(async () => oldPause.reject(new Error('old run')))
    expect(result.current.hasActiveOp('s1')).toBe(true)
    expect(result.current.isOwned('s1')).toBe(false)
    await act(async () => result.current.resumeNow('s1'))
    expect(deps.continueStage).not.toHaveBeenCalled()
    await act(async () => newPause.resolve())
    expect(deps.continueStage).toHaveBeenCalledTimes(1)
  })

  it.each(['resolve', 'reject'] as const)('ignores an old Revise %s after the new run owns the same stage', async (outcome) => {
    localStorage.setItem('afm.pauseOnFocus', 'true')
    const oldRevise = makeDeferred()
    const deps = makeDeps()
    deps.reviseStage.mockReturnValueOnce(oldRevise.promise)
    const { result, rerender } = renderHook(({ runEpoch }) => usePauseOnFocus({ ...deps, runEpoch }), { initialProps: { runEpoch: 0 } })
    await act(async () => result.current.onFocus('s1', 'running'))
    let sent!: Promise<void>
    await act(async () => { sent = result.current.handleSend('s1', 'old note').catch(() => {}) })
    expect(deps.reviseStage).toHaveBeenCalledTimes(1)
    rerender({ runEpoch: 1 })
    await act(async () => result.current.onFocus('s1', 'running'))
    expect(result.current.isOwned('s1')).toBe(true)
    await act(async () => {
      if (outcome === 'resolve') oldRevise.resolve()
      else oldRevise.reject(new Error('old run'))
      await sent
    })
    expect(result.current.isOwned('s1')).toBe(true)
    await act(async () => result.current.resumeNow('s1'))
    expect(deps.continueStage).toHaveBeenCalledTimes(2)
  })
})

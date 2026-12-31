import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { genMeshRequestId } from '../../api/mesh-client'

// Run only while the attempt is current (mounted, same fence, no newer one): late responses change nothing.
export type SubmitHandlers<R> = {
  onSuccess?: (result: R) => void
  onFailure?: (message: string) => void
}

export type RetryableSubmit<P> = {
  pending: boolean
  // null after a success or a fence change.
  error: string | null
  // Retrying the same payload after a failure reuses the key (the server may have committed it).
  // Ignored while one is in flight under the same fence.
  submit: <R>(payload: P, send: (payload: Readonly<P>, requestId: string) => Promise<R>, handlers?: SubmitHandlers<R>) => void
}

type Unsettled = { attempt: number; fence: string; requestId: string }
type Running = { attempt: number; generation: number }

export function errorMessage(err: unknown): string {
  return err instanceof Error ? err.message : 'request failed'
}

// Text typed after the send stays; a draft edited elsewhere is left as is.
export function removeSubmittedText(current: string, submitted: string): string {
  if (current === submitted) return ''
  if (submitted !== '' && current.startsWith(submitted)) return current.slice(submitted.length).replace(/^\s+/, '')
  return current
}

// Payload is plain JSON, same serialization is the same intent. fence: the selection; changing it makes
// in-flight attempts stale.
export function useRetryableSubmit<P extends object>(requestIdPrefix: string, fence = ''): RetryableSubmit<P> {
  // Per fence+payload. A success retires the fence's older intents: the same text later is a new message.
  const unsettledRef = useRef(new Map<string, Unsettled>())
  const latestAttemptRef = useRef(0)
  // The double-submit check must not wait for a re-render.
  const runningRef = useRef<Running | null>(null)
  // Generation bumps on every fence change, so A -> B -> A is a new selection.
  const [selection, setSelection] = useState({ fence, generation: 0 })
  if (selection.fence !== fence) setSelection({ fence, generation: selection.generation + 1 })
  const fenceRef = useRef(fence)
  const generationRef = useRef(selection.generation)
  const mountedRef = useRef(true)
  const [running, setRunningState] = useState<Running | null>(null)
  const [failure, setFailure] = useState<{ generation: number; message: string } | null>(null)

  useLayoutEffect(() => {
    fenceRef.current = selection.fence
    generationRef.current = selection.generation
  }, [selection])

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
    }
  }, [])

  const submit = useCallback(
    <R,>(payload: P, send: (payload: Readonly<P>, requestId: string) => Promise<R>, handlers: SubmitHandlers<R> = {}): void => {
      const startedFence = fenceRef.current
      const startedGeneration = generationRef.current
      if (runningRef.current !== null && runningRef.current.generation === startedGeneration) return
      const snapshot: Readonly<P> = Object.freeze({ ...payload })
      const key = JSON.stringify([startedFence, snapshot])
      const requestId = unsettledRef.current.get(key)?.requestId ?? genMeshRequestId(requestIdPrefix)
      const attempt = ++latestAttemptRef.current
      unsettledRef.current.set(key, { attempt, fence: startedFence, requestId })
      const isCurrent = (): boolean =>
        mountedRef.current && generationRef.current === startedGeneration && latestAttemptRef.current === attempt
      const setRunning = (next: Running | null): void => {
        runningRef.current = next
        setRunningState(next)
      }
      const settle = (): void => {
        if (mountedRef.current && runningRef.current?.attempt === attempt) setRunning(null)
      }

      setRunning({ attempt, generation: startedGeneration })
      setFailure(null)
      send(snapshot, requestId).then(
        (result) => {
          // Only the latest attempt forgets its id, and only older intents are retired: a newer one may be in flight.
          if (unsettledRef.current.get(key)?.attempt === attempt) unsettledRef.current.delete(key)
          for (const [other, entry] of unsettledRef.current) {
            if (entry.fence === startedFence && entry.attempt < attempt) unsettledRef.current.delete(other)
          }
          settle()
          if (isCurrent()) handlers.onSuccess?.(result)
        },
        (err: unknown) => {
          settle()
          if (!isCurrent()) return
          const message = errorMessage(err)
          setFailure({ generation: startedGeneration, message })
          handlers.onFailure?.(message)
        },
      )
    },
    [requestIdPrefix],
  )

  return {
    pending: running !== null && running.generation === selection.generation,
    error: failure !== null && failure.generation === selection.generation ? failure.message : null,
    submit,
  }
}

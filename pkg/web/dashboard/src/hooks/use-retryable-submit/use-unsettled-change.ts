import { useRef } from 'react'
import { MeshApiError } from '../../api/mesh-client'

// Refused, so not applied. A network error or 5xx leaves the outcome unknown.
export function isRejected(err: unknown): boolean {
  return err instanceof MeshApiError && err.status >= 400 && err.status < 500
}

export type UnsettledChange<P> = {
  // Returns the unsettled change for the same action, keeping its request id.
  freeze: (fresh: P) => P
  // A success or refusal settles; a network error or 5xx keeps it.
  track: <R>(request: () => Promise<R>) => Promise<R>
}

// Resent unchanged, so the server answers a committed one with its receipt; rebuilding it would make a new change.
export function useUnsettledChange<P>(same: (a: P, b: P) => boolean): UnsettledChange<P> {
  const unsettledRef = useRef<P | null>(null)
  return {
    freeze(fresh) {
      const unsettled = unsettledRef.current
      const payload = unsettled !== null && same(unsettled, fresh) ? unsettled : fresh
      unsettledRef.current = payload
      return payload
    },
    async track(request) {
      try {
        const result = await request()
        unsettledRef.current = null
        return result
      } catch (err) {
        if (isRejected(err)) unsettledRef.current = null
        throw err
      }
    },
  }
}

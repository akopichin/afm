import { useCallback, useState } from 'react'

// Animates only a last message that differs from the previous committed one.
type Baseline = { token: string | null | undefined; sig: string | null; animate: boolean }

export function useEnteringLast(
  signature: string | null,
  resetToken: string | null,
): { animate: boolean; onEntered: () => void } {
  // undefined differs from any token incl. null, so the first render is a silent baseline.
  const [base, setBase] = useState<Baseline>({ token: undefined, sig: null, animate: false })

  if (base.token !== resetToken) {
    setBase({ token: resetToken, sig: signature, animate: false })
  } else if (signature !== base.sig) {
    const hadPrevious = base.sig !== null
    // Only replacing an existing newest message animates.
    setBase({ token: resetToken, sig: signature, animate: signature !== null && hadPrevious })
  }

  // Functional update: independent of the latest render.
  const onEntered = useCallback(() => setBase((b) => (b.animate ? { ...b, animate: false } : b)), [])

  return { animate: base.animate, onEntered }
}

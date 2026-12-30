import { useEffect, useRef, useState } from "react"

// A wait shows nothing for its first 300ms, so a fast answer shows no
// skeleton, and a skeleton once shown stays at least 300ms, so it never
// flashes. Route changes use the same values (router-options.ts).
export const pendingMs = 300

export function useDelayedPending(pending: boolean, delay = pendingMs, min = pendingMs) {
  const [shown, setShown] = useState(false)
  const since = useRef(0)
  useEffect(() => {
    if (pending === shown) return
    const timer = pending
      ? setTimeout(() => {
          since.current = Date.now()
          setShown(true)
        }, delay)
      : setTimeout(() => setShown(false), since.current + min - Date.now())
    return () => clearTimeout(timer)
  }, [pending, shown, delay, min])
  return shown
}

import { useSyncExternalStore } from "react"

// Matches the stylesheet's breakpoints so a layout branch never disagrees
// with the CSS. Below 64rem the sidebar is gone and the app uses tabs/sheets.
export const MOBILE_QUERY = "(max-width: 63.999rem)"
export const PHONE_QUERY = "(max-width: 47.99rem)"

function matches(query: string): boolean {
  if (typeof globalThis.matchMedia !== "function") return false
  return Boolean(globalThis.matchMedia(query).matches)
}

export function useMedia(query: string): boolean {
  return useSyncExternalStore(
    (change) => {
      if (typeof globalThis.matchMedia !== "function") return () => undefined
      const list = globalThis.matchMedia(query)
      if (!list.addEventListener) return () => undefined
      list.addEventListener("change", change)
      return () => list.removeEventListener("change", change)
    },
    () => matches(query),
    () => false,
  )
}

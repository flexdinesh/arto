import type { Session } from "@/api/client"

const limit = 5

function key(session: Session) {
  return `arto.search.recent:${session.userId}:${session.teamId}`
}

function read(session: Session): string[] {
  try {
    const raw = localStorage.getItem(key(session))
    if (!raw) return []
    const parsed: unknown = JSON.parse(raw)
    return Array.isArray(parsed)
      ? parsed.filter((value): value is string => typeof value === "string").slice(0, limit)
      : []
  } catch {
    return []
  }
}

function write(session: Session, values: string[]) {
  try {
    if (values.length) localStorage.setItem(key(session), JSON.stringify(values))
    else localStorage.removeItem(key(session))
  } catch {
    /* storage can be unavailable; recents are local convenience only */
  }
}

export function readRecentSearches(session: Session) {
  return read(session)
}

export function rememberSearch(session: Session, query: string) {
  const q = query.trim()
  if (!q) return read(session)
  const next = [q, ...read(session).filter((item) => item !== q)].slice(0, limit)
  write(session, next)
  return next
}

export function forgetSearch(session: Session, query: string) {
  const next = read(session).filter((item) => item !== query)
  write(session, next)
  return next
}

export function clearRecentSearches(session: Session) {
  write(session, [])
  return []
}

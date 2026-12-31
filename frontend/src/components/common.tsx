import { Link, type ActiveOptions } from "@tanstack/react-router"
import type { ComponentProps, ReactNode } from "react"
import { RequestError, type Entry } from "@/api/client"
import { Icon } from "./icons"
import { Button } from "./ui/button"
import { hasReader, stringifySearch, type Filters } from "@/urls"
import { rememberOpening } from "./place"

// Settings and Admin use a stricter document policy than the reading app.
// Cross that boundary with a real anchor, including for keyboard activation.
export function sectionDocument() {
  return document.body.hasAttribute("data-section")
}

type AnchorProps = Omit<ComponentProps<"a">, "href" | "ref">

export function ShellLink({
  to,
  section = false,
  search,
  activeOptions,
  ...props
}: AnchorProps & {
  to: string
  section?: boolean
  search?: Pick<Filters, "show" | "q" | "archived">
  activeOptions?: ActiveOptions
}) {
  if (section !== sectionDocument())
    return <a href={to + stringifySearch(search ?? {})} {...props} />
  return <Link to={to} search={search} activeOptions={activeOptions} {...props} />
}

export function EntryLink({
  entry,
  from,
  onClick,
  ...props
}: AnchorProps & { entry: Entry; from?: string }) {
  const search = { from }
  if (sectionDocument() || !hasReader(entry.format))
    return <a href={entry.path + stringifySearch(search)} onClick={onClick} {...props} />
  return (
    <Link
      to="/p/$id"
      params={{ id: entry.path.slice(3) }}
      search={search}
      onClick={(event) => {
        rememberOpening(entry.path, entry.title, entry.format)
        onClick?.(event)
      }}
      {...props}
    />
  )
}
export function Loading() {
  return (
    <main id="main" className="shell-page" aria-busy="true">
      <div className="empty" role="status">
        <span className="visually-hidden">Loading…</span>
        <span className="skeleton-box w-full p-3" />
      </div>
    </main>
  )
}
export function Failure({ error, retry }: { error: unknown; retry: () => void }) {
  const missing = error instanceof RequestError && error.status === 404
  return (
    <main id="main" className="empty empty--error" role="alert">
      <h1 className="empty__title">{missing ? "Page not found" : "Couldn’t load this page"}</h1>
      <p className="empty__actions">
        {!missing && <Button onClick={retry}>Try again</Button>}
        <a className="btn" href="/">
          Artifacts
        </a>
      </p>
    </main>
  )
}

// Who else can open a row's artifact or group. Private is the ordinary case and
// says nothing.
export function Access({ visibility }: { visibility: Entry["visibility"] }) {
  if (visibility === "private") return null
  const link = visibility === "link"
  return (
    <span className="lib-access" title={link ? "Anyone with the link" : "Your team"}>
      <Icon name={link ? "link" : "users"} />
      <span className="visually-hidden">{link ? "Unlisted" : "Team"}</span>
    </span>
  )
}

export const archivedLabels = { include: "With archived", only: "Only archived" } as const

export function Archived() {
  return (
    <span className="lib-archived">
      <Icon name="archive" small />
      Archived
    </span>
  )
}

export function archivedMatches(count: number) {
  return `${count.toLocaleString()} archived ${count === 1 ? "artifact matches" : "artifacts match"}`
}

export function Age({ date, compact = false }: { date: string; compact?: boolean }) {
  const seconds = Math.max(0, (Date.now() - Date.parse(date)) / 1000)
  const [unit, n] =
    seconds >= 86400
      ? ["d", Math.floor(seconds / 86400)]
      : seconds >= 3600
        ? ["h", Math.floor(seconds / 3600)]
        : ["m", Math.floor(seconds / 60)]
  const age = n ? String(n) + unit : "now"
  return (
    <time dateTime={date} title={new Date(date).toUTCString()}>
      {compact ? <span className="rail__recent-age">{age}</span> : null}
      <span className={compact ? "rail__recent-ago" : undefined}>
        {n ? age + " ago" : "Just now"}
      </span>
    </time>
  )
}

export function usableKey(event: KeyboardEvent) {
  return (
    !event.defaultPrevented &&
    !document.documentElement.classList.contains("slides-open") &&
    !event.isComposing &&
    !(
      event.target instanceof Element &&
      event.target.closest("input,textarea,select,[contenteditable=true]")
    )
  )
}

export function Load<T>({
  query,
  children,
  fallback = <Loading />,
}: {
  query: { data?: T; isError: boolean; error: unknown; refetch: () => unknown }
  children: (value: T) => ReactNode
  fallback?: ReactNode
}) {
  if (query.isError) return <Failure error={query.error} retry={query.refetch} />
  if (!query.data) return fallback
  return children(query.data)
}

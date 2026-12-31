import {
  Fragment,
  lazy,
  Suspense,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type MouseEvent,
} from "react"
import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query"
import { Link, useNavigate } from "@tanstack/react-router"
import { useSession, type Entry, type Session, type Library } from "@/api/client"
import { libraryQuery, pageAt } from "@/api/pages"
import { z } from "zod"
import { hasReader, stringifySearch, type Filters } from "./urls"
import { Access, Age, Archived, archivedMatches, EntryLink, Failure, Load } from "./components/common"
import { LibrarySkeleton, libraryTitle } from "./components/skeletons"
import { Format, formatLabel, Icon } from "./components/icons"
import { GroupLinks } from "./components/group-links"
import { Toolbar } from "./components/filters"
import { useLayout, type Layout } from "./components/library-layout"
import { Sketch } from "./components/sketch"
import { Button } from "./components/ui/button"

const GroupLibrary = lazy(() => import("./groups/library"))

export function LibraryPage({ slug, filters }: { slug?: string; filters: Filters }) {
  const query = useSession(slug)
  const layout = useLayout(filters.view)
  const skeleton = <LibrarySkeleton title={libraryTitle(filters.show)} layout={layout} />
  return (
    <Load query={query} fallback={skeleton}>
      {(session) =>
        filters.show ? (
          <Suspense fallback={skeleton}>
            <GroupLibrary session={session} filters={filters} />
          </Suspense>
        ) : (
          <Results
            key={session.userId + "/" + session.teamId}
            session={session}
            filters={filters}
          />
        )
      }
    </Load>
  )
}

type Place = {
  url: string
  returnUrl: string
  user: string
  id: string
  top: number
  offset: number
  // Opened with Enter or assistive activation. Only then does return move
  // focus to the row: script focus after a tap shows a focus ring in Safari.
  keyboard: boolean
}
let last: Place | undefined

// Browser Back from a Go document creates a fresh app. Keep only the row
// coordinates on this history entry. No titles, body content or query cache.
const historyPlace = z.object({
  artoRow: z.object({
    id: z.string(),
    top: z.number(),
    offset: z.number().nonnegative(),
    keyboard: z.boolean().optional(),
  }),
})
function takeRow(url: string, user: string): Place | undefined {
  const saved = historyPlace.safeParse(history.state)
  if (!saved.success) return
  history.replaceState({ ...history.state, artoRow: undefined }, "")
  const { keyboard = false, ...row } = saved.data.artoRow
  return { ...row, keyboard, url, returnUrl: url, user }
}

function Results({ session, filters }: { session: Session; filters: Filters }) {
  const { home, userId } = session
  // Where a row is does not depend on an old link's layout.
  const at = (search: Filters) => home + stringifySearch({ ...search, view: undefined })
  const url = at(filters)
  const layout = useLayout(filters.view)
  const start = Number(filters.offset ?? 0)
  const navigate = useNavigate()
  const more = useRef<HTMLDivElement>(null)
  const query = useInfiniteQuery({
    ...libraryQuery(session, filters),
    placeholderData: keepPreviousData,
  })
  const { hasNextPage, fetchNextPage, isFetching, isFetchNextPageError, isPlaceholderData } = query
  const first = query.data?.pages[0]
  const ready = !!first
  const restored = useRef("")
  const [position, setPosition] = useState<number | null>(null)
  useEffect(() => {
    if (!query.data) return
    let frame = 0
    const update = () => {
      frame = 0
      const rows = Array.from(
        document.querySelectorAll<HTMLElement>("#main [data-item]"),
      )
      if (!rows.length || window.scrollY <= 160) {
        setPosition(null)
        return
      }
      let firstRow = rows.findIndex((row) => row.getBoundingClientRect().bottom > 0)
      if (firstRow < 0) firstRow = 0
      setPosition(start + firstRow + 1)
    }
    const onScroll = () => {
      if (!frame) frame = requestAnimationFrame(update)
    }
    update()
    window.addEventListener("scroll", onScroll, { passive: true })
    window.addEventListener("resize", onScroll)
    return () => {
      if (frame) cancelAnimationFrame(frame)
      window.removeEventListener("scroll", onScroll)
      window.removeEventListener("resize", onScroll)
    }
  }, [query.data, start])
  useEffect(() => {
    if (
      !more.current ||
      !hasNextPage ||
      isFetching ||
      isFetchNextPageError ||
      !("IntersectionObserver" in window)
    )
      return
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) void fetchNextPage()
      },
      { rootMargin: "0px 0px 360px 0px" },
    )
    observer.observe(more.current)
    return () => observer.disconnect()
  }, [fetchNextPage, hasNextPage, isFetching, isFetchNextPageError])

  useLayoutEffect(() => {
    if (!ready || isPlaceholderData || restored.current === url) return
    restored.current = url
    const place = last ?? takeRow(url, userId)
    if (place?.user === userId && (place.url === url || place.returnUrl === url)) {
      if (place.offset !== start) {
        const search = pageAt(filters, place.offset)
        last = { ...place, url: home + stringifySearch({ ...search, view: undefined }) }
        void navigate({ to: home, search, replace: true })
        return
      }
      const top = place.top
      const keyboard = place.keyboard
      const id = place.id
      last = undefined
      // The router resets scroll on the same frame; restore after it so the
      // row the reader left stays under their eyes and their pointer.
      const timer = window.setTimeout(() => {
        const target = document.getElementById("row-" + id)
        if (keyboard && target) target.querySelector("a")?.focus({ preventScroll: true })
        if (target) window.scrollBy(0, target.getBoundingClientRect().top - top)
      }, 0)
      return () => window.clearTimeout(timer)
    }
    const timer = window.setTimeout(() => window.scrollTo(0, 0), 0)
    return () => window.clearTimeout(timer)
  }, [url, userId, ready, isPlaceholderData, home, filters, navigate, start])
  if (query.isError && !isFetchNextPageError)
    return <Failure error={query.error} retry={query.refetch} />
  if (!query.data || !first) return <LibrarySkeleton title="Artifacts" layout={layout} />
  const grouped = !filters.sort
  const earlier = start > 0 && first.items.length > 0 && (
    <Link
      rel="prev"
      className="lib-earlier"
      to={home}
      search={pageAt(filters, Math.max(0, start - first.limit))}
    >
      <Icon name="arrow-up" small />
      Show earlier artifacts
    </Link>
  )
  let previous = ""
  const ids = new Set<string>()
  return (
    <main id="main" className="shell-page lib">
      <title>All artifacts · Arto</title>
      <Toolbar session={session} filters={filters} data={first} />
      <section aria-label="Artifact results" aria-busy={isFetching}>
        {earlier && !grouped && <div className="lib-earlier-row">{earlier}</div>}
        {!first.items.length ? (
          <Empty filters={filters} session={session} data={first} />
        ) : (
          <ul className="lib-list" role="list" aria-label="Artifacts">
            {query.data.pages.flatMap((page) =>
              page.items.map((entry) => {
                if (ids.has(entry.id)) return null
                ids.add(entry.id)
                const age = Date.now() - Date.parse(entry.updatedAt)
                const group =
                  age < 86400000 ? "Last 24 hours" : age < 604800000 ? "Last 7 days" : "Older"
                const heading = grouped && group !== previous
                const firstGroup = !previous
                previous = group
                const origin = pageAt(filters, page.offset)
                return (
                  <Fragment key={entry.id}>
                    {heading && (
                      <li className="lib-group">
                        <div className="lib-group__row">
                          <h2 className="lib-group__title">{group}</h2>
                          {firstGroup && earlier}
                        </div>
                      </li>
                    )}
                    <Row
                      entry={entry}
                      layout={layout}
                      filters={filters}
                      from={stringifySearch(origin).slice(1)}
                      remember={(element, keyboard, leaves) => {
                        last = {
                          url,
                          returnUrl: at(origin),
                          user: userId,
                          id: entry.id,
                          top: element.getBoundingClientRect().top,
                          offset: page.offset,
                          keyboard,
                        }
                        if (leaves) {
                          const { id, top, offset } = last
                          history.replaceState(
                            { ...history.state, artoRow: { id, top, offset, keyboard } },
                            "",
                          )
                        }
                      }}
                    />
                  </Fragment>
                )
              }),
            )}
          </ul>
        )}
        {hasNextPage && (
          <div ref={more} className="pages-end">
            {isFetchNextPageError && <p role="alert">Couldn’t load more artifacts.</p>}
            <Button onClick={() => void fetchNextPage()} disabled={isFetching}>
              {isFetchNextPageError ? "Try again" : isFetching ? "Loading…" : "Next"}
            </Button>
          </div>
        )}
        {!hasNextPage && first.items.length > 0 && (
          <div className="pages-end pages-end--done">
            <span>
              That’s all {first.total.toLocaleString()} {first.total === 1 ? "artifact" : "artifacts"}
            </span>
            <Button variant="quiet" onClick={() => window.scrollTo({ top: 0 })}>
              Back to top
            </Button>
          </div>
        )}
      </section>
      {position !== null && (
        <button
          type="button"
          className="lib-position"
          onClick={() => window.scrollTo({ top: 0 })}
          aria-label={`Artifact ${position} of ${first.total.toLocaleString()}; back to top`}
        >
          {position} of {first.total.toLocaleString()}
        </button>
      )}
    </main>
  )
}

function Row({
  entry: e,
  layout,
  filters,
  from,
  remember,
}: {
  entry: Entry
  layout: Layout
  filters: Filters
  from: string
  remember: (row: HTMLElement, keyboard: boolean, leaves: boolean) => void
}) {
  // Coming back returns to this row, from the artifact or from its group.
  const row = useRef<HTMLLIElement>(null)
  function opened(event: MouseEvent, leaves = false) {
    if (row.current && !event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey)
      remember(row.current, event.detail === 0, leaves)
  }
  const title = (
    <EntryLink entry={e} from={from} onClick={(event) => opened(event, !hasReader(e.format))}>
      {e.title}
    </EntryLink>
  )
  const facts = (
    <div className="lib-facts">
      <span className="lib-kind">
        {layout === "preview" && <Format format={e.format} />}
        {formatLabel(e.format)}
      </span>
      {e.metric && <span className="lib-metric">{e.metric}</span>}
      {e.author && <span className="lib-author">{e.author}</span>}
      <span className="lib-updated">
        <span className={filters.sort ? "lib-updated__label" : "visually-hidden"}>Updated </span>
        <Age date={e.updatedAt} />
      </span>
      <GroupLinks artifact={e.title} groups={e.groups} from={from} onOpen={opened} />
      <Access visibility={e.visibility} />
      {e.status === "draft" && (
        <span className="lib-draft">
          <span className="status status--idle">Draft</span>
        </span>
      )}
      {e.archived && <Archived />}
    </div>
  )
  // A search says why a row matched, in either layout and at any width.
  const summary = e.summary && (filters.q || layout === "preview") && (
    <p className={filters.q ? "lib-summary" : "lib-summary lib-summary--wide"}>{e.summary}</p>
  )
  return (
    <li
      ref={row}
      id={"row-" + e.id}
      className={layout === "preview" ? "lib-row lib-row--preview" : "lib-row"}
      data-item={e.id}
    >
      {layout === "preview" ? (
        <Picture key={e.cover} entry={e} />
      ) : (
        <span className="lib-tile" aria-hidden="true">
          <Format format={e.format} file />
        </span>
      )}
      <div className="cell-title">
        {title}
        {summary}
        {facts}
      </div>
    </li>
  )
}

// The artifact's own picture where it has one: a cover, an image or a diagram.
// Everything else, and a picture that fails, is a sketch of its format.
function Picture({ entry: e }: { entry: Entry }) {
  const [state, setState] = useState<"loading" | "ready" | "failed">("loading")
  if (!e.cover || state === "failed")
    return (
      <div className={"lib-pic format--" + e.format} aria-hidden="true">
        <Sketch format={e.format} id={e.id} count={parseInt(e.metric, 10) || 1} />
      </div>
    )
  return (
    <div
      className={state === "loading" ? "lib-pic lib-pic--loading" : "lib-pic"}
      aria-hidden="true"
    >
      <img
        src={e.cover}
        alt=""
        className={e.format === "mermaid" ? "lib-pic__diagram" : undefined}
        loading="lazy"
        decoding="async"
        referrerPolicy="no-referrer"
        onLoad={() => setState("ready")}
        onError={() => setState("failed")}
      />
    </div>
  )
}

function Empty({ filters, session, data }: { filters: Filters; session: Session; data: Library }) {
  const past = data.total > 0
  const filtered = !!(
    filters.q ||
    filters.type?.length ||
    filters.status ||
    filters.visibility ||
    filters.archived ||
    filters.scope
  )
  const archived = data.archivedTotal
  if (archived && !filtered)
    return (
      <div className="empty">
        <h2 className="empty__title">Everything is archived</h2>
        <p className="empty__text">
          {archived.toLocaleString()} archived {archived === 1 ? "artifact is" : "artifacts are"} hidden
          from the library.
        </p>
        <p className="empty__actions">
          <Link className="btn" to={session.home + "search"} search={{ archived: "only" }}>
            Show archived
          </Link>
        </p>
      </div>
    )
  const rescue = !!filters.q && archived > 0
  return (
    <div className="empty">
      <h2 className="empty__title">
        {past
          ? "Past the last page"
          : filtered
            ? "No artifacts match"
            : session.local
              ? "Create your first artifact"
              : "No artifacts yet"}
      </h2>
      {rescue && <p className="empty__text">{archivedMatches(archived)}.</p>}
      {past || filtered ? (
        <p className="empty__actions">
          {rescue && (
            <Link
              className="btn btn--primary"
              to={session.home}
              search={{ ...filters, offset: undefined, archived: "include" }}
            >
              Show archived
            </Link>
          )}
          <Link
            className="btn"
            to={session.home}
            search={
              past
                ? pageAt(filters, 0)
                : { sort: filters.sort, view: filters.view, scope: filters.scope }
            }
          >
            {past ? "First page" : "Reset filters"}
          </Link>
        </p>
      ) : (
        <>
          <p className="empty__text">
            {session.local
              ? "Ask your agent to save something to your library with the local CLI."
              : "Ask your agent to publish to your library. Drafts and published work land here."}
          </p>
          <p className="empty__actions">
            <a className="btn" href="/settings">
              Settings
            </a>
          </p>
        </>
      )}
    </div>
  )
}

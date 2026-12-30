import { Outlet, useParams } from "@tanstack/react-router"
import { keepPreviousData, useQuery } from "@tanstack/react-query"
import { sessionQuery } from "@/api/client"
import { Failure } from "./common"
import { inHome, PlaceProvider, useLeaf, usePlaceState } from "./place"
import { Shell } from "./shell"
import { RouteSkeleton, Skeleton, type Width } from "./skeletons"

// The layout of every page in one document: the shell mounts once and only
// the route below it changes. A team change keeps the previous session on
// screen until the new one answers, so the rail never unmounts.
export function Layout() {
  const slug = useParams({ strict: false, select: (params) => params.slug })
  // Route loaders revalidate the session; this observer only follows it.
  const session = useQuery({
    ...sessionQuery(slug),
    placeholderData: keepPreviousData,
    staleTime: Infinity,
  })
  const [place, setPlace] = usePlaceState()
  if (session.isError && !session.data)
    return <Failure error={session.error} retry={session.refetch} />
  if (!session.data) return <PendingShell />
  return (
    <PlaceProvider set={setPlace}>
      <Shell session={inHome(session.data, place?.home)} nav={place?.nav}>
        <Outlet />
      </Shell>
    </PlaceProvider>
  )
}

const recent: Width[] = ["xl", "l", "xl", "m", "l", "xl", "l", "m"]

// Go's pending ui-rail with the route's skeleton, before the first session.
export function PendingShell() {
  const nav = useLeaf().staticData?.nav
  const bar = nav === "library" || nav === "media" || nav === "search"
  const tabs = bar || nav === "collection" || nav === "series" || nav === "new-group"
  return (
    <div className="app-shell">
      {bar && (
        <header className="mobile-bar mobile-bar--pending" aria-hidden="true">
          <Skeleton shape="glyph" width="m" />
        </header>
      )}
      <aside className="rail" id="nav" popover="auto" aria-label="Navigation">
        <div className="rail__top">
          <span className="wordmark" aria-hidden="true">
            <svg className="wordmark__mark" viewBox="0 0 32 32" aria-hidden="true">
              <rect className="wordmark__stem" x="21" y="5" width="9" height="22" />
              <circle className="wordmark__bowl" cx="13" cy="16" r="11" />
            </svg>
            <span className="wordmark__name">Arto</span>
          </span>
        </div>
        <section className="rail__group rail__recent" aria-hidden="true">
          <span className="rail__title">Recent</span>
          <ul className="rail__list">
            {recent.map((width, index) => (
              <li key={index}>
                <span className="rail__recent-link">
                  <span className="format">
                    <Skeleton shape="glyph" />
                  </span>
                  <span className="rail__recent-label">
                    <Skeleton width={width} />
                  </span>
                </span>
              </li>
            ))}
          </ul>
        </section>
        {document.body.hasAttribute("data-signed-in") && (
          <div className="rail__foot" aria-hidden="true">
            <span className="user-menu__toggle">
              <Skeleton shape="glyph" />
              <Skeleton width="m" />
            </span>
          </div>
        )}
      </aside>
      <div className={"app-shell__main" + (tabs ? " has-tabbar" : "")}>
        <RouteSkeleton />
      </div>
      {tabs && (
        <nav className="tabbar tabbar--pending" aria-hidden="true">
          {[1, 2, 3, 4].map((n) => (
            <span className="tabbar__item" key={n}>
              <Skeleton shape="glyph" />
              <Skeleton width="xs" />
            </span>
          ))}
        </nav>
      )}
    </div>
  )
}

import {
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type ComponentProps,
  type ReactNode,
} from "react"
import { useLocation, useRouter } from "@tanstack/react-router"
import { responses, useData, type Session } from "@/api/client"
import { stringifySearch, type Filters } from "@/urls"
import { Age, EntryLink, sectionDocument, ShellLink } from "./common"
import { searchText, useLeaf, useNavCurrent, type NavArea, type NavCurrent } from "./place"
import { Format, formatLabel, Icon } from "./icons"
import { useMedia, MOBILE_QUERY } from "@/lib/responsive"
import { Button } from "./ui/button"
import { Search, SearchButton } from "./search"
import { Popover, PopoverContent, PopoverTrigger } from "./ui/popover"
import { Sheet, SheetContent } from "./ui/sheet"

// The sidebar's hidden state lives on <html> (theme.js sets it before first
// paint). This button and js/rail.js, whose edge hides it when dragged past
// the minimum, announce changes with "arto:rail".
const railHidden = () => document.documentElement.hasAttribute("data-rail-collapsed")
function onRail(change: () => void) {
  document.addEventListener("arto:rail", change)
  return () => document.removeEventListener("arto:rail", change)
}

export function Navigation() {
  const hidden = useSyncExternalStore(onRail, railHidden)
  function collapse() {
    const collapsed = document.documentElement.toggleAttribute("data-rail-collapsed")
    try {
      if (collapsed) localStorage.setItem("arto-rail", "collapsed")
      else localStorage.removeItem("arto-rail")
    } catch {
      /* Per-page setting when storage is unavailable. */
    }
    document.dispatchEvent(new CustomEvent("arto:rail", { detail: { collapsed } }))
  }
  return (
    <Button
      variant="icon"
      className="nav-toggle nav-toggle--rail"
      aria-controls="nav"
      aria-expanded={!hidden}
      aria-label="Navigation"
      onClick={collapse}
    >
      <Icon name="menu" />
    </Button>
  )
}

type Area = "settings" | "admin"

// A rail destination. The rail, not the router's URL matching, decides which
// destination is current: every route names its own in static data.
function RailLink({
  to,
  search,
  section = false,
  area,
  current,
  onClick,
  ...props
}: Omit<ComponentProps<"a">, "href" | "ref" | "aria-current"> & {
  to: string
  search?: Pick<Filters, "show">
  section?: boolean
  area: NavArea
  current?: NavCurrent
}) {
  const router = useRouter()
  const state = current?.area === area ? (current.page ? "page" : true) : undefined
  if (section !== sectionDocument())
    return (
      <a
        href={to + stringifySearch(search ?? {})}
        aria-current={state}
        onClick={onClick}
        {...props}
      />
    )
  return (
    <a
      href={router.buildLocation({ to, search: search ?? {} }).href}
      aria-current={state}
      onClick={(event) => {
        onClick?.(event)
        if (
          event.defaultPrevented ||
          event.button !== 0 ||
          event.metaKey ||
          event.ctrlKey ||
          event.shiftKey ||
          event.altKey
        )
          return
        event.preventDefault()
        void router.navigate({ to, search: search ?? {} })
      }}
      {...props}
    />
  )
}

export function initials(name: string) {
  return name
    .split(/\s+/)
    .slice(0, 2)
    .map((part) => part[0])
    .join("")
    .toUpperCase()
}

// The account actions, shared by the desktop popover and the mobile sheet.
function AccountBody({
  session,
  current,
  onNavigate,
}: {
  session: Session
  current?: NavCurrent
  onNavigate?: () => void
}) {
  return (
    <>
      <ul className="user-menu__list">
        {session.home !== "/admin" && (
          <li>
            <RailLink
              section
              className="user-menu__item"
              to="/settings"
              area="settings"
              current={current}
              onClick={onNavigate}
            >
              <Icon name="settings" />
              Settings
            </RailLink>
          </li>
        )}
        {session.admin && (
          <li>
            <RailLink
              section
              className="user-menu__item"
              to="/admin"
              area="admin"
              current={current}
              onClick={onNavigate}
            >
              <Icon name="shield" />
              Admin
            </RailLink>
          </li>
        )}
      </ul>
      <div className="user-menu__theme">
        Theme
        <div
          className="theme-switch theme-switch--labels"
          role="group"
          aria-label="Color theme"
          data-theme-switch=""
        >
          {["System", "Light", "Dark"].map((label) => (
            <Button
              key={label}
              variant="plain"
              className="theme-switch__btn"
              data-theme-set={label.toLowerCase()}
              aria-pressed={
                (document.documentElement.dataset.theme ?? "system") === label.toLowerCase()
              }
            >
              {label}
            </Button>
          ))}
        </div>
      </div>
      <form method="post" action="/logout" className="user-menu__logout">
        <Button variant="plain" type="submit" className="user-menu__item">
          <Icon name="log-out" />
          Log out
        </Button>
      </form>
    </>
  )
}

function Account({ session, current }: { session: Session; current?: NavCurrent }) {
  return (
    <section
      id="account-menu"
      popover="auto"
      className="user-menu__panel user-menu__panel--rail"
      aria-label="Account options"
    >
      <div className="user-menu__identity">{session.displayName}</div>
      <AccountBody session={session} current={current} />
    </section>
  )
}
// Mounted once by a layout route. Pages swap only the main region below it.
export function Shell({
  session,
  children,
  nav,
}: {
  session: Session
  children: ReactNode
  nav?: NavArea
}) {
  const { displayName, home, teamId, teams, local } = session
  const mobile = useMedia(MOBILE_QUERY)
  const [accountOpen, setAccountOpen] = useState(false)
  const [teamOpen, setTeamOpen] = useState(false)
  const current = useNavCurrent({ nav })
  const section: Area | undefined =
    current?.area === "settings" || current?.area === "admin" ? current.area : undefined
  const leaf = useLeaf()
  const route = leaf.staticData?.nav
  const q =
    (route === "library" || route === "search") && !searchText(leaf.search, "show")
      ? (searchText(leaf.search, "q") ?? "")
      : ""
  const teamless = home === "/admin"
  const team = teams.find((t) => t.id === teamId)
  const showMobileBar =
    mobile &&
    !teamless &&
    (route === "library" || route === "media" || route === "search")
  const showTabs =
    mobile &&
    !teamless &&
    !!route &&
    ["library", "collection", "series", "new-group", "media", "search"].includes(route)
  const activeTab =
    route === "search"
      ? "search"
      : route === "library"
        ? searchText(leaf.search, "show") === "collections" ||
          searchText(leaf.search, "show") === "series"
          ? "collections"
          : "artifacts"
        : route === "collection" || route === "series" || route === "new-group"
          ? "collections"
          : route === "media"
            ? "media"
            : undefined
  const teamLabel = team && (
    <>
      <span className="visually-hidden">Team: </span>
      <Icon name="users" small />
      <span className="team-switch__name">{team.name}</span>
    </>
  )
  const recent = useData(session, home + "_/api/v1/recent", responses.recent, "read", !teamless)
  const media = useLocation({ select: (location) => location.pathname.startsWith(home + "media") })
  const here = useLocation({ select: (location) => location.href })
  const path = useLocation({ select: (location) => location.pathname })
  // Recent stays on screen while it refreshes after a page change. Personal
  // Recent is reused while fresh; shared rows refresh after each page change.
  const { refetch, isStale } = recent
  const visited = useRef(path)
  useEffect(() => {
    if (visited.current === path) return
    visited.current = path
    if (!teamless && isStale) void refetch()
  }, [path, refetch, isStale, teamless])
  useEffect(() => {
    const open = () => setAccountOpen(true)
    document.addEventListener("arto:account", open)
    return () => document.removeEventListener("arto:account", open)
  }, [])
  useEffect(() => {
    const close = () => {
      for (const id of ["account-menu", "nav"]) {
        const panel = document.getElementById(id)
        if (panel?.matches(":popover-open")) panel.hidePopover()
      }
    }
    close()
    const wide = matchMedia("(min-width: 64rem)")
    wide.addEventListener("change", close)
    return () => wide.removeEventListener("change", close)
  }, [here])
  if (teamless && !section)
    return (
      <>
        <a className="skip-link" href="#main">
          Skip to content
        </a>
        {children}
      </>
    )
  function account(compact = false) {
    return (
      <Button
        variant="plain"
        className={compact ? "user-menu__toggle user-menu__toggle--compact" : "user-menu__toggle"}
        popoverTarget="account-menu"
        aria-label={"Account for " + displayName}
      >
        <span
          className="avatar avatar--sm"
          aria-hidden="true"
          data-initials={displayName
            .split(/\s+/)
            .slice(0, 2)
            .map((part) => part[0])
            .join("")
            .toUpperCase()}
        />
        {!compact && (
          <>
            <span className="user-menu__name">{displayName}</span>
            <Icon name="chevrons-up-down" small />
          </>
        )}
      </Button>
    )
  }
  return (
    <>
      <a className="skip-link" href="#main">
        Skip to content
      </a>
      <div className="app-shell">
        {showMobileBar && (
            <header className="mobile-bar">
              {session.teamsEnabled && team ? (
                <button
                  className="mobile-bar__workspace"
                  type="button"
                  onClick={() => setTeamOpen(true)}
                  aria-label={"Workspace: " + team.name}
                >
                  <Icon name="users" small />
                  <span>{team.name}</span>
                  {teams.length > 1 && <Icon name="chevron-down" small />}
                </button>
              ) : (
                <ShellLink
                  section={teamless}
                  className="wordmark mobile-bar__brand"
                  to={home}
                  aria-label="Arto, home"
                >
                  <svg className="wordmark__mark" viewBox="0 0 32 32" aria-hidden="true">
                    <rect className="wordmark__stem" x="21" y="5" width="9" height="22" />
                    <circle className="wordmark__bowl" cx="13" cy="16" r="11" />
                  </svg>
                  <span className="wordmark__name">Arto</span>
                </ShellLink>
              )}
              <span className="mobile-bar__spacer" />
              {!local ? (
                <Button
                  variant="plain"
                  className="mobile-bar__account"
                  onClick={() => setAccountOpen(true)}
                  aria-label={"Account for " + displayName}
                >
                  <span className="avatar avatar--sm" aria-hidden="true" data-initials={initials(displayName)} />
                </Button>
              ) : (
                <ShellLink
                  section
                  className="icon-btn mobile-bar__settings"
                  to="/settings"
                  aria-label="Settings"
                >
                  <Icon name="settings" />
                </ShellLink>
              )}
            </header>
        )}
        <aside className="rail" id="nav" popover="auto" aria-label="Navigation">
          <div className="rail__top">
            <Button
              variant="icon"
              className="nav-toggle rail__close"
              popoverTarget="nav"
              popoverTargetAction="hide"
              aria-label="Close navigation"
            >
              <Icon name="menu" />
            </Button>
            <ShellLink section={teamless} className="wordmark" to={home} aria-label="Arto, home">
              <svg className="wordmark__mark" viewBox="0 0 32 32" aria-hidden="true">
                <rect className="wordmark__stem" x="21" y="5" width="9" height="22" />
                <circle className="wordmark__bowl" cx="13" cy="16" r="11" />
              </svg>
              <span className="wordmark__name">Arto</span>
            </ShellLink>
            {!local && account(true)}
          </div>
          {session.teamsEnabled && team && (
            <div className="rail__team">
              <div className="pick team-switch">
                {teams.length === 1 ? (
                  <span className="team-switch__toggle" title={team.name}>
                    {teamLabel}
                  </span>
                ) : (
                  <Popover>
                    <PopoverTrigger className="team-switch__toggle" title={team.name}>
                      {teamLabel}
                      <Icon name="chevron-down" small className="team-switch__chevron" />
                    </PopoverTrigger>
                    <PopoverContent aria-label="Switch team" className="team-switch__panel">
                      {teams.map((t) => (
                        <a
                          className="team-switch__item"
                          key={t.id}
                          href={"/t/" + t.slug + (media ? "/media" : "/")}
                          aria-current={t.id === teamId ? "page" : undefined}
                        >
                          <span className="team-switch__label">{t.name}</span>
                          {t.admin && (
                            <span className="status-group--sm">
                              <span className="status status--plain">Admin</span>
                            </span>
                          )}
                          {t.id === teamId && (
                            <Icon name="check" small className="team-switch__check" />
                          )}
                        </a>
                      ))}
                    </PopoverContent>
                  </Popover>
                )}
              </div>
            </div>
          )}
          {!teamless && (
            <>
              <Search
                key={home + "?" + q}
                box
                session={session}
                initial={q}
                recent={recent.data?.items ?? []}
              />
              <SearchButton rail />
              <nav className="rail__group" aria-label="Primary">
                <ul className="rail__list">
                  <li>
                    <RailLink className="rail__link" to={home} area="artifacts" current={current}>
                      <Icon name="layers" />
                      <span className="rail__text">Artifacts</span>
                    </RailLink>
                  </li>
                  <li>
                    <RailLink
                      className="rail__link"
                      to={home}
                      search={{ show: "collections" }}
                      area="collections"
                      current={current}
                    >
                      <Icon name="folder" />
                      Collections
                    </RailLink>
                  </li>
                  <li>
                    <RailLink
                      className="rail__link"
                      to={home}
                      search={{ show: "series" }}
                      area="series"
                      current={current}
                    >
                      <Icon name="series" />
                      Series
                    </RailLink>
                  </li>
                  <li>
                    <RailLink
                      className="rail__link"
                      to={home + "media"}
                      area="media"
                      current={current}
                    >
                      <Icon name="images" />
                      Media
                    </RailLink>
                  </li>
                  {local && (
                    <li>
                      <RailLink
                        section
                        className="rail__link"
                        to="/settings"
                        area="settings"
                        current={current}
                      >
                        <Icon name="settings" />
                        Settings
                      </RailLink>
                    </li>
                  )}
                </ul>
              </nav>
            </>
          )}
          {!!recent.data?.items.length && (
            <section className="rail__group rail__recent" aria-label="Recent">
              <h2 className="rail__title">Recent</h2>
              <ul className="rail__list">
                {recent.data.items.map((entry) => (
                  <li key={entry.id}>
                    <EntryLink entry={entry} className="rail__recent-link" title={entry.title}>
                      <Format format={entry.format} />
                      <span className="rail__recent-label">{entry.title}</span>
                      <span className="rail__recent-facts">
                        <span className="rail__recent-kind">{formatLabel(entry.format)}</span>
                        <span className="rail__recent-metric">{entry.metric}</span>
                        <Age date={entry.updatedAt} compact />
                      </span>
                    </EntryLink>
                  </li>
                ))}
              </ul>
            </section>
          )}
          {!local && <div className="rail__foot">{account()}</div>}
        </aside>
        {/* The sidebar's edge: js/rail.js drags, steps and remembers the width. */}
        <div
          className="rail-resize"
          role="separator"
          aria-orientation="vertical"
          aria-controls="nav"
          aria-label="Resize navigation"
          tabIndex={0}
          data-rail-resize=""
        />
        <div className={"app-shell__main" + (showTabs ? " has-tabbar" : "")}>{children}</div>
        {showTabs && (
          <nav className="tabbar" aria-label="Primary navigation">
            <ShellLink
              className="tabbar__item"
              to={home}
              activeOptions={{ exact: true }}
              aria-label="Artifacts"
              aria-current={activeTab === "artifacts" ? "page" : undefined}
            >
              <Icon name="layers" />
              <span className="tabbar__label">Artifacts</span>
            </ShellLink>
            <ShellLink
              className="tabbar__item"
              to={home + "search"}
              activeOptions={{ exact: true }}
              aria-label="Search artifacts"
              aria-current={activeTab === "search" ? "page" : undefined}
              onClick={() => {
                if (route === "search") {
                  document.getElementById("search-page-input")?.focus()
                } else {
                  try {
                    sessionStorage.setItem("arto-focus-search", "1")
                  } catch {
                    /* focus is a convenience */
                  }
                }
              }}
            >
              <Icon name="search" />
              <span className="tabbar__label">Search</span>
            </ShellLink>
            <ShellLink
              className="tabbar__item"
              to={home}
              search={{ show: "collections" }}
              aria-label="Collections"
              aria-current={activeTab === "collections" ? "page" : undefined}
            >
              <Icon name="folder" />
              <span className="tabbar__label">Collections</span>
            </ShellLink>
            <ShellLink
              className="tabbar__item"
              to={home + "media"}
              aria-label="Media"
              aria-current={activeTab === "media" ? "page" : undefined}
            >
              <Icon name="images" />
              <span className="tabbar__label">Media</span>
            </ShellLink>
          </nav>
        )}
      </div>
      {!local && <Account session={session} current={current} />}
      {mobile && !local && (
        <Sheet open={accountOpen} onOpenChange={setAccountOpen}>
          <SheetContent title="Account" about={displayName}>
            <div className="account-sheet__body">
              <AccountBody
                session={session}
                current={current}
                onNavigate={() => setAccountOpen(false)}
              />
            </div>
          </SheetContent>
        </Sheet>
      )}
      {mobile && !teamless && teams.length > 0 && (
        <Sheet open={teamOpen} onOpenChange={setTeamOpen}>
          <SheetContent title="Switch workspace" about="Content and search follow the workspace">
            <div className="sheet__list">
              {teams.map((t) => (
                <a
                  className="sheet__option"
                  key={t.id}
                  href={"/t/" + t.slug + (media ? "/media" : "/")}
                  aria-current={t.id === teamId ? "page" : undefined}
                  onClick={() => setTeamOpen(false)}
                >
                  <span className="sheet__mark">
                    <Icon name="users" />
                  </span>
                  <span>
                    <span className="sheet__name">{t.name}</span>
                    {t.admin && <span className="sheet__fact">Admin</span>}
                  </span>
                  {t.id === teamId && <Icon name="check" small />}
                </a>
              ))}
            </div>
            <div className="sheet__foot">
              <ShellLink
                section
                className="btn"
                to={home + "settings"}
                aria-label="Team settings"
                onClick={() => setTeamOpen(false)}
              >
                <Icon name="settings" small />
                Team settings
              </ShellLink>
            </div>
          </SheetContent>
        </Sheet>
      )}
      {!teamless && (
        <Search
          key={home + "?" + q}
          session={session}
          initial={q}
          recent={recent.data?.items ?? []}
        />
      )}
    </>
  )
}

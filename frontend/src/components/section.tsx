import { Link, useLocation } from "@tanstack/react-router"
import { useLayoutEffect, useRef, type ReactNode } from "react"
import { Icon } from "./icons"
import type { Session } from "@/api/client"
import { edges } from "@/readers/presentation/overflow"
import { SearchButton } from "./search"
import { initials, Navigation } from "./shell"
import { Button } from "./ui/button"
import { SectionBody, Skeleton } from "./skeletons"

function sections({ local, teamsEnabled, teams }: Session, admin: boolean) {
  if (admin)
    return [
      { label: "Overview", to: "/admin" },
      { label: "Users", to: "/admin/users" },
      teamsEnabled
        ? { label: "Teams", to: "/admin/teams" }
        : { label: "Invites", to: "/admin/invites" },
      { label: "Settings", to: "/admin/settings" },
    ]
  return [
    { label: local ? "Appearance" : "Profile", to: "/settings" },
    { label: "Personas", to: "/settings/personas" },
    local
      ? { label: "Agents", to: "/settings/agents" }
      : { label: "Connected apps", to: "/settings/connections" },
    { label: "Notifications", to: "/settings/notifications" },
    ...(teamsEnabled
      ? teams.map((team) => ({ label: team.name, to: "/t/" + team.slug + "/settings" }))
      : []),
  ]
}

export function Section({
  session,
  area,
  title,
  children,
  actions,
}: {
  session: Session
  area: "settings" | "team" | "admin"
  // Without a title the page is still loading: its bar and tabs stay real.
  title?: string
  children?: ReactNode
  actions?: ReactNode
}) {
  const admin = area === "admin"
  const label = admin ? "Admin" : "Settings"
  const tabs = sections(session, admin)
  const path = useLocation({ select: (location) => location.pathname })
  // The first tab is the area root. Only the other tabs can have detail pages.
  const parent = tabs.slice(1).find(({ to }) => path.startsWith(to + "/"))
  const back = (() => {
    if (admin) {
      if (path === "/admin") {
        if (session.home === "/admin") return null
        return { to: session.home, label: "Back to Artifacts" }
      }
      if (/^\/admin\/teams\/[^/]+$/.test(path)) return { to: "/admin/teams", label: "Back to Teams" }
      return { to: "/admin", label: "Back to Admin" }
    }
    if (/^\/settings\/personas\/[^/]+$/.test(path))
      return { to: "/settings/personas", label: "Back to Personas" }
    const removal = /^\/t\/([^/]+)\/settings\/members\/[^/]+\/remove$/.exec(path)
    if (removal) return { to: "/t/" + removal[1] + "/settings", label: "Back to team settings" }
    return { to: session.home, label: "Back to Artifacts" }
  })()
  const list = useRef<HTMLUListElement>(null)
  useLayoutEffect(() => {
    const nav = list.current
    if (!nav) return
    const reveal = () => {
      const current = nav.querySelector("[aria-current]")?.getBoundingClientRect()
      const box = nav.getBoundingClientRect()
      if (current && (current.left < box.left || current.right > box.right))
        nav.scrollLeft += current.left - box.left - (box.width - current.width) / 2
      edges(nav)
    }
    reveal()
    if (!window.ResizeObserver) return
    const observer = new ResizeObserver(reveal)
    observer.observe(nav)
    return () => observer.disconnect()
  }, [path, session])

  return (
    <>
      <title>{(title ?? label) + " · Arto" + (admin ? " admin" : "")}</title>
      <main
        id="main"
        className={admin ? "admin-main" : "settings__main"}
        aria-busy={title === undefined || undefined}
      >
        <header className="page-head">
          <Navigation />
          {back && (
            <Link
              className="icon-btn page-head__back section-back"
              to={back.to}
              aria-label={back.label}
            >
              <Icon name="arrow-left" />
            </Link>
          )}
          <div className="page-head__text">
            {title === undefined ? (
              // The page's own heading arrives with its data; the area stays.
              <p className="page-head__title">
                {parent ? (
                  <>
                    <span className="page-head__area">
                      {label} <span aria-hidden="true">/</span>{" "}
                    </span>
                    <Skeleton shape="control" />
                  </>
                ) : (
                  label
                )}
              </p>
            ) : (
              <h1 className="page-head__title">
                {parent ? (
                  <>
                    <span className="page-head__area">
                      {label} <span aria-hidden="true">/</span>{" "}
                    </span>
                    {title}
                  </>
                ) : (
                  <>
                    {label}
                    <span className="visually-hidden">: {title}</span>
                  </>
                )}
              </h1>
            )}
          </div>
          <div className="page-head__actions">
            {session.home !== "/admin" && <SearchButton />}
            {!session.local && (
              <Button
                variant="plain"
                className="section-account"
                popoverTarget="account-menu"
                aria-label={"Account for " + session.displayName}
                onClick={(event) => {
                  if (matchMedia("(max-width: 63.999rem)").matches) {
                    event.preventDefault()
                    document.dispatchEvent(new CustomEvent("arto:account"))
                  }
                }}
              >
                <span
                  className="avatar avatar--sm"
                  aria-hidden="true"
                  data-initials={initials(session.displayName)}
                />
              </Button>
            )}
            {actions}
          </div>
        </header>
        <nav className="section-nav" aria-label={label}>
          <ul
            ref={list}
            className="section-nav__list"
            onScroll={(event) => edges(event.currentTarget)}
          >
            {tabs.map((tab) => (
              <li key={tab.to}>
                <Link
                  className="section-nav__link"
                  to={tab.to}
                  activeOptions={{ exact: true, includeSearch: false }}
                  aria-current={tab === parent ? true : undefined}
                >
                  {tab.label}
                </Link>
              </li>
            ))}
          </ul>
        </nav>
        {title === undefined ? (
          <SectionBody />
        ) : admin ? (
          children
        ) : (
          <div className="settings__body">{children}</div>
        )}
      </main>
    </>
  )
}

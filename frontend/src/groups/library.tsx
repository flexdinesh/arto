import { Fragment, useState } from "react"
import { Link } from "@tanstack/react-router"
import { keepPreviousData } from "@tanstack/react-query"
import { useRead, type Session } from "@/api/client"
import { groupFilters, groupsQuery } from "@/api/pages"
import { useDelayedPending } from "@/components/pending"
import { Access, Age, Load } from "@/components/common"
import { LibrarySkeleton, libraryTitle } from "@/components/skeletons"
import { Icon } from "@/components/icons"
import { LayoutToggle, useLayout } from "@/components/library-layout"
import { SearchButton } from "@/components/search"
import { Stack } from "@/components/sketch"
import { Navigation } from "@/components/shell"
import { Popover, PopoverTrigger, PopoverContent, PopoverClose } from "@/components/ui/popover"
import { Sheet, SheetContent } from "@/components/ui/sheet"
import { Button } from "@/components/ui/button"
import { useMedia, MOBILE_QUERY } from "@/lib/responsive"
import { stringifySearch, type Filters } from "@/urls"
import type { GroupLibrary } from "./schema"
import { accessLabels, sortLabels } from "./tools"

type Props = { session: Session; filters: Filters }

export default function Groups({ session, filters }: Props) {
  const f = groupFilters(session, filters)
  // A filter change keeps the current list until its skeleton is due.
  const query = useRead({ ...groupsQuery(session, filters), placeholderData: keepPreviousData })
  const waiting = useDelayedPending(query.isPlaceholderData)
  const layout = useLayout(f.view)
  const skeleton = <LibrarySkeleton title={libraryTitle(f.show)} layout={layout} />
  if (waiting) return skeleton
  return (
    <Load query={query} fallback={skeleton}>
      {(data) => <Results session={session} filters={f} data={data} />}
    </Load>
  )
}

function Results({
  session,
  filters: f,
  data,
}: {
  session: Session
  filters: Filters
  data: GroupLibrary
}) {
  const { home, teamsEnabled, local } = session
  const mobile = useMedia(MOBILE_QUERY)
  const [filtersOpen, setFiltersOpen] = useState(false)
  const { items, total, offset, limit } = data
  const series = f.show === "series",
    kind = series ? "series" : "collection"
  const title = series ? "Series" : "Collections"
  const icon = series ? "series" : "folder"
  const from = stringifySearch(f).slice(1)
  const layout = useLayout(f.view)
  const filtered = !!(f.visibility || f.scope || offset)
  const team = session.teams.find((t) => t.id === session.teamId)
  const create = home + "groups/new"
  const order = f.sort === "published" || !f.sort ? "updated" : f.sort
  function option<K extends keyof Filters>(label: string, key: K, value: Filters[K]) {
    return { label, patch: { [key]: value }, current: f[key] === value }
  }
  const choices = []
  if (teamsEnabled)
    choices.push({
      name: "Show",
      options: [option("All", "scope", undefined), option("Mine", "scope", "mine")],
    })
  if (!local)
    choices.push({
      name: "Access",
      options: [
        option("All", "visibility", undefined),
        option(accessLabels.private, "visibility", "private"),
        ...(teamsEnabled ? [option(accessLabels.team, "visibility", "team")] : []),
        option(accessLabels.link, "visibility", "link"),
      ],
    })
  choices.push(
    {
      name: "Sort by",
      options: [
        option(sortLabels.updated, "sort", undefined),
        option(sortLabels.created, "sort", "created"),
        option(sortLabels.title, "sort", "title"),
      ],
    },
  )
  let previous = ""
  const page = (at: number) => ({ ...f, offset: at > 0 ? String(at) : undefined })
  const filterCount = Number(!!f.visibility) + Number(!!f.scope)
  const filterBody = (
    <div className="lib__sheet-body">
      {choices.map(({ name, options }) => (
        <div key={name} className="lib__group">
          <span className="field__label">{name}</span>
          <nav className="segmented" aria-label={name}>
            {options.map((o) => (
              <Link
                key={o.label}
                to={home}
                search={{ ...f, offset: undefined, ...o.patch }}
                activeOptions={{ exact: true }}
                aria-current={o.current ? "page" : undefined}
              >
                {o.label}
              </Link>
            ))}
          </nav>
        </div>
      ))}
    </div>
  )
  const mobileHead = (
    <header className="lib-mobile">
      <h1 className="visually-hidden">{title}</h1>
      <nav className="lib-mobile__tabs" aria-label="Collections and series">
        {(["collections", "series"] as const).map((show) => (
          <Link
            key={show}
            to={home}
            search={{ ...f, show, offset: undefined }}
            activeOptions={{ exact: true }}
            aria-current={f.show === show ? "page" : undefined}
          >
            {libraryTitle(show)}
            {f.show === show && (
              <span className="lib-mobile__count">{total.toLocaleString()}</span>
            )}
          </Link>
        ))}
      </nav>
      <div className="lib-mobile__controls">
        <Button
          variant="default"
          className="lib-mobile__button"
          onClick={() => setFiltersOpen(true)}
          aria-label={filterCount > 0 ? "Filters, " + filterCount + " set" : "Filters"}
          aria-haspopup="dialog"
        >
          <Icon name="filter" small />
          <span className="lib-mobile__label">Filters</span>
          {filterCount > 0 && <span className="badge">{filterCount}</span>}
        </Button>
        <LayoutToggle home={home} filters={f} />
        <Link
          className="btn btn--primary lib-mobile__button"
          to={create}
          search={{ kind, from }}
          aria-label={"New " + kind}
        >
          <Icon name="plus" small />
          <span className="lib-mobile__label">New {kind}</span>
        </Link>
      </div>
    </header>
  )
  return (
    <main className="shell-page lib" id="main">
      <title>{title + " · Arto"}</title>
      {mobile ? mobileHead : <header className="page-head lib__heading">
        <Navigation />
        <div className="page-head__text">
          <h1 className="page-head__title">{title}</h1>
          <span className="page-head__count">{total.toLocaleString()}</span>
          {team && <p className="comment-line">{team.name}</p>}
        </div>
        <div className="page-head__actions">
          <SearchButton />
          <div className="lib__filters">
            {choices.map(({ name, options }) => {
              const selected = options.find((o) => o.current)?.label
              return (
                <div className="pick pick--end" key={name}>
                  <Popover>
                    <PopoverTrigger
                      className="btn pick__toggle btn--quiet"
                      aria-label={name + ": " + selected}
                    >
                      {name === "Sort by" && <Icon name="arrow-up-down" small />}
                      {name === "Access" && !f.visibility ? name : selected}
                      <Icon name="chevron-down" small />
                    </PopoverTrigger>
                    <PopoverContent aria-label={name}>
                      {options.map((o) => (
                        <PopoverClose
                          key={o.label}
                          nativeButton={false}
                          render={
                            <Link
                              className="pick__option"
                              to={home}
                              search={{ ...f, offset: undefined, ...o.patch }}
                              activeOptions={{ exact: true }}
                              aria-current={o.current ? "page" : undefined}
                            />
                          }
                        >
                          <span className="pick__label">{o.label}</span>
                          {o.current && <Icon name="check" small />}
                        </PopoverClose>
                      ))}
                    </PopoverContent>
                  </Popover>
                </div>
              )
            })}
          </div>
          <LayoutToggle home={home} filters={f} />
          <Link className="btn btn--primary" to={create} search={{ kind, from }}>
            <Icon name="plus" />
            <span className="group-new-label">New {kind}</span>
          </Link>
          <div className="pick pick--end lib__sheet">
            <Popover>
              <PopoverTrigger className="icon-btn" aria-label="Filters">
                <Icon name="filter" />
              </PopoverTrigger>
              <PopoverContent aria-label="Filters">
                {filterBody}
                <div className="lib__sheet-foot">
                  <PopoverClose className="btn btn--primary">
                    Show {total} {series ? "series" : total === 1 ? "collection" : "collections"}
                  </PopoverClose>
                </div>
              </PopoverContent>
            </Popover>
          </div>
        </div>
      </header>}
      {(f.visibility || f.scope) && (
        <nav className="lib__chips" aria-label="Filters in effect">
          {f.scope && (
            <Link className="lib__chip" to={home} search={{ ...page(0), scope: undefined }}>
              Mine
              <Icon name="x" small />
            </Link>
          )}
          {f.visibility && (
            <Link className="lib__chip" to={home} search={{ ...page(0), visibility: undefined }}>
              {accessLabels[f.visibility]}
              <Icon name="x" small />
            </Link>
          )}
        </nav>
      )}
      {!items.length ? (
        <div className="empty">
          <h2 className="empty__title">
            {filtered ? "No matching " + f.show : "No " + f.show + " yet"}
          </h2>
          {!filtered && (
            <p className="empty__text">
              {series
                ? "Put artifacts in reading order, with a link to each next part."
                : "Keep related artifacts together without moving them out of your library."}
            </p>
          )}
          <p className="empty__actions">
            {filtered ? (
              <Link className="btn" to={home} search={{ show: f.show }}>
                Show all
              </Link>
            ) : (
              <Link className="btn" to={create} search={{ kind, from }}>
                New {kind}
              </Link>
            )}
          </p>
        </div>
      ) : (
        <ul role="list" className="lib-list" aria-label={title}>
          {items.map((g) => {
            const age = Date.now() - Date.parse(g.updatedAt)
            const heading =
              age < 86400000 ? "Last 24 hours" : age < 604800000 ? "Last 7 days" : "Older"
            const show = order === "updated" && heading !== previous
            previous = heading
            return (
              <Fragment key={g.path}>
                {show && (
                  <li className="lib-group">
                    <h2 className="lib-group__title">{heading}</h2>
                  </li>
                )}
                <li className={layout === "preview" ? "lib-row lib-row--preview" : "lib-row"}>
                  {layout === "preview" ? (
                    <div className="lib-pic" aria-hidden="true">
                      {g.preview.length ? (
                        <Stack formats={g.preview.map((p) => p.format)} numbered={series} />
                      ) : (
                        <Icon name={icon} className="group-mark" />
                      )}
                    </div>
                  ) : (
                    <span className="lib-tile" aria-hidden="true">
                      <Icon name={icon} className="group-mark" />
                    </span>
                  )}
                  <div className="cell-title">
                    <Link to={g.path} search={{ from }}>
                      {g.title}
                    </Link>
                    {layout === "preview" && g.inside && (
                      <p className="lib-summary lib-summary--wide">{g.inside}</p>
                    )}
                    <div className="lib-facts">
                      <span className="lib-kind">
                        {g.count} {series ? "part" : "artifact"}
                        {g.count !== 1 && "s"}
                      </span>
                      {g.creator && <span className="lib-author">{g.creator}</span>}
                      <span className="lib-updated">
                        <Age date={g.updatedAt} />
                      </span>
                      <Access visibility={g.visibility} />
                    </div>
                  </div>
                </li>
              </Fragment>
            )
          })}
        </ul>
      )}
      {(offset > 0 || offset + limit < total) && (
        <nav className="pager" aria-label="Pagination">
          {offset > 0 && (
            <Link className="btn" to={home} search={page(offset - limit)} rel="prev">
              Previous
            </Link>
          )}
          {offset + limit < total && (
            <Link className="btn" to={home} search={page(offset + limit)} rel="next">
              Next
            </Link>
          )}
        </nav>
      )}
      {mobile && (
        <Sheet open={filtersOpen} onOpenChange={setFiltersOpen}>
          <SheetContent
            title="Filter"
            about={title + (teamsEnabled && team ? " in " + team.name : "")}
            footer={
              <Button variant="primary" onClick={() => setFiltersOpen(false)}>
                Show {total.toLocaleString()} {series ? "series" : total === 1 ? "collection" : "collections"}
              </Button>
            }
          >
            {filterBody}
          </SheetContent>
        </Sheet>
      )}
    </main>
  )
}

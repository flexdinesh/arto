import { useState } from "react"
import { Link, useNavigate } from "@tanstack/react-router"
import type { Library, Session } from "@/api/client"
import type { Filters } from "@/urls"
import { cn } from "@/lib/utils"
import { useMedia, MOBILE_QUERY } from "@/lib/responsive"
import { archivedLabels } from "./common"
import { Format, Icon } from "./icons"
import { Navigation } from "./shell"
import { SearchButton } from "./search"
import { LayoutToggle } from "./library-layout"
import { Popover, PopoverClose, PopoverContent, PopoverTrigger } from "./ui/popover"
import { Sheet, SheetContent } from "./ui/sheet"
import { Button } from "./ui/button"

type Props = { session: Session; filters: Filters; data: Library }
type Choice = { label: string; search: Filters; current: boolean }

export function Toolbar({ session, filters: f, data }: Props) {
  const navigate = useNavigate()
  const mobile = useMedia(MOBILE_QUERY)
  const [filtersOpen, setFiltersOpen] = useState(false)
  const { home, teamsEnabled, local } = session
  const team = session.teams.find((t) => t.id === session.teamId)
  const change = (patch: Filters) => ({ ...f, offset: undefined, ...patch })
  const reset = { sort: f.sort, view: f.view, scope: f.scope }
  const types = f.type ?? []
  const active = !!(types.length || f.q || f.status || f.visibility || f.archived)
  const count =
    types.length +
    Number(!!f.status) +
    Number(!!f.visibility) +
    Number(!!f.archived) +
    Number(!!f.scope)
  function choice<K extends keyof Filters>(
    label: string,
    key: K,
    value: Filters[K],
  ): Choice {
    return { label, search: change({ [key]: value }), current: f[key] === value }
  }
  const scope = [choice("All", "scope", undefined), choice("Mine", "scope", "mine")]
  const statuses = [
    choice("All", "status", undefined),
    choice("Published", "status", "published"),
    choice("Draft", "status", "draft"),
  ]
  const access = [
    choice("All", "visibility", undefined),
    choice("Private", "visibility", "private"),
    ...(teamsEnabled ? [choice("Team", "visibility", "team")] : []),
    choice("Unlisted", "visibility", "link"),
  ]
  const archived = [
    choice("Hide", "archived", undefined),
    choice("Include", "archived", "include"),
    choice("Only", "archived", "only"),
  ]
  // The library never lists archived artifacts. Its search results can.
  const searching = !!(f.q || f.archived)
  const archivedLabel = f.archived && archivedLabels[f.archived]
  const statusLabel = f.status && statuses.find((c) => c.current)?.label
  const accessLabel = !local && f.visibility && access.find((c) => c.current)?.label
  const sorts = [
    choice("Updated", "sort", undefined),
    choice("Created", "sort", "created"),
    choice("Published", "sort", "published"),
    choice("Title", "sort", "title"),
  ]
  const sortLabel = sorts.find((c) => c.current)?.label ?? "Updated"
  const groups = [
    { name: "Status", choices: statuses, title: statusLabel },
    ...(!local ? [{ name: "Access", choices: access, title: accessLabel }] : []),
    ...(searching ? [{ name: "Archived", choices: archived, title: archivedLabel }] : []),
    { name: "Sort by", choices: sorts, title: sortLabel },
  ]
  function segments(name: string, choices: Choice[]) {
    return (
      <nav className="segmented" aria-label={name}>
        {choices.map((c) => (
          <Link
            key={c.label}
            to={home}
            search={c.search}
            activeOptions={{ exact: true }}
            aria-current={c.current ? "page" : undefined}
          >
            {c.label}
          </Link>
        ))}
      </nav>
    )
  }
  function picker(label: string, title: string, children: React.ReactNode, selected = false) {
    return (
      <div key={label} className="pick pick--end">
        <Popover>
          <PopoverTrigger
            className={cn("btn pick__toggle btn--quiet", selected && "pick__toggle--active")}
            aria-label={label === title ? label : label + ": " + title}
          >
            {label === "Sort by" && <Icon name="arrow-up-down" small />}
            <span className={label === "Type" ? "lib__types" : undefined}>{title}</span>
            <Icon name="chevron-down" small className="pick__chevron" />
          </PopoverTrigger>
          <PopoverContent aria-label={label}>{children}</PopoverContent>
        </Popover>
      </div>
    )
  }
  const typeList = (
    <div className="type-picker" role="group" aria-label="Artifact types">
      <div className="pick__list">
        {data.formats.map(({ value, label, count }) => (
          <label key={value} className="pick__option">
            <input
              className="visually-hidden"
              type="checkbox"
              name="type"
              value={value}
              checked={types.includes(value)}
              onChange={(event) => {
                const type = event.target.checked
                  ? [...types, value]
                  : types.filter((t) => t !== value)
                void navigate({ to: home, search: change({ type }) })
              }}
            />
            <span className="pick__box" aria-hidden="true">
              <Icon name="check" small />
            </span>
            <Format format={value} />
            <span className="pick__label">{label}</span>
            <span className="pick__count">{count.toLocaleString()}</span>
          </label>
        ))}
      </div>
      <div className="type-picker__foot">
        <Link
          hidden={!types.length}
          to={home}
          className="type-picker__clear"
          search={change({ type: undefined })}
        >
          Clear types
        </Link>
      </div>
    </div>
  )
  const clear = (
    <Link className="btn btn--quiet" to={home} search={reset}>
      Reset
    </Link>
  )
  const chip = (label: string, patch: Filters) => (
    <Link
      key={label}
      className="lib__chip"
      to={home}
      search={change(patch)}
      aria-label={"Remove " + label}
      activeOptions={{ exact: true }}
    >
      <span className="lib__chip-label">{label}</span>
      <Icon name="x" small />
    </Link>
  )
  const settings =
    team && teamsEnabled ? (
      <a
        className="icon-btn"
        href={home + "settings"}
        aria-label={team.name + " settings"}
        title="Team settings"
      >
        <Icon name="settings" />
      </a>
    ) : null
  const filterBody = (
    <div className="lib__sheet-body">
      {teamsEnabled && (
        <div className="lib__group">
          <span className="field__label">Show</span>
          {segments("Show", scope)}
        </div>
      )}
      <div className="lib__group">
        <span className="field__label">Type</span>
        {typeList}
      </div>
      {groups.map(({ name, choices }) => (
        <div key={name} className="lib__group">
          <span className="field__label">{name}</span>
          {segments(name, choices)}
        </div>
      ))}
      {teamsEnabled && (
        <a className="lib__settings" href={home + "settings"}>
          <Icon name="settings" small />
          {team?.name} settings
        </a>
      )}
    </div>
  )
  const totalLabel = `${data.total.toLocaleString()} ${data.total === 1 ? "artifact" : "artifacts"}`
  const resetFilter = () => setFiltersOpen(false)
  const mobileHead = (
    <header className="lib-mobile">
      <div className="lib-mobile__title">
        <h1>Artifacts</h1>
        <span className="lib-mobile__count">{data.total.toLocaleString()}</span>
      </div>
      <div className="lib-mobile__controls">
        <Button
          variant="default"
          className="lib-mobile__button"
          onClick={() => setFiltersOpen(true)}
          aria-label={count > 0 ? "Filters, " + count + " set" : "Filters"}
          aria-haspopup="dialog"
        >
          <Icon name="filter" small />
          <span className="lib-mobile__label">Filters</span>
          {count > 0 && <span className="badge">{count}</span>}
        </Button>
        <Button
          variant="default"
          className="lib-mobile__button lib-mobile__sort"
          onClick={() => setFiltersOpen(true)}
          aria-label={"Sort by: " + sortLabel}
          aria-haspopup="dialog"
        >
          <Icon name="arrow-up-down" small />
          {sortLabel}
        </Button>
        <LayoutToggle home={home} filters={f} />
      </div>
    </header>
  )
  const desktopHead = (
    <header className="page-head lib__heading">
      <Navigation />
      <div className="page-head__text">
        <h1 className="page-head__title">All artifacts</h1>
        <span className="page-head__count">{data.total.toLocaleString()}</span>
        <p className="comment-line">
          {[teamsEnabled && team?.name, f.q && "“" + f.q + "”"].filter(Boolean).join(" · ")}
        </p>
      </div>
      <div className="page-head__actions">
        <SearchButton />
        {teamsEnabled && (
          <div className="lib__team">
            {segments("Show", scope)}
            {settings}
          </div>
        )}
        <div className="lib__filters">
          {active && clear}
          {picker(
            "Type",
            types.length > 1
              ? types.length + " types"
              : (data.formats.find((item) => item.value === types[0])?.label ?? "Type"),
            typeList,
            !!types.length,
          )}
          {groups.map(({ name, choices, title }) =>
            picker(
              name,
              title || name,
              <nav className="pick__list" aria-label={name}>
                {choices.map((c) => (
                  <PopoverClose
                    key={c.label}
                    nativeButton={false}
                    render={
                      <Link
                        className="pick__option"
                        to={home}
                        search={c.search}
                        activeOptions={{ exact: true }}
                        aria-current={c.current ? "page" : undefined}
                      />
                    }
                  >
                    <span className="pick__label">{c.label}</span>
                    {c.current && <Icon name="check" small className="pick__check" />}
                  </PopoverClose>
                ))}
              </nav>,
              name !== "Sort by" && !!title,
            ),
          )}
        </div>
        <LayoutToggle home={home} filters={f} />
        <div className="pick pick--end lib__sheet">
          <Popover>
            <PopoverTrigger
              className="icon-btn"
              aria-label={count > 0 ? "Filters, " + count + " set" : "Filters"}
            >
              <Icon name="filter" />
              {count > 0 && <span className="badge">{count}</span>}
            </PopoverTrigger>
            <PopoverContent aria-label="Filters">
              {filterBody}
              <div className="lib__sheet-foot">
                {active && clear}
                <PopoverClose className="btn btn--primary">
                  Show {data.total.toLocaleString()} {data.total === 1 ? "artifact" : "artifacts"}
                </PopoverClose>
              </div>
            </PopoverContent>
          </Popover>
        </div>
      </div>
    </header>
  )
  return (
    <>
      {mobile ? mobileHead : desktopHead}
      {(active || f.scope) && (
        <nav className="lib__chips" aria-label="Filters in effect">
          {f.scope && chip("Mine", { scope: undefined })}
          {f.q && chip("“" + f.q + "”", { q: undefined, archived: undefined })}
          {types.map((type) =>
            chip(data.formats.find((option) => option.value === type)?.label ?? type, {
              type: types.filter((t) => t !== type),
            }),
          )}
          {statusLabel && chip(statusLabel, { status: undefined })}
          {accessLabel && chip(accessLabel, { visibility: undefined })}
          {archivedLabel && chip(archivedLabel, { archived: undefined })}
          {active && (
            <Link className="lib__clear" to={home} search={reset}>
              Clear
            </Link>
          )}
        </nav>
      )}
      {mobile && (
        <Sheet open={filtersOpen} onOpenChange={setFiltersOpen}>
          <SheetContent
            title="Filter & sort"
            about={totalLabel + (teamsEnabled && team ? " in " + team.name : "")}
            footer={
              <>
                {active && (
                  <Link className="btn btn--quiet" to={home} search={reset} onClick={resetFilter}>
                    Reset
                  </Link>
                )}
                <Button variant="primary" onClick={() => setFiltersOpen(false)}>
                  Show {data.total.toLocaleString()} {data.total === 1 ? "artifact" : "artifacts"}
                </Button>
              </>
            }
          >
            {filterBody}
          </SheetContent>
        </Sheet>
      )}
    </>
  )
}

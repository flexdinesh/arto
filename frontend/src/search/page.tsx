import { useEffect, useRef, useState, type ReactNode } from "react"
import { Link, useNavigate } from "@tanstack/react-router"
import { keepPreviousData, useQuery } from "@tanstack/react-query"
import { useSession, type Entry, type Session } from "@/api/client"
import { searchQuery } from "@/api/pages"
import { Age, Archived, archivedLabels, archivedMatches, EntryLink, Load } from "@/components/common"
import { Format, Icon, formatLabel } from "@/components/icons"
import { Skeleton } from "@/components/skeletons"
import { Button } from "@/components/ui/button"
import { Popover, PopoverClose, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Sheet, SheetContent } from "@/components/ui/sheet"
import { useMedia, MOBILE_QUERY } from "@/lib/responsive"
import { stringifySearch, type SearchFilters } from "@/urls"
import {
  clearRecentSearches,
  forgetSearch,
  readRecentSearches,
  rememberSearch,
} from "./recent"

const formats = [
  ["page", "Pages"],
  ["markdown", "Markdown"],
  ["mermaid", "Mermaid"],
  ["slides", "Slides"],
  ["html", "HTML"],
  ["design", "Design previews"],
  ["txt", "TXT"],
  ["log", "Log"],
  ["json", "JSON"],
  ["csv", "CSV"],
  ["image", "Image"],
] as const

type Status = NonNullable<SearchFilters["status"]>
type Visibility = NonNullable<SearchFilters["visibility"]>
type ArchivedFilter = NonNullable<SearchFilters["archived"]>

const statuses: { label: string; value: Status | undefined }[] = [
  { label: "All", value: undefined },
  { label: "Published", value: "published" },
  { label: "Draft", value: "draft" },
]

const archivedOptions: { label: string; value: ArchivedFilter | undefined }[] = [
  { label: "Hide", value: undefined },
  { label: "Include", value: "include" },
  { label: "Only", value: "only" },
]

export function SearchPage({ slug, search }: { slug?: string; search: SearchFilters }) {
  const session = useSession(slug)
  return (
    <Load query={session} fallback={<SearchSkeleton />}>
      {(value) => (
        <Search key={value.userId + "/" + value.teamId} session={value} search={search} />
      )}
    </Load>
  )
}

function SearchSkeleton() {
  return (
    <main id="main" className="shell-page search-page" aria-busy="true">
      <p className="visually-hidden" role="status">
        Loading…
      </p>
      <div className="search-page__bar">
        <div className="search-page__inner">
          <div className="search-page__field search-page__field--loading">
            <Skeleton shape="control" />
          </div>
        </div>
      </div>
      <div className="search-page__body">
        {[1, 2, 3].map((n) => (
          <div className="search-page__item search-page__item--loading" key={n} aria-hidden="true">
            <Skeleton shape="mark" />
            <div>
              <Skeleton width="l" />
              <div className="search-page__loading-line">
                <Skeleton width="s" />
              </div>
            </div>
          </div>
        ))}
      </div>
    </main>
  )
}

function Highlight({ text, query }: { text: string; query: string }) {
  const needle = query.trim().toLowerCase()
  if (!needle) return <>{text}</>
  const lower = text.toLowerCase()
  const parts: ReactNode[] = []
  let from = 0
  let at = lower.indexOf(needle)
  while (at !== -1) {
    if (at > from) parts.push(text.slice(from, at))
    parts.push(<mark key={at}>{text.slice(at, at + needle.length)}</mark>)
    from = at + needle.length
    at = lower.indexOf(needle, from)
  }
  if (from < text.length) parts.push(text.slice(from))
  return <>{parts}</>
}

function Search({ session, search }: { session: Session; search: SearchFilters }) {
  const navigate = useNavigate()
  const mobile = useMedia(MOBILE_QUERY)
  const input = useRef<HTMLInputElement>(null)
  const pushed = useRef(search.q ?? "")
  const [value, setValue] = useState(search.q ?? "")
  const [recent, setRecent] = useState(() => readRecentSearches(session))
  const [filtersOpen, setFiltersOpen] = useState(false)

  const query = useQuery({
    ...searchQuery(session, search),
    placeholderData: keepPreviousData,
  })

  useEffect(() => {
    const route = search.q ?? ""
    if (route !== pushed.current) {
      pushed.current = route
      setValue(route)
    }
  }, [search.q])

  useEffect(() => {
    if (sessionStorage.getItem("arto-focus-search")) {
      sessionStorage.removeItem("arto-focus-search")
      input.current?.focus()
    }
  }, [])

  useEffect(() => {
    const timer = setTimeout(() => {
      const next = value.trim()
      if (next === pushed.current) return
      pushed.current = next
      void navigate({
        to: session.home + "search",
        search: { ...search, q: next || undefined },
        replace: true,
      })
    }, 150)
    return () => clearTimeout(timer)
  }, [value, search, navigate, session.home])

  const q = search.q ?? ""
  const types = search.type ?? []
  const count =
    types.length +
    Number(!!search.status) +
    Number(!!search.visibility) +
    Number(!!search.archived) +
    Number(!!search.scope)
  const activeFilters = count > 0
  const active = !!q || activeFilters
  const from = stringifySearch({ ...search, origin: "search" }).slice(1)
  const librarySearch = {
    q: search.q,
    type: search.type,
    status: search.status,
    visibility: search.visibility,
    archived: search.archived,
    scope: search.scope,
  }
  const data = query.data
  const total = data?.total ?? 0
  const empty = !!data && data.items.length === 0 && data.groups.length === 0

  function update(patch: Partial<SearchFilters>) {
    const next = { ...search, ...patch }
    void navigate({ to: session.home + "search", search: next, replace: true })
  }

  function setQuery(next: string) {
    pushed.current = next.trim()
    setValue(next)
  }

  function submitSearch() {
    if (!q) return
    setRecent(rememberSearch(session, q))
    if (data?.items[0]) {
      const first = data.items[0]
      void navigate({
        to: "/p/$id",
        params: { id: first.path.slice(3) },
        search: { from },
      })
    }
  }

  function chooseQuery(next: string) {
    setQuery(next)
    void navigate({
      to: session.home + "search",
      search: { ...search, q: next || undefined },
      replace: true,
    })
  }

  function removeRecent(next: string) {
    setRecent(forgetSearch(session, next))
  }

  function clearSearch() {
    setQuery("")
    void navigate({
      to: session.home + "search",
      search: { ...search, q: undefined },
      replace: true,
    })
  }

  function clearFilters() {
    update({
      type: undefined,
      status: undefined,
      visibility: undefined,
      archived: undefined,
      scope: undefined,
    })
  }

  const typeLabel =
    types.length === 0
      ? "Type"
      : types.length > 1
        ? types.length + " types"
        : (formats.find(([value]) => value === types[0])?.[1] ?? "Type")
  const statusLabel = search.status
    ? (statuses.find((option) => option.value === search.status)?.label ?? "Status")
    : "Status"
  const accessOptions: { label: string; value: Visibility | undefined }[] = [
    { label: "All", value: undefined },
    { label: "Private", value: "private" },
    ...(session.teamsEnabled ? [{ label: "Team", value: "team" as const }] : []),
    { label: "Unlisted", value: "link" },
  ]
  const accessLabel =
    !session.local && search.visibility
      ? (accessOptions.find((option) => option.value === search.visibility)?.label ?? "Access")
      : "Access"

  const archivedLabel = search.archived ? archivedLabels[search.archived] : "Archived"
  const archived = data?.archivedTotal ?? 0

  function typeChoices() {
    return (
      <div className="type-picker" role="group" aria-label="Artifact types">
        <div className="pick__list">
          {formats.map(([value, label]) => (
            <label key={value} className="pick__option">
              <input
                className="visually-hidden"
                type="checkbox"
                name="type"
                value={value}
                checked={types.includes(value)}
                onChange={(event) => {
                  const next = event.target.checked
                    ? [...types, value]
                    : types.filter((item) => item !== value)
                  update({ type: next.length ? next : undefined })
                }}
              />
              <span className="pick__box" aria-hidden="true">
                <Icon name="check" small />
              </span>
              <Format format={value} />
              <span className="pick__label">{label}</span>
            </label>
          ))}
        </div>
        <div className="type-picker__foot">
          <button
            type="button"
            className="type-picker__clear"
            hidden={!types.length}
            onClick={() => update({ type: undefined })}
          >
            Clear types
          </button>
        </div>
      </div>
    )
  }

  function picker(
    label: string,
    title: string,
    content: ReactNode,
    selected = false,
  ) {
    return (
      <div className="pick pick--end">
        <Popover>
          <PopoverTrigger
            className={"btn pick__toggle btn--quiet search-page__filter" + (selected ? " pick__toggle--active" : "")}
            aria-label={label === title ? label : label + ": " + title}
          >
            {label === "Type" && <Icon name="filter" small />}
            <span>{title}</span>
            <Icon name="chevron-down" small className="pick__chevron" />
          </PopoverTrigger>
          <PopoverContent aria-label={label}>{content}</PopoverContent>
        </Popover>
      </div>
    )
  }

  function pickerChoice<V extends Status | Visibility | ArchivedFilter | undefined>(
    label: string,
    options: { label: string; value: V }[],
    current: V,
    onPick: (value: V) => void,
  ) {
    return (
      <div className="pick__list" role="group" aria-label={label}>
        {options.map((option) => (
          <PopoverClose
            key={option.label}
            className="pick__option"
            aria-current={option.value === current ? "page" : undefined}
            onClick={() => onPick(option.value)}
          >
            <span className="pick__label">{option.label}</span>
            {option.value === current && <Icon name="check" small className="pick__check" />}
          </PopoverClose>
        ))}
      </div>
    )
  }

  const filtersBody = (
    <div className="lib__sheet-body">
      {session.teamsEnabled && (
        <div className="lib__group">
          <span className="field__label">Show</span>
          <nav className="segmented" aria-label="Show">
            {[{ label: "All", value: undefined }, { label: "Mine", value: "mine" as const }].map(
              (option) => (
                <button
                  key={option.label}
                  type="button"
                  aria-current={search.scope === option.value ? "page" : undefined}
                  onClick={() => update({ scope: option.value })}
                >
                  {option.label}
                </button>
              ),
            )}
          </nav>
        </div>
      )}
      <div className="lib__group">
        <span className="field__label">Type</span>
        {typeChoices()}
      </div>
      <div className="lib__group">
        <span className="field__label">Status</span>
        <nav className="segmented" aria-label="Status">
          {statuses.map((option) => (
            <button
              key={option.label}
              type="button"
              aria-current={search.status === option.value ? "page" : undefined}
              onClick={() => update({ status: option.value })}
            >
              {option.label}
            </button>
          ))}
        </nav>
      </div>
      {!session.local && (
        <div className="lib__group">
          <span className="field__label">Access</span>
          <nav className="segmented" aria-label="Access">
            {accessOptions.map((option) => (
              <button
                key={option.label}
                type="button"
                aria-current={search.visibility === option.value ? "page" : undefined}
                onClick={() => update({ visibility: option.value })}
              >
                {option.label}
              </button>
            ))}
          </nav>
        </div>
      )}
      <div className="lib__group">
        <span className="field__label">Archived</span>
        <nav className="segmented" aria-label="Archived">
          {archivedOptions.map((option) => (
            <button
              key={option.label}
              type="button"
              aria-current={search.archived === option.value ? "page" : undefined}
              onClick={() => update({ archived: option.value })}
            >
              {option.label}
            </button>
          ))}
        </nav>
      </div>
    </div>
  )

  const filterBar = mobile ? (
    <div className="search-page__filters" role="group" aria-label="Filter results">
      <Button
        variant="quiet"
        className="search-page__filter"
        onClick={() => setFiltersOpen(true)}
        aria-label="Type and more filters"
      >
        <Icon name="filter" small />
        {typeLabel}
        {count > 0 && <span className="search-page__count">{count}</span>}
        <Icon name="chevron-down" small />
      </Button>
      <Button
        variant="quiet"
        className="search-page__filter"
        onClick={() => setFiltersOpen(true)}
      >
        {statusLabel}
        <Icon name="chevron-down" small />
      </Button>
      {!session.local && (
        <Button
          variant="quiet"
          className="search-page__filter"
          onClick={() => setFiltersOpen(true)}
        >
          {accessLabel}
          <Icon name="chevron-down" small />
        </Button>
      )}
      <Button variant="quiet" className="search-page__filter" onClick={() => setFiltersOpen(true)}>
        {archivedLabel}
        <Icon name="chevron-down" small />
      </Button>
      {activeFilters && (
        <button type="button" className="search-page__reset" onClick={clearFilters}>
          Reset
        </button>
      )}
    </div>
  ) : (
    <div className="search-page__filters" role="group" aria-label="Filter results">
      {picker("Type", typeLabel, typeChoices(), types.length > 0)}
      {picker(
        "Status",
        statusLabel,
        pickerChoice("Status", statuses, search.status, (value) => update({ status: value })),
        !!search.status,
      )}
      {!session.local &&
        picker(
          "Access",
          accessLabel,
          pickerChoice("Access", accessOptions, search.visibility, (value) =>
            update({ visibility: value }),
          ),
          !!search.visibility,
        )}
      {picker(
        "Archived",
        archivedLabel,
        pickerChoice("Archived", archivedOptions, search.archived, (value) =>
          update({ archived: value }),
        ),
        !!search.archived,
      )}
      {session.teamsEnabled && (
        <nav className="segmented search-page__scope" aria-label="Show">
          {[{ label: "All", value: undefined }, { label: "Mine", value: "mine" as const }].map(
            (option) => (
              <button
                key={option.label}
                type="button"
                aria-current={search.scope === option.value ? "page" : undefined}
                onClick={() => update({ scope: option.value })}
              >
                {option.label}
              </button>
            ),
          )}
        </nav>
      )}
      {activeFilters && (
        <button type="button" className="search-page__reset" onClick={clearFilters}>
          Reset
        </button>
      )}
    </div>
  )

  const chips = activeFilters && (
    <div className="search-page__chips" aria-label="Filters in effect">
      {types.map((type) => (
        <button
          key={type}
          type="button"
          className="lib__chip search-page__chip"
          aria-label={"Remove " + (formats.find(([value]) => value === type)?.[1] ?? type)}
          onClick={() => {
            const next = types.filter((item) => item !== type)
            update({ type: next.length ? next : undefined })
          }}
        >
          <span className="lib__chip-label">
            {formats.find(([value]) => value === type)?.[1] ?? type}
          </span>
          <Icon name="x" small />
        </button>
      ))}
      {search.status && (
        <button
          type="button"
          className="lib__chip search-page__chip"
          aria-label={"Remove " + statusLabel}
          onClick={() => update({ status: undefined })}
        >
          <span className="lib__chip-label">{statusLabel}</span>
          <Icon name="x" small />
        </button>
      )}
      {search.visibility && (
        <button
          type="button"
          className="lib__chip search-page__chip"
          aria-label={"Remove " + accessLabel}
          onClick={() => update({ visibility: undefined })}
        >
          <span className="lib__chip-label">{accessLabel}</span>
          <Icon name="x" small />
        </button>
      )}
      {search.archived && (
        <button
          type="button"
          className="lib__chip search-page__chip"
          aria-label={"Remove " + archivedLabel}
          onClick={() => update({ archived: undefined })}
        >
          <span className="lib__chip-label">{archivedLabel}</span>
          <Icon name="x" small />
        </button>
      )}
      {search.scope && (
        <button
          type="button"
          className="lib__chip search-page__chip"
          aria-label="Remove Mine"
          onClick={() => update({ scope: undefined })}
        >
          <span className="lib__chip-label">Mine</span>
          <Icon name="x" small />
        </button>
      )}
    </div>
  )

  return (
    <main id="main" className="shell-page search-page">
      <title>Search · Arto</title>
      <div className="search-page__bar">
        <div className="search-page__inner">
          <form
            role="search"
            className="search-page__form"
            onSubmit={(event) => {
              event.preventDefault()
              submitSearch()
            }}
          >
            <label className="search-page__field">
              <Icon name="search" small />
              <input
                ref={input}
                id="search-page-input"
                className="input search-page__input"
                type="search"
                name="q"
                value={value}
                placeholder="Search artifacts"
                aria-label="Search artifacts"
                autoComplete="off"
                enterKeyHint="search"
                onChange={(event) => setValue(event.target.value)}
              />
              {value && (
                <button
                  type="button"
                  className="search-page__clear"
                  aria-label="Clear search"
                  onClick={clearSearch}
                >
                  <Icon name="x" small />
                </button>
              )}
            </label>
          </form>
          {filterBar}
        </div>
      </div>
      {chips}
      <div className="search-page__body" aria-busy={query.isFetching || undefined}>
        <p className="visually-hidden" role="status" aria-live="polite">
          {query.isFetching
            ? "Searching…"
            : empty
              ? "No results"
              : data
                ? `${total} ${total === 1 ? "artifact" : "artifacts"}`
                : ""}
        </p>
        {query.isError && !data ? (
          <div className="search-page__empty">
            <h2 className="search-page__empty-title">Search is unavailable right now.</h2>
            <p className="search-page__empty-text">Check your connection and try again.</p>
            <div className="search-page__empty-actions">
              <Button onClick={() => void query.refetch()}>Try again</Button>
            </div>
          </div>
        ) : !data ? (
          [1, 2, 3].map((n) => (
            <div className="search-page__item search-page__item--loading" key={n} aria-hidden="true">
              <Skeleton shape="mark" />
              <div>
                <Skeleton width="l" />
                <div className="search-page__loading-line">
                  <Skeleton width="s" />
                </div>
              </div>
            </div>
          ))
        ) : empty ? (
          <>
            <div className="search-page__empty">
              <h2 className="search-page__empty-title">
                {q ? `No artifacts match “${q}”` : "No artifacts match these filters"}
              </h2>
              <p className="search-page__empty-text">
                {archived
                  ? archivedMatches(archived) + "."
                  : activeFilters
                    ? "Try a shorter term, or clear a filter to widen the search."
                    : "Try a shorter term, or search titles and summaries."}
              </p>
              <div className="search-page__empty-actions">
                {archived > 0 && (
                  <Button variant="primary" onClick={() => update({ archived: "include" })}>
                    Show archived
                  </Button>
                )}
                {q && (
                  <Button onClick={clearSearch}>Clear search</Button>
                )}
                {activeFilters && (
                  <Button onClick={clearFilters}>Clear filters</Button>
                )}
              </div>
            </div>
            {recent.length > 0 && (
              <>
                <div className="search-page__label">
                  <strong>Recent searches</strong>
                </div>
                <div className="search-page__recent">
                  {recent.map((item) => (
                    <button
                      key={item}
                      type="button"
                      className="search-page__recent-chip"
                      onClick={() => chooseQuery(item)}
                    >
                      {item}
                      <Icon name="x" small />
                    </button>
                  ))}
                </div>
              </>
            )}
          </>
        ) : !active ? (
          <>
            {recent.length > 0 && (
              <>
                <div className="search-page__label">
                  <strong>Recent searches</strong>
                  <button
                    type="button"
                    className="search-page__clear-recent"
                    onClick={() => setRecent(clearRecentSearches(session))}
                  >
                    Clear
                  </button>
                </div>
                <div className="search-page__recent">
                  {recent.map((item) => (
                    <span key={item} className="search-page__recent-item">
                      <button
                        type="button"
                        className="search-page__recent-chip"
                        onClick={() => chooseQuery(item)}
                      >
                        {item}
                      </button>
                      <button
                        type="button"
                        className="search-page__recent-remove"
                        aria-label={"Remove " + item + " from recent searches"}
                        onClick={() => removeRecent(item)}
                      >
                        <Icon name="x" small />
                      </button>
                    </span>
                  ))}
                </div>
              </>
            )}
            <div className="search-page__label">
              <strong>Recently updated</strong>
            </div>
            <ul className="search-page__list" role="list" aria-label="Recently updated">
              {data.items.map((entry) => (
                <li key={entry.id}>
                  <ResultRow entry={entry} query="" from="" />
                </li>
              ))}
            </ul>
          </>
        ) : (
          <>
            {data.items.length > 0 && (
              <>
                <div className="search-page__label">
                  <strong>
                    Artifacts · {total.toLocaleString()}
                  </strong>
                  <Link
                    className="search-page__all-link"
                    to={session.home}
                    search={librarySearch}
                    onClick={() => {
                      if (q) setRecent(rememberSearch(session, q))
                    }}
                  >
                    See all {total.toLocaleString()} →
                  </Link>
                </div>
                <ul className="search-page__list" role="list" aria-label="Artifacts">
                  {data.items.map((entry) => (
                    <li key={entry.id}>
                      <ResultRow
                        entry={entry}
                        query={q}
                        from={from}
                        onClick={() => {
                          if (q) setRecent(rememberSearch(session, q))
                        }}
                      />
                    </li>
                  ))}
                </ul>
              </>
            )}
            {data.groups.length > 0 && (
              <>
                <div className="search-page__label">
                  <strong>Collections &amp; series · {data.groups.length}</strong>
                </div>
                <ul className="search-page__list" role="list" aria-label="Collections and series">
                  {data.groups.map((group) => {
                    const series = group.path.startsWith("/s/")
                    return (
                      <li key={group.path}>
                        <a
                          className="search-page__item search-page__item--group"
                          href={group.path + stringifySearch({ from })}
                          onClick={() => {
                            if (q) setRecent(rememberSearch(session, q))
                          }}
                        >
                          <span className="search-page__group-mark" aria-hidden="true">
                            <Icon name={series ? "series" : "folder"} />
                          </span>
                          <span className="search-page__rowbody">
                            <span className="search-page__title">
                              <Highlight text={group.title} query={q} />
                            </span>
                            <span className="search-page__meta">
                              <span>{series ? "Series" : "Collection"}</span>
                            </span>
                          </span>
                        </a>
                      </li>
                    )
                  })}
                </ul>
              </>
            )}
            {data.items.length > 0 && (
              <Link
                className="search-page__show-all"
                to={session.home}
                search={librarySearch}
                onClick={() => {
                  if (q) setRecent(rememberSearch(session, q))
                }}
              >
                Show all {total.toLocaleString()} artifacts
                <Icon name="arrow-right" small />
              </Link>
            )}
          </>
        )}
      </div>
      {mobile && (
        <Sheet open={filtersOpen} onOpenChange={setFiltersOpen}>
          <SheetContent
            title="Filter results"
            about={`${total.toLocaleString()} ${total === 1 ? "artifact" : "artifacts"}`}
            footer={
              <>
                {activeFilters && (
                  <Button
                    variant="quiet"
                    onClick={() => {
                      clearFilters()
                    }}
                  >
                    Reset
                  </Button>
                )}
                <Button variant="primary" onClick={() => setFiltersOpen(false)}>
                  Show {total.toLocaleString()} {total === 1 ? "artifact" : "artifacts"}
                </Button>
              </>
            }
          >
            {filtersBody}
          </SheetContent>
        </Sheet>
      )}
    </main>
  )
}

function ResultRow({
  entry,
  query,
  from,
  onClick,
}: {
  entry: Entry
  query: string
  from: string
  onClick?: () => void
}) {
  return (
    <EntryLink
      className="search-page__item"
      entry={entry}
      from={from || undefined}
      onClick={onClick}
    >
      <Format format={entry.format} />
      <span className="search-page__rowbody">
        <span className="search-page__title">
          <Highlight text={entry.title} query={query} />
        </span>
        {query && entry.summary && (
          <span className="search-page__summary">
            <Highlight text={entry.summary} query={query} />
          </span>
        )}
        <span className="search-page__meta">
          <span>{formatLabel(entry.format)}</span>
          {entry.author && <span>{entry.author}</span>}
          {entry.status === "draft" && <span className="search-page__draft">Draft</span>}
          {entry.archived && <Archived />}
          <span className="search-page__age">
            <Age date={entry.updatedAt} />
          </span>
        </span>
      </span>
    </EntryLink>
  )
}

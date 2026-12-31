import { useEffect, useEffectEvent, useRef, useState, type ReactNode } from "react"
import { useNavigate } from "@tanstack/react-router"
import { responses, useData, type Entry, type Session } from "@/api/client"
import { Age, EntryLink, sectionDocument, ShellLink, usableKey } from "./common"
import { Icon, Format, formatLabel } from "./icons"
import { Button } from "./ui/button"
import { rememberSearch, forgetSearch, clearRecentSearches, readRecentSearches } from "@/search/recent"

function Mark({ text, query }: { text: string; query: string }) {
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

export function SearchButton({ rail = false }: { rail?: boolean }) {
  return (
    <Button
      variant={rail ? "plain" : "icon"}
      className={rail ? "rail__search" : "bar-search"}
      popoverTarget="search"
      aria-label="Search artifacts"
    >
      <Icon name="search" />
      {rail && "Search artifacts"}
    </Button>
  )
}

export function Search({
  session,
  initial,
  recent,
  box = false,
}: {
  session: Session
  initial: string
  recent: Entry[]
  box?: boolean
}) {
  const [open, setOpen] = useState(false)
  const [value, setValue] = useState(initial)
  const [query, setQuery] = useState(initial)
  const [recentTerms, setRecentTerms] = useState(() => readRecentSearches(session))
  const [active, setActive] = useState(-1)
  function remember(term: string) {
    setRecentTerms(rememberSearch(session, term))
  }
  const input = useRef<HTMLInputElement>(null)
  const panel = useRef<HTMLDivElement>(null)
  const invoker = useRef<HTMLElement | null>(null)
  const navigate = useNavigate()
  const id = box ? "rail-q" : "search-q"
  const pending = query !== value.trim()
  const result = useData(
    session,
    session.home + "_/api/v1/search?q=" + encodeURIComponent(query),
    responses.search,
    "read",
    open && !!query && !pending,
  )
  const items = query ? (result.data?.items ?? []) : recent
  const groups = query ? (result.data?.groups ?? []) : []
  const count = items.length + groups.length
  const archived = result.data?.archivedTotal ?? 0

  useEffect(() => {
    const timer = setTimeout(() => setQuery(value.trim()), 150)
    return () => clearTimeout(timer)
  }, [value])
  useEffect(() => {
    if (!box) return
    const onKey = (event: KeyboardEvent) => {
      const toggle = (event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "k"
      if (
        event.defaultPrevented ||
        document.querySelector(
          "html.slides-open, body[data-focus], dialog[open], [data-popup-open]",
        ) ||
        event.altKey ||
        (!toggle && (!usableKey(event) || event.key !== "/" || event.metaKey || event.ctrlKey))
      )
        return
      event.preventDefault()
      const sheet = document.getElementById("search")
      if (toggle && sheet?.matches(":popover-open")) sheet.hidePopover()
      else if (toggle && document.activeElement === input.current) input.current?.blur()
      else if (input.current?.getClientRects().length) {
        input.current.focus()
        input.current.select()
      } else sheet?.showPopover()
    }
    document.addEventListener("keydown", onKey)
    return () => document.removeEventListener("keydown", onKey)
  }, [box])

  function close() {
    panel.current?.hidePopover()
    if (box) input.current?.blur()
    setActive(-1)
    setOpen(false)
    if (!box) {
      const target = invoker.current
      invoker.current = null
      requestAnimationFrame(() => target?.focus({ preventScroll: true }))
    }
  }
  function show() {
    if (!box || !panel.current || !input.current) return
    const rect = input.current.closest("label")?.getBoundingClientRect()
    if (rect) {
      panel.current.style.left = rect.left + "px"
      panel.current.style.top = rect.bottom + "px"
    }
    panel.current.showPopover()
    setOpen(true)
  }
  const option = (index: number) => ({
    id: id + "-" + index,
    role: "option",
    "aria-selected": active === index,
    className: "search__item",
    onClick: () => {
      if (query) remember(query)
      close()
    },
  })
  const closeOverlay = useEffectEvent(close)
  useEffect(() => {
    if (box || !open) return
    const node = panel.current
    if (!node) return
    const shell = document.querySelector<HTMLElement>(".app-shell")
    shell?.setAttribute("inert", "")
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault()
        closeOverlay()
        return
      }
      if (event.key !== "Tab") return
      const focusable = Array.from(
        node.querySelectorAll<HTMLElement>(
          'a[href],button:not([disabled]),input:not([disabled]),[tabindex]:not([tabindex="-1"])',
        ),
      ).filter((item) => item.getClientRects().length > 0)
      const first = focusable[0]
      const last = focusable[focusable.length - 1]
      if (!first || !last) return
      if (!node.contains(document.activeElement)) {
        event.preventDefault()
        first.focus()
      } else if (event.shiftKey && document.activeElement === first) {
        event.preventDefault()
        last.focus()
      } else if (!event.shiftKey && document.activeElement === last) {
        event.preventDefault()
        first.focus()
      }
    }
    document.addEventListener("keydown", onKey)
    return () => {
      shell?.removeAttribute("inert")
      document.removeEventListener("keydown", onKey)
    }
  }, [box, open])

  const field = (
    <input
      ref={input}
      id={id}
      className={box ? undefined : "input search__input"}
      type="search"
      name="q"
      value={value}
      placeholder="Search artifacts"
      aria-label="Search artifacts"
      autoComplete="off"
      enterKeyHint="search"
      role="combobox"
      aria-autocomplete="list"
      aria-controls={id + "-list"}
      aria-expanded={open}
      aria-activedescendant={active >= 0 ? id + "-" + active : undefined}
      onFocus={show}
      onClick={show}
      onChange={(event) => {
        setValue(event.target.value)
        setActive(-1)
        show()
      }}
      onKeyDown={(event) => {
        if (event.nativeEvent.isComposing) return
        if (event.key === "Escape") {
          event.preventDefault()
          close()
          return
        }
        if (event.key === "Enter" && active >= 0) {
          event.preventDefault()
          document.getElementById(id + "-" + active)?.click()
        }
        if ((event.key === "ArrowDown" || event.key === "ArrowUp") && count && !pending) {
          event.preventDefault()
          const next =
            active < 0
              ? event.key === "ArrowDown"
                ? 0
                : count - 1
              : (active + (event.key === "ArrowDown" ? 1 : -1) + count) % count
          setActive(next)
          document.getElementById(id + "-" + next)?.scrollIntoView({ block: "nearest" })
        }
      }}
    />
  )
  const results = (
    <>
      <div className="search__body">
        <div className="search__results">
          {!query && !pending && recentTerms.length > 0 && (
            <div className="search__recents">
              <p className="search__label">
                <span>Recent searches</span>
                <button
                  type="button"
                  className="search__label-action"
                  onClick={() => setRecentTerms(clearRecentSearches(session))}
                >
                  Clear
                </button>
              </p>
              <div className="search__recent-chips">
                {recentTerms.map((term) => (
                  <span className="search__recent-item" key={term}>
                    <button
                      type="button"
                      className="search__recent-chip"
                      onClick={() => {
                        setValue(term)
                        setQuery(term)
                        setActive(-1)
                        remember(term)
                      }}
                    >
                      {term}
                    </button>
                    <button
                      type="button"
                      className="search__recent-remove"
                      aria-label={"Remove " + term + " from recent searches"}
                      onClick={() => setRecentTerms(forgetSearch(session, term))}
                    >
                      <Icon name="x" small />
                    </button>
                  </span>
                ))}
              </div>
            </div>
          )}
          <p className="search__label" role="status">
            {!query && !pending
              ? "Recently updated"
              : pending || result.isFetching
                ? "Searching…"
                : result.isError
                  ? "Search unavailable"
                  : count
                    ? `Results · ${(result.data?.total ?? count).toLocaleString()}`
                    : "No results"}
          </p>
          <div className="search__list" role="listbox" id={id + "-list"} aria-label="Results">
            {!pending &&
              items.map((entry, index) => (
                <EntryLink
                  key={entry.id}
                  entry={entry}
                  from={query ? new URLSearchParams({ q: query }).toString() : undefined}
                  {...option(index)}
                >
                  <Format format={entry.format} />
                  <span className="search__title">
                    <Mark text={entry.title} query={query} />
                  </span>
                  {entry.summary && (
                    <span className="search__summary">
                      <Mark text={entry.summary} query={query} />
                    </span>
                  )}
                  <span className="search__meta">
                    <span>{formatLabel(entry.format)}</span>
                    <Age date={entry.updatedAt} />
                  </span>
                </EntryLink>
              ))}
            {!pending &&
              groups.map((group, index) => (
                <a
                  key={group.path}
                  href={group.path}
                  {...option(items.length + index)}
                  onClick={() => {
                    if (query) remember(query)
                    close()
                  }}
                >
                  <Icon name={group.path.startsWith("/s/") ? "series" : "folder"} />
                  <span className="search__title">
                    <Mark text={group.title} query={query} />
                  </span>
                </a>
              ))}
          </div>
        </div>
        {query && !pending && (
          <ShellLink
            className="search__all"
            to={session.home}
            search={{ q: query, archived: archived && !groups.length ? "include" : undefined }}
            onClick={close}
          >
            {archived && !groups.length
              ? `Show ${archived.toLocaleString()} archived ${archived === 1 ? "match" : "matches"}`
              : "Search all artifacts"}
            <Icon name="arrow-right" small />
          </ShellLink>
        )}
      </div>
      <div className="search__foot" aria-hidden="true">
        <span>
          <kbd>↑↓</kbd> select
        </span>
        <span>
          <kbd>↵</kbd> open or search
        </span>
        <span>
          <kbd>esc</kbd> close
        </span>
      </div>
    </>
  )
  const submit = (event: React.SubmitEvent<HTMLFormElement>) => {
    if (sectionDocument()) return
    event.preventDefault()
    if (value.trim()) remember(value)
    close()
    void navigate({ to: session.home, search: { q: value.trim() } })
  }
  if (box)
    return (
      <form
        role="search"
        action={session.home}
        className="search-box"
        onSubmit={submit}
        onBlur={(event) => {
          if (!event.currentTarget.contains(event.relatedTarget)) close()
        }}
      >
        <label className="search-box__field">
          <Icon name="search" small />
          {field}
          <kbd aria-hidden="true">/</kbd>
        </label>
        <div
          ref={panel}
          popover="manual"
          className="search-box__panel"
          onMouseDown={(event) => event.preventDefault()}
        >
          {results}
        </div>
      </form>
    )
  return (
    <div
      ref={panel}
      popover="auto"
      className="search"
      id="search"
      role="dialog"
      aria-modal="true"
      aria-label="Search artifacts"
      onToggle={(event) => {
        const shown = event.newState === "open"
        setOpen(shown)
        if (shown) {
          if (document.activeElement instanceof HTMLElement) invoker.current = document.activeElement
          input.current?.focus()
          input.current?.select()
        } else {
          setActive(-1)
          if (invoker.current) {
            const target = invoker.current
            invoker.current = null
            requestAnimationFrame(() => target.focus({ preventScroll: true }))
          }
        }
      }}
    >
      <form className="search__bar" role="search" action={session.home} onSubmit={submit}>
        <span className="search__field">
          <Icon name="search" />
          {field}
        </span>
        <Button variant="plain" className="search__cancel" onClick={close}>
          Cancel
        </Button>
      </form>
      {results}
    </div>
  )
}

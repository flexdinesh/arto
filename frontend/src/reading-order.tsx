import { useState, type MouseEvent, type ReactNode } from "react"
import { Destination } from "@/components/destination"
import type { Reading } from "./urls"
import type { Artifact } from "./api/client"
import { Icon } from "./components/icons"
import { Popover, PopoverContent, PopoverTrigger } from "./components/ui/popover"
import { Sheet, SheetContent, SheetTrigger } from "./components/ui/sheet"
import { plainClick } from "../../internal/ui/static/js/viewer.js"

type Props = { artifact: Artifact; from?: Reading["from"]; focus?: boolean }

function destination(path: string, from?: Reading["from"], focus?: boolean) {
  const [base, query] = path.split("?")
  const params = new URLSearchParams(query)
  if (from) {
    params.delete("from")
    for (const value of Array.isArray(from) ? from : [from]) params.append("from", value)
  }
  if (focus) params.set("focus", "1")
  return base + (params.size ? "?" + params.toString() : "")
}

// Opens a long list on the artifact being read, not at its start.
function centre(node: HTMLElement | null) {
  const list = node?.closest(".pick__list, .sheet__list")
  if (!node || !list) return
  const row = node.getBoundingClientRect()
  const box = list.getBoundingClientRect()
  list.scrollTop += row.top - box.top - (box.height - row.height) / 2
}

// The group an artifact is read in: hop to a sibling, open the group, or add
// the artifact to another. A menu in the bar, a sheet over a small screen.
export function GroupPicker({
  artifact,
  from,
  sheet = false,
  addTo,
}: Props & {
  sheet?: boolean
  addTo?: (className: string, label: string) => ReactNode
}) {
  const [open, setOpen] = useState(false)
  const order = artifact.order
  const group = order?.groups[0]
  if (!order || !group) return null
  const series = order.part > 0
  const size = order.items.length
  const place = order.part + " of " + size
  const fact = series ? "Part " + place : size + (size === 1 ? " artifact" : " artifacts")
  const openLabel = series ? "Open series" : "Open collection"
  const others = order.groups.slice(1)
  const trigger = {
    className: "btn btn--quiet pick__toggle",
    children: (
      <>
        <Icon name={series ? "series" : "folder"} small />
        <span className="pick__name">{group.title}</span>
        {series && <span className="pick__count">{place}</span>}
        <Icon name="chevron-down" small />
      </>
    ),
  }
  const close = (event: MouseEvent) => {
    if (plainClick(event) && event.target instanceof Element && event.target.closest("a"))
      setOpen(false)
  }
  const items = order.items.map((item, index) => {
    const current = item.path.split("?")[0] === artifact.path
    return (
      <Destination
        className="pick__option"
        key={item.path}
        href={destination(item.path, from)}
        aria-current={current ? "page" : undefined}
        ref={current ? centre : undefined}
      >
        {series && <span className="group-number">{index + 1}</span>}
        <span className="pick__label">{item.title}</span>
        {current && <Icon name="check" small className="pick__check" />}
      </Destination>
    )
  })
  const alsoIn = others.length > 0 && (
    <>
      <p className="group-switch__label">Also in</p>
      {others.map((other) => (
        <Destination
          className="pick__option"
          key={other.path}
          href={destination(other.path, from)}
          aria-label={"Also in " + other.title}
        >
          <span className="pick__label">{other.title}</span>
        </Destination>
      ))}
    </>
  )
  if (sheet)
    return (
      <div className="pick group-switch">
        <Sheet open={open} onOpenChange={setOpen}>
          <SheetTrigger {...trigger} />
          <SheetContent
            title={group.title}
            about={fact}
            footer={
              <>
                {addTo?.("btn", "Add to…")}
                <Destination className="btn" href={destination(group.path, from)}>
                  {openLabel}
                </Destination>
              </>
            }
          >
            <nav
              className="sheet__list"
              aria-label={series ? "Parts" : "Artifacts"}
              onClick={close}
            >
              {items}
              {alsoIn}
            </nav>
          </SheetContent>
        </Sheet>
      </div>
    )
  return (
    <div className="pick group-switch">
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger {...trigger} />
        <PopoverContent aria-label={group.title} onClick={close}>
          <div className="group-switch__head">
            <div className="group-switch__about">
              <span className="group-switch__title" title={group.title}>
                {group.title}
              </span>
              <span className="group-switch__fact">{fact}</span>
            </div>
            <Destination
              className="btn btn--quiet btn--sm"
              href={destination(group.path, from)}
            >
              {openLabel}
              <Icon name="arrow-right" small />
            </Destination>
          </div>
          <nav className="pick__list" aria-label={series ? "Parts" : "Artifacts"}>
            {items}
          </nav>
          {alsoIn && (
            <nav className="group-switch__foot" aria-label="Also in">
              {alsoIn}
            </nav>
          )}
          <div className="group-switch__foot">
            {addTo?.("pick__option", "Add to collection or series…")}
          </div>
        </PopoverContent>
      </Popover>
    </div>
  )
}

export function SeriesSteps({ artifact, from, focus, compact }: Props & { compact?: boolean }) {
  const order = artifact.order
  if (!order?.part) return null
  const previous = order.items[order.part - 2]
  const next = order.items[order.part]
  if (!previous && !next) return null
  if (compact)
    return (
      <>
        {previous && (
          <Destination
            href={destination(previous.path, from)}
            className="icon-btn"
            aria-label="Previous part"
            title={"Previous: " + previous.title}
          >
            <Icon name="arrow-left" />
          </Destination>
        )}
        {next && (
          <Destination
            href={destination(next.path, from)}
            className="icon-btn"
            aria-label="Next part"
            title={"Next: " + next.title}
          >
            <Icon name="arrow-right" />
          </Destination>
        )}
      </>
    )
  return (
    <nav className="series-next" aria-label={order.groups[0]?.title}>
      {next && (
        <Destination className="series-next__card" href={destination(next.path, from, focus)}>
          <span className="series-next__label">
            Next · Part {order.part + 1} of {order.items.length}
          </span>
          <span className="series-next__title">{next.title}</span>
          <Icon name="arrow-right" />
        </Destination>
      )}
      {previous && (
        <Destination
          className="series-next__previous"
          href={destination(previous.path, from, focus)}
        >
          <Icon name="arrow-left" small />
          <span>Previous: {previous.title}</span>
        </Destination>
      )}
    </nav>
  )
}

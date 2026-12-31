import { useEffect, useRef, type MouseEvent as ReactMouseEvent, type PointerEvent as ReactPointerEvent } from "react"
import type { Entry } from "@/api/client"
import { Access, Age, Archived } from "@/components/common"
import { GroupLinks } from "@/components/group-links"
import { Format, formatLabel, Icon } from "@/components/icons"
import { Button } from "@/components/ui/button"
import { Popover, PopoverClose, PopoverTrigger, PopoverContent } from "@/components/ui/popover"
import { Link } from "@tanstack/react-router"
import { groupSearchFor } from "./navigation"
import type { Change } from "./forms"
import type { Page } from "./schema"

export function itemSearch(g: Page) {
  return {
    from: g.from || undefined,
    group: g.mode === "add" ? undefined : g.path.slice(3),
    sort: g.sort === "updated" ? undefined : g.sort,
  }
}

function Move({
  item,
  part,
  count,
  change,
}: {
  item: Entry
  part: number
  count: number
  change: Change
}) {
  const positions = [
    { label: "Move up", position: part - 1 },
    { label: "Move down", position: part + 1 },
    { label: "Move to top", position: 1 },
    { label: "Move to bottom", position: count },
  ]
  return (
    <div className="part-lead">
      <div className="pick part-move">
        <Popover>
          <PopoverTrigger
            className="icon-btn"
            disabled={change.disabled}
            aria-label={"Move part " + part + ", " + item.title}
            {...moveDrag(item, change)}
          >
            <Icon name="grip" />
          </PopoverTrigger>
          <PopoverContent aria-label={"Move part " + part}>
            {positions.map(
              ({ label, position }) =>
                position > 0 &&
                position <= count &&
                position !== part && (
                  <PopoverClose
                    key={label}
                    className="menu__item"
                    disabled={change.disabled}
                    onClick={() =>
                      change.submit({
                        action: "move",
                        artifact: item.id,
                        position: String(position),
                      })
                    }
                  >
                    {label}
                  </PopoverClose>
                ),
            )}
          </PopoverContent>
        </Popover>
      </div>
      <span className="group-number">{part}</span>
    </div>
  )
}

let suppressDragClick = false

function moveDrag(item: Entry, change: Change) {
  return {
    onClick: (event: ReactMouseEvent<HTMLButtonElement>) => {
      if (!suppressDragClick) return
      event.preventDefault()
      event.stopPropagation()
    },
    onPointerDown: (event: ReactPointerEvent<HTMLButtonElement>) => {
      if (event.button !== 0 || !event.isPrimary || change.disabled) return
      const grip = event.currentTarget
      const row = grip.closest("li")
      const ol = row?.closest("ol.lib-list")
      if (!row || !ol) return
      const rows = Array.from(ol.children).filter(
        (child): child is HTMLElement => child instanceof HTMLElement,
      )
      const from = rows.indexOf(row)
      if (from < 0) return
      const middles = rows.map((child) => child.offsetTop + child.offsetHeight / 2)
      const startY = event.clientY
      const startScroll = window.scrollY
      let y = startY
      let to = from
      let dragging = false
      let frame = 0
      const paint = () => {
        const offset = y - startY + window.scrollY - startScroll
        const middle = (middles[from] ?? 0) + offset
        to = middles.filter((value, index) => index !== from && value < middle).length
        row.style.transform = `translateY(${offset}px)`
        rows.forEach((child, index) => {
          if (index === from) return
          const shift =
            index > from && index <= to
              ? -row.offsetHeight
              : index < from && index >= to
                ? row.offsetHeight
                : 0
          child.style.transform = shift ? `translateY(${shift}px)` : ""
        })
      }
      const scroll = () => {
        const offset = y < 72 ? -12 : y > window.innerHeight - 72 ? 12 : 0
        if (offset) {
          window.scrollBy(0, offset)
          paint()
        }
        frame = window.requestAnimationFrame(scroll)
      }
      const controller = new AbortController()
      const { signal } = controller
      const end = () => {
        controller.abort()
        window.cancelAnimationFrame(frame)
        ol.removeAttribute("data-dragging")
        row.removeAttribute("data-dragged")
        for (const child of rows) child.style.transform = ""
        grip.removeAttribute("data-dragging")
      }
      grip.setPointerCapture?.(event.pointerId)
      grip.addEventListener(
        "pointermove",
        (move: PointerEvent) => {
          if (move.pointerId !== event.pointerId) return
          y = move.clientY
          if (!dragging) {
            if (Math.abs(y - startY) < 5) return
            dragging = true
            ol.setAttribute("data-dragging", "")
            row.setAttribute("data-dragged", "")
            frame = window.requestAnimationFrame(scroll)
          }
          paint()
        },
        { signal },
      )
      grip.addEventListener(
        "pointerup",
        () => {
          const moved = dragging && to !== from
          const dragged = dragging
          const target = to
          end()
          if (dragged) {
            suppressDragClick = true
            window.setTimeout(() => {
              suppressDragClick = false
            }, 80)
          }
          if (moved) {
            change.submit({ action: "move", artifact: item.id, position: String(target + 1) })
          }
        },
        { signal },
      )
      grip.addEventListener("pointercancel", end, { signal })
      document.addEventListener(
        "keydown",
        (key) => {
          if (!dragging || key.key !== "Escape") return
          key.preventDefault()
          key.stopPropagation()
          end()
        },
        { signal, capture: true },
      )
    },
  }
}

export function Items({ group: g, change }: { group: Page; change: Change }) {
  const list = useRef<HTMLOListElement>(null)
  const adding = g.mode === "add",
    editing = g.mode === "edit",
    series = g.kind === "series" && !adding
  const movable = series && editing && g.count > 1 && g.count === g.items.length
  useEffect(() => () => {
    const ol = list.current
    ol?.removeAttribute("data-dragging")
  }, [])
  if (!g.items.length)
    return (
      <div className="empty">
        <h2 className="empty__title">
          {adding
            ? "No artifacts found"
            : g.canCurate
              ? "Nothing in this " + g.kind + " yet"
              : "No artifacts to show"}
        </h2>
        {!adding && g.canCurate && (
          <>
            <p className="empty__text">
              {series ? "Add artifacts in reading order." : "Add artifacts that belong together."}
            </p>
            <p className="empty__actions">
              <Link className="btn" to={g.path} search={groupSearchFor(g, "add")}>
                <Icon name="plus" />
                Add artifacts
              </Link>
            </p>
          </>
        )}
      </div>
    )
  return (
    <>
      {editing && <h2 className="group-heading">{series ? "Parts" : "Artifacts"}</h2>}
      <ol ref={list} role="list" className="lib-list" aria-label={adding ? "Artifacts to add" : g.title}>
        {g.items.map((item, i) => (
          <li key={item.id} className="lib-row">
            {movable ? (
              <Move item={item} part={i + 1} count={g.count} change={change} />
            ) : series ? (
              <span className="lib-tile lib-tile--number" aria-hidden="true">
                {i + 1}
              </span>
            ) : (
              <span className="lib-tile" aria-hidden="true">
                <Format format={item.format} file />
              </span>
            )}
            <div className="cell-title">
              <Link to={item.path} search={itemSearch(g)}>
                {item.title}
              </Link>
              <div className="lib-facts">
                <span>{formatLabel(item.format)}</span>
                {item.metric && <span className="lib-metric">{item.metric}</span>}
                {item.author && <span className="lib-author">{item.author}</span>}
                <span className="lib-updated">
                  <Age date={item.updatedAt} />
                </span>
                <GroupLinks artifact={item.title} groups={item.groups} from={g.from} />
                {!adding && !editing && <Access visibility={item.visibility} />}
                {item.status === "draft" && (
                  <span className="lib-draft">
                    <span className="status status--idle">Draft</span>
                  </span>
                )}
                {item.archived && <Archived />}
              </div>
            </div>
            {adding && (
              <div className="group-item-actions">
                {item.groups.some((ref) => ref.path === g.path) ? (
                  <span className="muted">Added</span>
                ) : (
                  <Button
                    className="btn--sm"
                    aria-label={"Add " + item.title}
                    disabled={change.disabled}
                    onClick={() => change.submit({ action: "add", artifact: item.id })}
                  >
                    Add
                  </Button>
                )}
              </div>
            )}
            {editing && (
              <div className="group-item-actions">
                <Button
                  variant="icon"
                  aria-label={"Remove " + item.title}
                  title={"Remove from " + g.kind}
                  disabled={change.disabled}
                  onClick={() => change.submit({ action: "remove", artifact: item.id })}
                >
                  <Icon name="x" />
                </Button>
              </div>
            )}
          </li>
        ))}
      </ol>
    </>
  )
}

import { useSyncExternalStore } from "react"
import { flushSync } from "react-dom"
import { useNavigate } from "@tanstack/react-router"
import type { Filters } from "@/urls"
import { Icon } from "./icons"

// Compact or preview rows. The choice belongs to the device, not the address:
// it is kept per browser and shared by artifacts, collections and series.
export type Layout = "compact" | "preview"

const key = "arto-library-layout"
const changed = "arto:library-layout"
// Holds the choice for this page where storage is unavailable.
let unsaved: Layout | undefined

function stored(): Layout {
  if (unsaved) return unsaved
  try {
    return localStorage.getItem(key) === "preview" ? "preview" : "compact"
  } catch {
    return "compact"
  }
}

function save(layout: Layout) {
  try {
    if (layout === "preview") localStorage.setItem(key, layout)
    else localStorage.removeItem(key)
    unsaved = undefined
  } catch {
    unsaved = layout
  }
  document.dispatchEvent(new CustomEvent(changed))
}

function subscribe(change: () => void) {
  document.addEventListener(changed, change)
  window.addEventListener("storage", change)
  return () => {
    document.removeEventListener(changed, change)
    window.removeEventListener("storage", change)
  }
}

// Links from before this choice was stored say view=grid. They open previews
// without changing what the device remembers.
export function useLayout(view: Filters["view"]): Layout {
  const layout = useSyncExternalStore(subscribe, stored)
  return view === "grid" ? "preview" : layout
}

// Rows change height with the layout. Keep the one being read where it is.
function keepingPlace(change: () => void) {
  const row =
    window.scrollY > 0
      ? Array.from(document.querySelectorAll<HTMLElement>("#main [data-item]")).find(
          (item) => item.getBoundingClientRect().top >= 0,
        )
      : undefined
  const top = row?.getBoundingClientRect().top ?? 0
  flushSync(change)
  if (row) window.scrollBy(0, row.getBoundingClientRect().top - top)
}

const choices: { layout: Layout; label: string; icon: string }[] = [
  { layout: "compact", label: "Compact", icon: "list" },
  { layout: "preview", label: "Preview", icon: "layout-list" },
]

export function LayoutToggle({ home, filters }: { home: string; filters: Filters }) {
  const current = useLayout(filters.view)
  const navigate = useNavigate()
  return (
    <div className="segmented lib__layout" role="group" aria-label="Layout">
      {choices.map(({ layout, label, icon }) => (
        <button
          key={layout}
          type="button"
          aria-pressed={layout === current}
          aria-label={label}
          title={label}
          onClick={() => {
            keepingPlace(() => save(layout))
            if (filters.view)
              void navigate({
                to: home,
                search: { ...filters, view: undefined },
                replace: true,
                resetScroll: false,
              })
          }}
        >
          <Icon name={icon} small />
        </button>
      ))}
    </div>
  )
}

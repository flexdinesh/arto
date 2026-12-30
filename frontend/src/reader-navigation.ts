import { useEffect, useEffectEvent, useLayoutEffect, useRef, type MouseEvent } from "react"
import { useRouter } from "@tanstack/react-router"
import type { Artifact } from "./api/client"
import { usableKey } from "./components/common"
import { designView, parseSearch, position, stringifySearch, type DesignView, type Reading } from "./urls"
import { plainClick } from "../../internal/ui/static/js/viewer.js"

type Layer = "source" | "focus" | "panel"
export type Panel = Exclude<Reading["panel"], undefined | "none">

declare module "@tanstack/react-router" {
  interface HistoryState {
    artoReader?: Layer
  }
}

export function useReaderNavigation(artifact: Artifact, search: Reading, hasToc: boolean) {
  const router = useRouter()
  const { from, type, group, panel, focus: requestedFocus } = search
  const context = { ...designView.parse(search), from, type, group, panel, focus: requestedFocus }
  const source = artifact.hasSource && !!(search.view || search.json_view || search.csv_view)
  const focus = !source && requestedFocus === "1"
  const html = artifact.format === "html"
  const active: Panel | undefined = focus
    ? undefined
    : panel === "details" ||
        (panel === "revisions" && artifact.canEdit) ||
        (panel === "contents" && hasToc)
      ? panel
      : (html && panel !== "none") || (artifact.format === "design" && panel === "about")
        ? "about"
        : undefined
  const about = focus ? panel === "about" : active === "about"
  const opener = useRef<HTMLElement | null>(null)
  const previous = useRef(active)
  useLayoutEffect(() => {
    if (previous.current && !active && !focus && !source) {
      const closed = previous.current
      const target = opener.current
      if (target?.isConnected && target !== document.body) target.focus({ preventScroll: true })
      else
        document
          .querySelector<HTMLElement>(
            matchMedia("(max-width: 63.999rem)").matches
              ? closed === "contents"
                ? ".art-bar__contents"
                : ".art-bar__more"
              : ".art-bar__end [aria-keyshortcuts=i]",
          )
          ?.focus({ preventScroll: true })
      opener.current = null
    }
    previous.current = active
  }, [active, focus, source])
  const pin = artifact.file ? String(artifact.version) : search.file_version
  const sourcePage = { ...position.parse(search), file_version: pin }
  const sourceSearch: Reading = { ...context, ...sourcePage, view: "source" }
  const focusSearch: Reading = {
    ...search,
    focus: focus ? undefined : "1",
    panel: panel === "about" ? undefined : panel,
  }

  function move(next: Reading, push?: Layer) {
    void router.navigate({
      from: "/p/$id",
      to: ".",
      search: next,
      hash: location.hash.slice(1),
      resetScroll: false,
      hashScrollIntoView: false,
      replace: !push,
      state: push ? { artoReader: push } : true,
    })
  }
  // Close a pushed layer with Back. A direct link has no reader entry beneath it.
  function close(layer: Layer, next: Reading) {
    if (router.history.location.state.artoReader === layer) router.history.back()
    else move(next)
  }
  function toggleFocus() {
    if (focus) close("focus", focusSearch)
    else move(focusSearch, "focus")
  }
  function openSource(offset?: number) {
    if (!artifact.hasSource || source) return
    if (offset === undefined) move(sourceSearch, "source")
    else move({ ...context, view: "source", file_version: pin, offset: String(offset) }, "source")
  }
  function pageSource(query: string) {
    move({
      ...context,
      view: "source",
      ...position.parse(parseSearch(query)),
      file_version: pin,
    })
  }
  function closeSource() {
    close("source", { ...context, file_version: search.file_version })
  }
  function panelSearch(next?: Panel): Reading {
    return { ...search, panel: next ?? (html ? "none" : undefined) }
  }
  function changePanel(next?: Panel) {
    if (next === active) return
    if (!next) {
      close("panel", panelSearch())
      return
    }
    if (!active && document.activeElement instanceof HTMLElement)
      opener.current = document.activeElement
    move(panelSearch(next), active ? undefined : "panel")
  }
  function panelLink(next: Panel, toggle = false) {
    const target = toggle && active === next ? undefined : next
    return {
      href: artifact.path + stringifySearch(panelSearch(target)),
      onClick(event: MouseEvent<HTMLAnchorElement>) {
        if (!plainClick(event)) return
        event.preventDefault()
        changePanel(target)
      },
    }
  }
  function setAbout(open: boolean) {
    if (focus) move({ ...search, panel: open ? "about" : "none" })
    else changePanel(open ? "about" : undefined)
  }

  // Router history keeps only the latest view, so Back still leaves the design.
  function showDesign(view: DesignView) {
    move({ ...search, ...view })
  }

  const shortcut = useEffectEvent((event: KeyboardEvent) => {
    if (
      source ||
      !usableKey(event) ||
      event.repeat ||
      event.altKey ||
      event.metaKey ||
      event.ctrlKey ||
      event.shiftKey ||
      document.querySelector(":popover-open,dialog[open],[data-popup-open],.sheet")
    )
      return
    if (event.key === "f" || (focus && event.key === "Escape")) toggleFocus()
    else if (!focus && event.key === "i") changePanel(active === "details" ? undefined : "details")
    else if (active && event.key === "Escape") changePanel()
    else if (event.key === "u" && artifact.hasSource) openSource()
    else return
    event.preventDefault()
  })
  useEffect(() => {
    const keydown = (event: KeyboardEvent) => shortcut(event)
    document.addEventListener("keydown", keydown)
    return () => document.removeEventListener("keydown", keydown)
  }, [])

  return {
    focus,
    about,
    explicitAbout: panel === "about",
    source,
    active,
    panelLink,
    changePanel,
    setAbout,
    toggleFocus,
    showDesign,
    openSource,
    pageSource,
    closeSource,
    sourceQuery: stringifySearch(sourcePage).slice(1),
    sourceHref: artifact.path + stringifySearch(sourceSearch),
    focusHref: artifact.path + stringifySearch(focusSearch),
  }
}

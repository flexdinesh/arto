import { useEffectEvent, useLayoutEffect, type RefObject } from "react"

// A fixed stage also works where the browser disallows fullscreen. Keep the
// page behind it out of the tab order in both cases, including after unmount.
export function usePresentation(
  stage: RefObject<HTMLElement | null>,
  presenting: boolean,
  finish: () => void,
) {
  const onExit = useEffectEvent(finish)
  useLayoutEffect(() => {
    const el = stage.current
    if (!el || !presenting) return
    let active = true
    const background: HTMLElement[] = []
    for (
      let node: HTMLElement | null = el;
      node?.parentElement && node !== document.body;
      node = node.parentElement
    ) {
      for (const sibling of node.parentElement.children) {
        if (
          !(sibling instanceof HTMLElement) ||
          sibling === node ||
          sibling.inert ||
          sibling.matches("script,dialog")
        )
          continue
        sibling.inert = true
        background.push(sibling)
      }
    }
    document.documentElement.classList.add("slides-open")
    el.focus({ preventScroll: true })

    function fullscreenChanged() {
      if (document.fullscreenElement !== el) onExit()
    }
    document.addEventListener("fullscreenchange", fullscreenChanged)
    if (document.fullscreenEnabled && el.requestFullscreen) {
      void el
        .requestFullscreen()
        .then(() => {
          if (!active && document.fullscreenElement === el) return document.exitFullscreen()
        })
        .catch(() => {
          /* Fixed positioning remains active. */
        })
    }
    return () => {
      document.removeEventListener("fullscreenchange", fullscreenChanged)
      active = false
      document.documentElement.classList.remove("slides-open")
      for (const sibling of background) sibling.inert = false
      if (document.fullscreenElement === el) void document.exitFullscreen().catch(() => {})
    }
  }, [presenting, stage])
}

export function navigate(
  event: KeyboardEvent,
  view: HTMLElement,
  index: number,
  last: number,
  more: boolean,
  go: (to: number) => void,
  exit: () => void,
) {
  if (
    event.defaultPrevented ||
    event.isComposing ||
    event.altKey ||
    event.ctrlKey ||
    event.metaKey ||
    document.querySelector("dialog[open],:popover-open")
  )
    return
  const target = event.target instanceof Element ? event.target : null
  if (event.key === "Escape") exit()
  else if (
    target?.closest(
      "input, select, textarea, [contenteditable], summary, [role=button], a[href], pre, table, .ondine-diagram, .post-chart, .post-component",
    )
  )
    return
  else if (event.key === " " && target?.closest("button")) return
  else if (["ArrowRight", "PageDown", " "].includes(event.key)) go(index + 1)
  else if (["ArrowLeft", "PageUp"].includes(event.key)) go(index - 1)
  else if (event.key === "ArrowDown" && !more) go(index + 1)
  else if (event.key === "ArrowUp" && view.scrollTop === 0) go(index - 1)
  else if (event.key === "ArrowUp" || event.key === "ArrowDown")
    view.scrollBy(0, event.key === "ArrowDown" ? 64 : -64)
  else if (event.key === "Home") go(0)
  else if (event.key === "End") go(last)
  else return
  event.preventDefault()
}

export function swipe(view: HTMLElement, step: (offset: number) => void, signal: AbortSignal) {
  let start: Touch | undefined
  const options = { passive: true, signal }
  view.addEventListener(
    "touchstart",
    (event) => {
      start = undefined
      if (
        event.touches.length !== 1 ||
        !(event.target instanceof Element) ||
        event.target.closest(
          "a, button, input, select, textarea, summary, [contenteditable], .post-component",
        )
      )
        return
      for (
        let node: Element | null = event.target;
        node && node !== view;
        node = node.parentElement
      ) {
        if (node.clientWidth && node.scrollWidth > node.clientWidth) return
      }
      start = event.touches[0]
    },
    options,
  )
  view.addEventListener(
    "touchcancel",
    () => {
      start = undefined
    },
    options,
  )
  view.addEventListener(
    "touchend",
    (event) => {
      const from = start
      start = undefined
      const end = event.changedTouches[0]
      if (!from || !end || event.touches.length || !window.getSelection()?.isCollapsed) return
      const dx = end.clientX - from.clientX
      const dy = end.clientY - from.clientY
      if (Math.abs(dx) > Math.max(50, 2 * Math.abs(dy))) step(dx < 0 ? 1 : -1)
    },
    options,
  )
}

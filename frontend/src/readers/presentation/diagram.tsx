import { memo, useLayoutEffect, useRef, useState, type RefObject } from "react"
import { Icon } from "@/components/icons"
import { Button } from "@/components/ui/button"
import type { PresentationProps } from "./index"
import { edges } from "./overflow"

const maximum = 4

export function Diagram({ html, title }: PresentationProps) {
  const view = useRef<HTMLDivElement>(null)
  const zoom = useRef<(scale: number) => void>(null)
  const [level, setLevel] = useState({ scale: 1, minimum: 0 })

  useLayoutEffect(() => {
    const el = view.current
    const svg = el?.querySelector<SVGSVGElement>(".ondine-diagram > svg")
    const frame = svg?.parentElement
    if (!el || !svg || !frame || !window.ResizeObserver) return
    const { width, height } = svg.viewBox.baseVal
    if (!width || !height) return

    // Measure both sides of the width change synchronously. The anchor is
    // the point under the viewport center, relative to the diagram center.
    let scale = 1
    let minimum = 0
    const resizeTo = (next: number) => {
      const x = (el.scrollLeft + (el.clientWidth - el.scrollWidth) / 2) / scale
      const y = (el.scrollTop + (el.clientHeight - el.scrollHeight) / 2) / scale
      scale = Math.min(maximum, Math.max(minimum, next))
      svg.style.width = width * scale + "px"
      el.scrollLeft = (el.scrollWidth - el.clientWidth) / 2 + x * scale
      el.scrollTop = (el.scrollHeight - el.clientHeight) / 2 + y * scale
      el.classList.toggle(
        "is-pannable",
        el.scrollWidth > el.clientWidth || el.scrollHeight > el.clientHeight,
      )
      edges(el)
      setLevel({ scale, minimum })
    }
    zoom.current = resizeTo
    el.classList.add("is-ready")
    const observer = new ResizeObserver(() => {
      const padding = 2 * (parseFloat(getComputedStyle(frame).paddingLeft) || 0)
      const fit = Math.min(
        1,
        (el.clientWidth - padding) / width,
        (el.clientHeight - padding) / height,
      )
      if (fit <= 0) return
      const previous = minimum
      minimum = fit
      if (previous) resizeTo(scale === previous ? fit : scale)
      else if (fit < 0.75) {
        // Wide or tall diagrams start at readable size, from the beginning.
        resizeTo(1)
        el.scrollLeft = el.scrollTop = 0
        edges(el)
      } else resizeTo(fit)
    })
    observer.observe(el, { box: "border-box" })
    return () => {
      observer.disconnect()
      zoom.current = null
      el.classList.remove("is-ready", "is-pannable", "is-overflowing", "is-at-end")
      setLevel({ scale: 1, minimum: 0 })
    }
  }, [html])

  return (
    <div className="md-diagram">
      <div className="diagram-tools" role="group" aria-label="Diagram zoom" hidden={!level.minimum}>
        <Button
          variant="icon"
          aria-label="Zoom out"
          title="Zoom out"
          disabled={level.scale === level.minimum}
          onClick={() => zoom.current?.(level.scale / 1.5)}
        >
          <Icon name="minus" />
        </Button>
        <output aria-label="Zoom level">{Math.round(level.scale * 100)}%</output>
        <Button
          variant="icon"
          aria-label="Zoom in"
          title="Zoom in"
          disabled={level.scale === maximum}
          onClick={() => zoom.current?.(level.scale * 1.5)}
        >
          <Icon name="plus" />
        </Button>
        <Button variant="quiet" title="Fit diagram" onClick={() => zoom.current?.(level.minimum)}>
          Fit
        </Button>
      </div>
      <DiagramView view={view} html={html} title={title} />
    </div>
  )
}

// Keep the server-rendered SVG, its links and native touch scrolling intact.
const DiagramView = memo(function DiagramView({
  view,
  html,
  title,
}: {
  view: RefObject<HTMLDivElement | null>
  html: string
  title: string
}) {
  const drag = useRef<{ id: number; left: number; top: number } | null>(null)
  return (
    <div
      ref={view}
      className="diagram-view"
      role="region"
      aria-label={title + " diagram"}
      tabIndex={0}
      onScroll={(event) => edges(event.currentTarget)}
      onPointerDown={(event) => {
        const el = event.currentTarget
        if (
          event.pointerType !== "mouse" ||
          event.button !== 0 ||
          !el.classList.contains("is-pannable") ||
          (event.target instanceof Element && event.target.closest("a"))
        )
          return
        el.setPointerCapture(event.pointerId)
        drag.current = {
          id: event.pointerId,
          left: el.scrollLeft + event.clientX,
          top: el.scrollTop + event.clientY,
        }
      }}
      onPointerMove={(event) => {
        const start = drag.current
        if (start?.id !== event.pointerId) return
        event.currentTarget.scrollLeft = start.left - event.clientX
        event.currentTarget.scrollTop = start.top - event.clientY
      }}
      onLostPointerCapture={() => {
        drag.current = null
      }}
      dangerouslySetInnerHTML={{ __html: html }}
    />
  )
})

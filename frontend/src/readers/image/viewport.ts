import { useLayoutEffect, useRef, useState, type KeyboardEvent, type PointerEvent } from "react"

type Size = { width: number; height: number }
type Point = { x: number; y: number }
type Position = Point & { mode: "fit" | "actual" | "zoom"; scale: number }

const fit: Position = { mode: "fit", scale: 1, x: 0, y: 0 }
const maximum = 8
const clamp = (value: number, limit: number) => Math.max(-limit, Math.min(limit, value))

function layout(image: Size, stage: Size, position: Position) {
  const fitted = Math.min(1, stage.width / image.width, stage.height / image.height)
  const scale = position.mode === "fit" ? fitted : position.scale
  const width = image.width * scale
  const height = image.height * scale
  // Rounding a fractional fit must never capture native touch or arrow scrolling.
  const limitX = position.mode === "fit" ? 0 : Math.max(0, (width - stage.width) / 2)
  const limitY = position.mode === "fit" ? 0 : Math.max(0, (height - stage.height) / 2)
  return {
    stage,
    width,
    height,
    fitted,
    scale,
    limitX,
    limitY,
    mode: position.mode,
    x: clamp(position.x, limitX),
    y: clamp(position.y, limitY),
  }
}

export function useViewport(image: Size, focus: boolean) {
  const { width, height } = image
  const stage = useRef<HTMLDivElement>(null)
  const pointers = useRef(new Map<number, Point>())
  const [view, setView] = useState(() => layout(image, image, fit))
  const [dragging, setDragging] = useState(false)
  const { scale, x, y, limitX, limitY } = view
  const pannable = limitX > 0 || limitY > 0

  useLayoutEffect(() => {
    const node = stage.current
    if (!node) return
    const bar = focus ? null : node.closest(".art-page")?.querySelector<HTMLElement>(".art-bar")
    const viewer = node.closest<HTMLElement>("[data-image-viewer]")
    const measure = () => {
      const size = { width: node.clientWidth, height: node.clientHeight }
      if (size.width && size.height) {
        setView((current) => layout({ width, height }, size, current))
      }
      if (bar && viewer) {
        const top = parseFloat(getComputedStyle(bar).top) || 0
        viewer.style.setProperty("--image-toolbar-top", `${top + bar.offsetHeight}px`)
      }
    }
    measure()
    const observer = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(measure)
    observer?.observe(node)
    if (bar) observer?.observe(bar)
    window.addEventListener("resize", measure)
    const active = pointers.current
    const release = () => {
      for (const id of active.keys()) {
        if (node.hasPointerCapture(id)) node.releasePointerCapture(id)
      }
      active.clear()
      setDragging(false)
    }
    window.addEventListener("blur", release)
    return () => {
      observer?.disconnect()
      window.removeEventListener("resize", measure)
      window.removeEventListener("blur", release)
      viewer?.style.removeProperty("--image-toolbar-top")
      release()
    }
  }, [width, height, focus])

  function reset(mode: "fit" | "actual") {
    setView((current) => layout(image, current.stage, { ...fit, mode }))
  }
  function pan(dx: number, dy: number) {
    if (clamp(x + dx, limitX) === x && clamp(y + dy, limitY) === y) return false
    setView((current) =>
      layout(image, current.stage, { ...current, x: current.x + dx, y: current.y + dy }),
    )
    return true
  }
  function zoom(factor: number, px = 0, py = 0, dx = 0, dy = 0) {
    setView((current) => {
      const next = Math.max(current.fitted / 2, Math.min(maximum, current.scale * factor))
      const ratio = next / current.scale
      return layout(image, current.stage, {
        mode: "zoom",
        scale: next,
        x: px + (current.x - px) * ratio + dx,
        y: py + (current.y - py) * ratio + dy,
      })
    })
  }
  const directions = [
    { name: "left", key: "ArrowLeft", dx: 1, dy: 0, disabled: x >= limitX },
    { name: "up", key: "ArrowUp", dx: 0, dy: 1, disabled: y >= limitY },
    { name: "down", key: "ArrowDown", dx: 0, dy: -1, disabled: y <= -limitY },
    { name: "right", key: "ArrowRight", dx: -1, dy: 0, disabled: x <= -limitX },
  ]
  function onKeyDown(event: KeyboardEvent) {
    if (event.altKey || event.ctrlKey || event.metaKey) return
    const direction = directions.find((d) => d.key === event.key)
    if (direction) {
      const step = event.shiftKey ? 120 : 40
      if (pan(direction.dx * step, direction.dy * step)) event.preventDefault()
      return
    }
    switch (event.key) {
      case "0":
        reset("fit")
        break
      case "1":
        reset("actual")
        break
      case "+":
      case "=":
        zoom(1.25)
        break
      case "-":
        zoom(1 / 1.25)
        break
      default:
        return
    }
    event.preventDefault()
  }

  function onPointerDown(event: PointerEvent<HTMLDivElement>) {
    if (!pannable || event.button !== 0 || pointers.current.size >= 2) return
    event.currentTarget.setPointerCapture(event.pointerId)
    pointers.current.set(event.pointerId, { x: event.clientX, y: event.clientY })
    event.currentTarget.focus({ preventScroll: true })
    setDragging(true)
  }
  function onPointerMove(event: PointerEvent<HTMLDivElement>) {
    const active = pointers.current
    const before = active.get(event.pointerId)
    if (!before) return
    const point = { x: event.clientX, y: event.clientY }
    active.set(event.pointerId, point)
    const dx = point.x - before.x
    const dy = point.y - before.y
    const other = Array.from(active.values()).find((p) => p !== point)
    if (!other) {
      pan(dx, dy)
      return
    }
    // Keep the image under the moving midpoint of both fingers.
    const initial = Math.hypot(before.x - other.x, before.y - other.y)
    const distance = Math.hypot(point.x - other.x, point.y - other.y)
    const bounds = event.currentTarget.getBoundingClientRect()
    const px = (before.x + other.x - bounds.width) / 2 - bounds.left
    const py = (before.y + other.y - bounds.height) / 2 - bounds.top
    zoom(distance / Math.max(1, initial), px, py, dx / 2, dy / 2)
  }
  function finish(event: PointerEvent) {
    pointers.current.delete(event.pointerId)
    if (!pointers.current.size) setDragging(false)
  }
  return {
    view,
    reset,
    zoom,
    pan,
    directions,
    pannable,
    dragging,
    atMin: scale <= view.fitted / 2,
    atMax: scale >= maximum,
    stage,
    handlers: {
      onKeyDown,
      onPointerDown,
      onPointerMove,
      onPointerUp: finish,
      onPointerCancel: finish,
      onLostPointerCapture: finish,
    },
  }
}

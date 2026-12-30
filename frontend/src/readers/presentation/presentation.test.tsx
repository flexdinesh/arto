// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { afterEach, beforeEach, expect, it, vi } from "vitest"
import { Diagram, Slides } from "./index"

const deck = {
  title: "Release",
  html: `<div class="slides" data-slides>
    <section class="slide" id="slide-1" data-slide-title="Start" aria-label="Slide 1 of 3">
      <a href="#build">Build steps</a><details><summary>Notes</summary>Read me</details>
    </section>
    <section class="slide" id="slide-2" data-slide-title="Build" aria-label="Slide 2 of 3">
      <h2 id="build">Build</h2><pre><code>go build</code></pre>
    </section>
    <section class="slide" id="slide-3" aria-label="Slide 3 of 3">Ship</section>
  </div>`,
  focus: false,
  copyUrl: "https://arto.example/p/release",
}

const button = (name: string) => screen.getByRole("button", { name })
const scroll = vi.fn()
beforeEach(() => {
  history.replaceState({ reader: true }, "", "/p/release?focus=1#slide-1")
  Element.prototype.scrollIntoView = scroll
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  Reflect.deleteProperty(Element.prototype, "scrollIntoView")
  scroll.mockClear()
})

it("keeps a live deck through focus and presentation, restores reading position and focus", () => {
  function Page({ focus }: { focus: boolean }) {
    return (
      <div className={focus ? "focus" : "art"}>
        <nav className="focus__dock" aria-label="Focus" />
        <Slides {...deck} focus={focus} />
      </div>
    )
  }
  const page = render(<Page focus={false} />)
  const notes = screen.getByText("Notes").closest("details")
  if (!notes) throw new Error("No speaker notes")
  notes.open = true
  const outline = screen.getByRole("complementary", { name: "Slide outline" })
  fireEvent.click(within(outline).getByRole("link", { name: /Build/ }))
  expect(location.hash).toBe("#slide-2")
  page.rerender(<Page focus />)
  const dock = screen.getByRole("navigation", { name: "Focus" })
  const present = within(dock).getByRole("button", { name: "Present" })
  fireEvent.click(present)
  expect(dock.inert).toBe(true)
  expect(screen.getByRole("progressbar").getAttribute("value")).toBe("2")
  fireEvent.keyDown(screen.getByText("go build"), { key: "ArrowRight" })
  expect(location.hash).toBe("#slide-2")
  fireEvent.keyDown(document, { key: "ArrowRight" })
  expect(location.hash).toBe("#slide-3")
  expect(button("Next slide").hasAttribute("disabled")).toBe(true)
  fireEvent.keyDown(document, { key: "Escape" })
  expect(dock.inert).toBe(false)
  expect(document.activeElement).toBe(present)
  expect(scroll.mock.contexts.at(-1)).toBe(document.getElementById("slide-3"))
  expect(screen.getByText("Notes").closest("details")).toBe(notes)
  expect(notes.open).toBe(true)
  expect(button("Copy code")).toBeTruthy()
})

it("follows heading fragments, jumps by number and copies the current slide", async () => {
  const writeText = vi.fn()
  vi.stubGlobal("isSecureContext", true)
  vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } })
  render(<Slides {...deck} />)
  fireEvent.click(button("Present"))
  history.replaceState({ reader: true }, "", "#build")
  fireEvent(window, new HashChangeEvent("hashchange"))
  expect(location.hash).toBe("#slide-2")
  const input = screen.getByLabelText("Go to slide", { selector: "input" })
  fireEvent.change(input, { target: { value: "3" } })
  fireEvent.click(screen.getByText("Go"))
  expect(location.hash).toBe("#slide-3")
  expect(history.state).toEqual({ reader: true })
  fireEvent.click(button("Exit presentation"))
  await act(async () => {
    fireEvent.click(button("Copy slide link"))
  })
  expect(writeText).toHaveBeenCalledWith(deck.copyUrl + "#slide-3")
})

it("scrolls tall slides before advancing, respects swipe direction and releases global handlers", () => {
  const page = render(<Slides {...deck} copyUrl="" />)
  expect(screen.queryByRole("button", { name: "Copy slide link" })).toBeNull()
  const view = document.getElementById("slide-1")?.parentElement?.parentElement
  if (!view) throw new Error("No deck viewport")
  Object.defineProperties(view, { clientHeight: { value: 300 }, scrollHeight: { value: 700 } })
  view.scrollBy = vi.fn()
  fireEvent.click(button("Present"))
  fireEvent.keyDown(document, { key: "ArrowDown" })
  expect(view.scrollBy).toHaveBeenCalledWith(0, 64)
  expect(location.hash).toBe("#slide-1")
  view.scrollTop = 400
  fireEvent.scroll(view)
  fireEvent.keyDown(document, { key: "ArrowDown" })
  expect(location.hash).toBe("#slide-2")
  expect(view.scrollTop).toBe(0)
  function swipe(target: Element) {
    fireEvent.touchStart(target, { touches: [{ clientX: 200, clientY: 50 }] })
    fireEvent.touchEnd(target, { touches: [], changedTouches: [{ clientX: 90, clientY: 55 }] })
  }
  swipe(screen.getByText("Build steps"))
  expect(location.hash).toBe("#slide-2")
  swipe(screen.getByRole("heading", { name: "Build" }))
  expect(location.hash).toBe("#slide-3")
  page.unmount()
  fireEvent.keyDown(document, { key: "Home" })
  expect(location.hash).toBe("#slide-3")
  expect(document.documentElement.classList.contains("slides-open")).toBe(false)
})

it("waits for fullscreen exit before returning to the slide and respects existing inert controls", async () => {
  const page = render(
    <>
      <button inert>Unavailable</button>
      <Slides {...deck} />
    </>,
  )
  const stage = screen.getByRole("region", { name: deck.title })
  const request = vi.fn(async () => {})
  const exit = vi.fn(async () => {})
  let fullscreen: HTMLElement | null = null
  Object.defineProperties(document, {
    fullscreenEnabled: { configurable: true, value: true },
    fullscreenElement: { configurable: true, get: () => fullscreen },
    exitFullscreen: { configurable: true, value: exit },
  })
  try {
    stage.requestFullscreen = request
    await act(async () => {
      fireEvent.click(button("Present"))
    })
    expect(request).toHaveBeenCalledOnce()
    fullscreen = stage
    fireEvent(document, new Event("fullscreenchange"))
    fireEvent.keyDown(document, { key: "End" })
    scroll.mockClear()
    fireEvent.click(button("Exit presentation"))
    expect(exit).toHaveBeenCalledOnce()
    expect(scroll).not.toHaveBeenCalled()
    fullscreen = null
    fireEvent(document, new Event("fullscreenchange"))
    expect(scroll.mock.contexts.at(-1)).toBe(document.getElementById("slide-3"))
    expect(page.getByText("Unavailable").hasAttribute("inert")).toBe(true)
  } finally {
    page.unmount()
    for (const key of ["fullscreenEnabled", "fullscreenElement", "exitFullscreen"])
      Reflect.deleteProperty(document, key)
  }
})

it("tracks the reading line and honors a short final slide at the page bottom", () => {
  render(<Slides {...deck} copyUrl="arto-dev://artifact/abc" />)
  expect(screen.queryByRole("button", { name: "Copy slide link" })).toBeNull()
  const slides = screen.getAllByRole("region", { name: /^Slide \d of 3/ })
  for (const [i, slide] of slides.entries()) {
    vi.spyOn(slide, "getBoundingClientRect").mockImplementation(
      () => new DOMRect(0, i * 600 - window.scrollY, 800, i === 2 ? 180 : 600),
    )
  }
  vi.stubGlobal("scrollY", 500)
  fireEvent.scroll(window)
  expect(screen.getByText("2 / 3")).toBeTruthy()
  vi.stubGlobal("scrollY", 620)
  fireEvent.scroll(window)
  expect(screen.getByText("3 / 3")).toBeTruthy()
  fireEvent.click(button("Present"))
  expect(location.hash).toBe("#slide-3")
})

it("fits wide diagrams, preserves manual zoom on resize and leaves links out of mouse panning", () => {
  const disconnect = vi.fn()
  let resize = () => {}
  vi.stubGlobal(
    "ResizeObserver",
    class {
      constructor(callback: () => void) {
        resize = callback
      }
      observe() {}
      disconnect = disconnect
    },
  )
  const html =
    '<div class="ondine-diagram"><svg viewBox="0 0 1000 400"><a href="#end"><text>Finish</text></a></svg></div>'
  const page = render(<Diagram {...deck} html={html} />)
  const view = screen.getByRole("region", { name: "Release diagram" })
  const svg = view.querySelector("svg")
  if (!svg) throw new Error("Missing diagram")
  let width = 400
  let offset = 0
  Object.defineProperties(view, {
    // The browser clamps scroll offsets when the content fits. jsdom has no layout.
    scrollLeft: {
      get: () => offset,
      set: (next: number) => {
        offset = Math.max(0, Math.min(next, view.scrollWidth - width))
      },
    },
    clientWidth: { get: () => width },
    clientHeight: { value: 400 },
    scrollWidth: { get: () => Math.max(width, parseFloat(svg.style.width) || 1000) },
    scrollHeight: { value: 400 },
  })
  view.setPointerCapture = vi.fn()
  act(() => resize())
  expect(screen.getByLabelText("Zoom level").textContent).toBe("100%")
  expect(view.scrollLeft).toBe(0)
  fireEvent.click(button("Fit"))
  expect(svg.style.width).toBe("400px")
  width = 500
  act(() => resize())
  expect(svg.style.width).toBe("500px")
  fireEvent.click(button("Zoom in"))
  expect(view.scrollLeft).toBe(125)
  page.rerender(<Diagram {...deck} html={html} focus />)
  width = 600
  act(() => resize())
  expect(svg.style.width).toBe("750px")
  const mouse = { pointerType: "mouse", button: 0, pointerId: 1, clientX: 200, clientY: 0 }
  fireEvent.pointerDown(screen.getByText("Finish"), mouse)
  expect(view.setPointerCapture).not.toHaveBeenCalled()
  fireEvent.pointerDown(view, mouse)
  const left = view.scrollLeft
  fireEvent.pointerMove(view, { ...mouse, clientX: 175 })
  expect(view.scrollLeft).toBe(left + 25)
  fireEvent.lostPointerCapture(view, mouse)
  fireEvent.pointerMove(view, { ...mouse, clientX: 100 })
  expect(view.scrollLeft).toBe(left + 25)
  page.unmount()
  expect(disconnect).toHaveBeenCalled()
})

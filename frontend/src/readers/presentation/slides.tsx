import {
  memo,
  useEffect,
  useEffectEvent,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type RefObject,
} from "react"
import { createPortal } from "react-dom"
import { Button } from "@/components/ui/button"
import { Icon } from "@/components/icons"
import { enhance } from "@/enhance"
import { copyText } from "../../../../internal/ui/static/js/clipboard.js"
import type { PresentationProps } from "./index"
import { Outline, Picker } from "./outline"
import { edges } from "./overflow"
import { navigate, swipe, usePresentation } from "./present"

// React owns the controls. The same sanitized sections and sandbox frames
// stay in place through scroll, focus, presentation and outline changes.
const Deck = memo(function Deck({
  html,
  view,
}: {
  html: string
  view: RefObject<HTMLDivElement | null>
}) {
  useEffect(() => {
    const root = view.current
    if (!root) return
    const cleanup = enhance(root)
    const controller = new AbortController()
    const observer =
      window.ResizeObserver &&
      new ResizeObserver((entries) => {
        for (const entry of entries) edges(entry.target)
      })
    for (const el of root.querySelectorAll(".ondine-diagram, .post-chart__plot, .table-wrap")) {
      el.addEventListener("scroll", () => edges(el), { signal: controller.signal, passive: true })
      observer?.observe(el)
      edges(el)
    }
    return () => {
      controller.abort()
      observer?.disconnect()
      cleanup()
    }
  }, [html, view])
  return (
    <div
      ref={view}
      className="reader__body prose"
      data-zoomable=""
      dangerouslySetInnerHTML={{ __html: html }}
    />
  )
})

function CopySlide({ url }: { url: string }) {
  const [feedback, setFeedback] = useState("")
  useEffect(() => {
    if (!feedback) return
    const timer = setTimeout(() => setFeedback(""), 1800)
    return () => clearTimeout(timer)
  }, [feedback])
  async function copy() {
    try {
      await copyText(url)
      setFeedback("Link copied to clipboard")
    } catch {
      setFeedback("Copy failed")
    }
  }
  return (
    <Button
      variant="icon"
      title={feedback || "Copy slide link"}
      aria-label="Copy slide link"
      onClick={copy}
    >
      <Icon name={feedback ? (feedback === "Copy failed" ? "x" : "check") : "link"} />
      <span role="status" className="visually-hidden">
        {feedback}
      </span>
    </Button>
  )
}

function readingIndex(slides: HTMLElement[], tools: HTMLElement | null) {
  const top = Math.max(0, tools?.getBoundingClientRect().bottom ?? 0)
  const line = top + Math.min(160, (window.innerHeight - top) / 3)
  const last = slides.at(-1)
  if (
    window.scrollY > 0 &&
    last &&
    last.getBoundingClientRect().bottom <= window.innerHeight &&
    document.documentElement.scrollHeight <= window.innerHeight + window.scrollY + 1
  )
    return slides.length - 1
  return Math.max(
    0,
    slides.findLastIndex((slide) => {
      const box = slide.getBoundingClientRect()
      return box.height > 0 && box.top <= line
    }),
  )
}

export function Slides({ html, title, copyUrl, focus }: PresentationProps) {
  const stage = useRef<HTMLDivElement>(null)
  const view = useRef<HTMLDivElement>(null)
  const tools = useRef<HTMLDivElement>(null)
  const present = useRef<HTMLButtonElement>(null)
  const picker = useRef<HTMLElement>(null)
  const pickerId = useId()
  const [slides, setSlides] = useState<HTMLElement[]>([])
  const [rail, setRail] = useState<Element | null>(null)
  const [dock, setDock] = useState<Element | null>(null)
  const [index, setIndex] = useState(0)
  const [presenting, setPresenting] = useState(false)
  const [more, setMore] = useState(false)
  usePresentation(stage, presenting, finish)
  const anchoredAt = useRef<number | undefined>(undefined)
  const returning = useRef(false)
  const current = slides[index]
  const many = slides.length > 1
  const position = index + 1 + " / " + slides.length

  useLayoutEffect(() => {
    const root = view.current
    if (!root) return
    setSlides(Array.from(root.querySelectorAll<HTMLElement>("[data-slides] > .slide")))
    setIndex(0)
    anchoredAt.current = undefined
  }, [html])

  // The shell places the rail beside the reading column and Present in
  // the focus dock. Standalone readers keep both controls in the strip.
  useLayoutEffect(() => {
    const root = stage.current
    const artRoot = root?.closest(".art") ?? null
    const update = () => {
      const art = !focus && many && artRoot && !artRoot.classList.contains("art--panel") ? artRoot : null
      setRail(art)
      setDock(focus ? (root?.closest(".focus")?.querySelector(".focus__dock") ?? null) : null)
      if (art && !art.classList.contains("art--toc")) art.classList.add("art--toc")
    }
    update()
    if (!artRoot) return
    const observer = new MutationObserver(update)
    observer.observe(artRoot, { attributes: true, attributeFilter: ["class"] })
    return () => {
      observer.disconnect()
      artRoot.classList.remove("art--toc")
    }
  }, [focus, many])

  function read(i: number, target = slides[i]) {
    if (!target) return
    target.scrollIntoView({ block: "start" })
    // Short slides at the end may share a scroll offset.
    anchoredAt.current = window.scrollY
    setIndex(i)
  }

  function show(i: number) {
    const slide = slides[i]
    if (!slide) return
    setIndex(i)
    if (view.current) view.current.scrollTop = 0
    const hash = "#" + slide.id
    if (location.hash !== hash) history.replaceState(history.state, "", hash)
  }

  function jump(i: number) {
    const slide = slides[i]
    if (!slide) return
    picker.current?.hidePopover?.()
    if (presenting) {
      show(i)
      stage.current?.focus({ preventScroll: true })
    } else {
      location.hash = slide.id
      read(i)
    }
  }

  const followHash = useEffectEvent(() => {
    const target = document.getElementById(location.hash.slice(1))
    if (!target) return
    const i = slides.findIndex((slide) => slide.contains(target))
    if (i < 0) return
    if (presenting) show(i)
    else read(i, target)
  })
  useLayoutEffect(() => {
    if (!slides.length) return
    followHash()
    window.addEventListener("hashchange", followHash)
    return () => window.removeEventListener("hashchange", followHash)
  }, [slides])

  function start() {
    const i = anchoredAt.current === window.scrollY ? index : readingIndex(slides, tools.current)
    setPresenting(true)
    show(i)
  }
  function finish() {
    picker.current?.hidePopover?.()
    returning.current = true
    setPresenting(false)
  }
  function exit() {
    // Scrolling the page while still fullscreen loses the return position.
    if (document.fullscreenElement === stage.current) void document.exitFullscreen().catch(finish)
    else finish()
  }

  useLayoutEffect(() => {
    if (!current) return
    if (presenting) {
      current.classList.add("is-current")
      if (
        document.activeElement === document.body ||
        document.activeElement?.matches(":disabled")
      ) {
        stage.current?.focus({ preventScroll: true })
      }
      return () => current.classList.remove("is-current")
    }
    if (returning.current) {
      returning.current = false
      present.current?.focus({ preventScroll: true })
      current.scrollIntoView({ block: "start" })
      anchoredAt.current = window.scrollY
    }
  }, [current, presenting])

  const onKey = useEffectEvent((event: KeyboardEvent) => {
    if (view.current) navigate(event, view.current, index, slides.length - 1, more, show, exit)
  })
  const onSwipe = useEffectEvent((step: number) => show(index + step))
  useLayoutEffect(() => {
    const el = view.current
    if (!el || !slides.length) return
    const controller = new AbortController()
    const { signal } = controller
    const sync = () => {
      if (presenting) setMore(el.scrollTop + el.clientHeight < el.scrollHeight - 1)
      else if (anchoredAt.current !== window.scrollY) {
        anchoredAt.current = undefined
        setIndex(readingIndex(slides, tools.current))
      }
    }
    if (presenting) {
      document.addEventListener("keydown", onKey, { signal })
      swipe(el, onSwipe, signal)
    }
    const scroller = presenting ? el : window
    scroller.addEventListener("scroll", sync, { passive: true, signal })
    window.addEventListener("resize", sync, { signal })
    const observer = window.ResizeObserver && new ResizeObserver(sync)
    observer?.observe(el)
    if (el.firstElementChild) observer?.observe(el.firstElementChild)
    sync()
    return () => {
      observer?.disconnect()
      controller.abort()
    }
  }, [slides, presenting])

  useLayoutEffect(() => {
    const el = view.current
    if (presenting && el) setMore(el.scrollTop + el.clientHeight < el.scrollHeight - 1)
  }, [presenting, current])

  // Local desktop deep links open the artifact and do not support fragments.
  const shareable = /^https?:\/\//.test(copyUrl)
  const outline = { slides, jump, index }
  const list = (
    <Button variant="quiet" popoverTarget={pickerId}>
      <Icon name="list" small />
      Slides
    </Button>
  )
  const button = (
    <Button
      ref={present}
      variant={dock ? "plain" : "default"}
      className="slides-present"
      onClick={start}
    >
      <Icon name="monitor" small />
      Present
    </Button>
  )
  return (
    <>
      <div
        ref={stage}
        className={presenting ? "slide-stage is-presenting" : "slide-stage"}
        tabIndex={-1}
        role="region"
        aria-label={title}
      >
        <div ref={tools} className="slide-tools">
          {many && list}
          {current && <span className="slide-position">{position}</span>}
          {shareable && current && <CopySlide key={current.id} url={copyUrl + "#" + current.id} />}
          {current && (dock ? createPortal(button, dock) : button)}
        </div>
        <Deck view={view} html={html} />
        {presenting && current && (
          <div className="slides-bar" role="group" aria-label="Presentation controls">
            <progress aria-label="Presentation progress" value={index + 1} max={slides.length} />
            <span className="slide-more" hidden={!more}>
              Scroll for more <Icon name="arrow-down" small />
            </span>
            {many && list}
            {many && (
              <div className="slide-nav">
                <Button
                  variant="icon"
                  aria-label="Previous slide"
                  disabled={index === 0}
                  onClick={() => show(index - 1)}
                >
                  <Icon name="arrow-left" />
                </Button>
                <Button
                  variant="quiet"
                  className="slide-count"
                  title="Go to slide"
                  popoverTarget={pickerId}
                  aria-label={"Go to slide, " + (index + 1) + " of " + slides.length}
                >
                  {position}
                </Button>
                <Button
                  variant="icon"
                  aria-label="Next slide"
                  disabled={index === slides.length - 1}
                  onClick={() => show(index + 1)}
                >
                  <Icon name="arrow-right" />
                </Button>
              </div>
            )}
            <Button
              variant="quiet"
              data-exit-slides=""
              aria-label="Exit presentation"
              onClick={exit}
            >
              <Icon name="x" small />
              Exit
            </Button>
            <span role="status" className="visually-hidden" aria-atomic="true">
              {[current.getAttribute("aria-label"), current.dataset.slideTitle]
                .filter(Boolean)
                .join(": ")}
            </span>
          </div>
        )}
        {many && <Picker picker={picker} id={pickerId} {...outline} />}
      </div>
      {rail &&
        createPortal(
          <aside className="toc art__toc" aria-label="Slide outline">
            <h2 className="toc__title">Slides</h2>
            <Outline {...outline} />
          </aside>,
          rail,
        )}
    </>
  )
}

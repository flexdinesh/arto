import { useLayoutEffect, useRef, type RefObject } from "react"
import { Button } from "@/components/ui/button"
import { Icon } from "@/components/icons"

type OutlineProps = {
  slides: HTMLElement[]
  index: number
  jump: (index: number) => void
}

// Scroll only the outline, never its containing page.
function reveal(link: Element) {
  const list = link.closest("ol")
  if (!list) return
  const box = list.getBoundingClientRect()
  const row = link.getBoundingClientRect()
  if (row.top < box.top) list.scrollTop += row.top - box.top
  else if (row.bottom > box.bottom) list.scrollTop += row.bottom - box.bottom
}

export function Outline({ slides, index, jump }: OutlineProps) {
  const current = useRef<HTMLAnchorElement>(null)
  useLayoutEffect(() => {
    if (current.current) reveal(current.current)
  }, [index])
  return (
    <ol className="toc__list slide-list">
      {slides.map((slide, i) => (
        <li key={slide.id} className="toc__item">
          <a
            href={"#" + slide.id}
            ref={i === index ? current : undefined}
            aria-current={i === index ? "location" : undefined}
            onClick={(event) => {
              if (event.metaKey || event.ctrlKey || event.altKey || event.shiftKey) return
              event.preventDefault()
              jump(i)
            }}
          >
            <span>{String(i + 1).padStart(2, "0")}</span>
            {slide.dataset.slideTitle || "Slide " + (i + 1)}
          </a>
        </li>
      ))}
    </ol>
  )
}

export function Picker({
  picker,
  id,
  ...outline
}: OutlineProps & {
  picker: RefObject<HTMLElement | null>
  id: string
}) {
  const number = useRef<HTMLInputElement>(null)
  return (
    <nav
      className="slide-picker"
      popover="auto"
      id={id}
      ref={picker}
      aria-label="Go to slide"
      onToggle={(event) => {
        const input = number.current
        if (event.newState !== "open" || !input) return
        input.value = String(outline.index + 1)
        const current = event.currentTarget.querySelector<HTMLAnchorElement>("[aria-current]")
        if (current) reveal(current)
        if (
          ("source" in event.nativeEvent &&
            event.nativeEvent.source instanceof Element &&
            event.nativeEvent.source.matches(".slide-count")) ||
          document.activeElement?.matches(".slide-count")
        ) {
          input.focus()
          input.select()
        } else current?.focus({ preventScroll: true })
      }}
    >
      <div className="slide-picker__head">
        <strong>Slides</strong>
        <Button
          variant="icon"
          aria-label="Close outline"
          popoverTarget={id}
          popoverTargetAction="hide"
        >
          <Icon name="x" />
        </Button>
      </div>
      <form
        onSubmit={(event) => {
          event.preventDefault()
          if (number.current) outline.jump(number.current.valueAsNumber - 1)
        }}
      >
        <label htmlFor={id + "-number"}>Go to slide</label>
        <input
          ref={number}
          className="input"
          id={id + "-number"}
          type="number"
          inputMode="numeric"
          min={1}
          max={outline.slides.length}
          required
        />
        <Button type="submit">Go</Button>
      </form>
      <Outline {...outline} />
    </nav>
  )
}

// Match the reader's horizontal edge cues without registering a permanent observer.
export function edges(view: Element) {
  const wide = view.scrollWidth - view.clientWidth > 1
  view.classList.toggle("is-overflowing", wide)
  view.classList.toggle(
    "is-at-end",
    wide && view.scrollLeft + view.clientWidth >= view.scrollWidth - 1,
  )
}

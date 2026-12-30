// Marks horizontal scrollers that hide content so CSS can fade the clipped
// edge: .is-overflowing while content is wider than the box, .is-at-end once
// scrolled to the right edge. Purely a cue; scrolling works without it.

const observer = "ResizeObserver" in window ? new ResizeObserver((entries) => {
  for (const entry of entries) update(entry.target);
}) : null;

function update(el) {
  const overflowing = el.scrollWidth - el.clientWidth > 1;
  el.classList.toggle("is-overflowing", overflowing);
  el.classList.toggle("is-at-end", overflowing && el.scrollLeft + el.clientWidth >= el.scrollWidth - 1);
}

export function watchOverflow(el) {
  if (el.dataset.overflowWatched) {
    update(el);
    return;
  }
  el.dataset.overflowWatched = "true";
  el.addEventListener("scroll", () => update(el), { passive: true });
  observer?.observe(el);
  update(el);
}

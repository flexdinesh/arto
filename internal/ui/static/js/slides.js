// The reader, outline and presenter share the same sections. In particular,
// never clone or reparent a live component when changing modes.
export function enhanceSlides() {
  const stage = document.querySelector(".slide-stage");
  const button = document.querySelector("[data-slides-present]");
  if (!stage || !button) return;
  const deck = stage.querySelector("[data-slides]");
  const slides = [...stage.querySelectorAll("[data-slides] > .slide")];
  if (!slides.length) return;

  const tools = stage.querySelector(".slide-tools");
  const position = tools.querySelector(".slide-position");
  const copy = tools.querySelector("[data-copy-text]");
  const base = copy?.dataset.copyText;
  const picker = stage.querySelector(".slide-picker");
  const form = picker.querySelector("form");
  const number = form.querySelector("input");
  const lists = [...document.querySelectorAll(".slide-list")];
  const bar = stage.querySelector(".slides-bar");
  const count = bar.querySelector(".slide-count");
  const prev = bar.querySelector("[data-prev-slide]");
  const next = bar.querySelector("[data-next-slide]");
  const progress = bar.querySelector("progress");
  const status = bar.querySelector("[role=status]");
  const more = bar.querySelector(".slide-more");
  const viewport = deck.parentElement;
  let index = -1;
  let presenting = false;
  let anchoredAt;

  // Keep the highlighted row visible without scrolling the document.
  function reveal(link) {
    const list = link.closest("ol");
    const box = list.getBoundingClientRect();
    const row = link.getBoundingClientRect();
    if (row.top < box.top) list.scrollTop += row.top - box.top;
    else if (row.bottom > box.bottom) list.scrollTop += row.bottom - box.bottom;
  }

  function select(i) {
    if (i === index) return;
    index = i;
    position.textContent = `${i + 1} / ${slides.length}`;
    if (copy) copy.dataset.copyText = `${base}#${slides[i].id}`;
    for (const list of lists) {
      list.querySelector("[aria-current]")?.removeAttribute("aria-current");
      const link = list.children[i]?.querySelector("a");
      if (!link) continue;
      link.setAttribute("aria-current", "location");
      if (list.clientHeight) reveal(link);
    }
  }

  function syncReader() {
    if (presenting || window.scrollY === anchoredAt) return;
    anchoredAt = undefined;
    const top = Math.max(0, tools.getBoundingClientRect().bottom);
    const line = top + Math.min(160, (window.innerHeight - top) / 3);
    const last = slides.length - 1;
    // A short last slide can never reach the reading line.
    if (window.scrollY > 0 && slides[last].getBoundingClientRect().bottom <= window.innerHeight &&
        document.documentElement.scrollHeight <= window.innerHeight + window.scrollY + 1) {
      select(last);
      return;
    }
    select(Math.max(0, slides.findLastIndex(slide => slide.getBoundingClientRect().top <= line)));
  }

  // At the end of a short deck several destinations can land at the same
  // scroll offset. Honour the chosen one until the reader scrolls again.
  function read(i) {
    slides[i].scrollIntoView({ block: "start" });
    anchoredAt = window.scrollY;
    select(i);
  }

  function overflow() {
    more.hidden = viewport.scrollTop + viewport.clientHeight >= viewport.scrollHeight - 1;
  }
  window.addEventListener("scroll", syncReader, { passive: true });
  viewport.addEventListener("scroll", overflow, { passive: true });
  const resize = new ResizeObserver(() => presenting ? overflow() : syncReader());
  resize.observe(deck);
  resize.observe(viewport);
  window.addEventListener("resize", syncReader);

  function show(i) {
    if (i < 0 || i >= slides.length) return;
    slides[index].classList.remove("is-current");
    select(i);
    const slide = slides[i];
    slide.classList.add("is-current");
    more.hidden = true;
    viewport.scrollTop = 0;
    progress.value = i + 1;
    count.textContent = position.textContent;
    count.setAttribute("aria-label", `Go to slide, ${i + 1} of ${slides.length}`);
    status.textContent = [slide.getAttribute("aria-label"), slide.dataset.slideTitle].filter(Boolean).join(": ");
    prev.disabled = i === 0;
    next.disabled = i === slides.length - 1;
    if (document.activeElement === document.body || document.activeElement.matches(":disabled")) {
      stage.focus({ preventScroll: true });
    }
    const hash = `#${slide.id}`;
    if (location.hash !== hash) history.replaceState(history.state, "", hash);
    overflow();
  }

  // Fixed positioning is also the fullscreen fallback. Keep the rest of
  // the page out of the tab order in both cases.
  const background = [];
  button.addEventListener("click", async () => {
    syncReader();
    presenting = true;
    for (let node = stage; node !== document.body; node = node.parentElement) {
      for (const sibling of node.parentElement.children) {
        if (sibling === node || sibling.inert || sibling.matches("dialog, script")) continue;
        sibling.inert = true;
        background.push(sibling);
      }
    }
    document.documentElement.classList.add("slides-open");
    stage.classList.add("is-presenting");
    stage.focus({ preventScroll: true });
    show(index);
    if (document.fullscreenEnabled && stage.requestFullscreen) {
      try {
        await stage.requestFullscreen();
        if (!presenting && document.fullscreenElement === stage) await document.exitFullscreen();
      } catch { /* The fixed stage already fills the viewport. */ }
    }
  });

  function exit() {
    if (!presenting) return;
    if (document.fullscreenElement === stage) {
      // Wait for fullscreenchange. While fullscreen the browser still
      // fixes the stage in place, so scrolling the page would be lost.
      document.exitFullscreen().catch(() => {});
      return;
    }
    presenting = false;
    picker.hidePopover?.();
    slides[index].classList.remove("is-current");
    stage.classList.remove("is-presenting");
    document.documentElement.classList.remove("slides-open");
    for (const sibling of background) sibling.inert = false;
    background.length = 0;
    button.focus({ preventScroll: true });
    read(index);
  }
  document.addEventListener("fullscreenchange", () => {
    if (document.fullscreenElement !== stage) exit();
  });
  prev.addEventListener("click", () => show(index - 1));
  next.addEventListener("click", () => show(index + 1));
  bar.querySelector("[data-exit-slides]").addEventListener("click", exit);

  picker.addEventListener("toggle", event => {
    if (event.newState !== "open") return;
    number.value = index + 1;
    const current = picker.querySelector("[aria-current]");
    if (current) reveal(current);
    if (event.source === count || document.activeElement === count) {
      number.focus();
      number.select();
    } else current?.focus({ preventScroll: true });
  });
  function jump(i) {
    if (!slides[i]) return;
    picker.hidePopover?.();
    if (presenting) {
      show(i);
      stage.focus({ preventScroll: true });
    } else {
      location.hash = slides[i].id;
      read(i);
    }
  }
  form.addEventListener("submit", event => {
    event.preventDefault();
    jump(number.valueAsNumber - 1);
  });
  for (const list of lists) list.addEventListener("click", event => {
    const link = event.target.closest("a");
    if (!link || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    jump(slides.indexOf(document.getElementById(link.hash.slice(1))));
  });
  window.addEventListener("hashchange", () => {
    const target = document.getElementById(location.hash.slice(1));
    if (presenting && target) show(slides.findIndex(slide => slide.contains(target)));
    else if (slides.includes(target)) read(slides.indexOf(target));
  });
  const initial = document.getElementById(location.hash.slice(1));
  if (slides.includes(initial)) read(slides.indexOf(initial));

  document.addEventListener("keydown", event => {
    if (!presenting || event.defaultPrevented || event.isComposing || event.altKey || event.ctrlKey ||
        event.metaKey || picker.matches(":popover-open") || document.querySelector("dialog[open]")) return;
    if (event.key === "Escape") exit();
    else if (event.target.closest("input, select, textarea, [contenteditable], summary, [role=button], a[href], pre, table, .ondine-diagram, .post-chart, .post-component")) return;
    else if (event.key === " " && event.target.closest("button")) return;
    else if (["ArrowRight", "PageDown", " "].includes(event.key)) show(index + 1);
    else if (["ArrowLeft", "PageUp"].includes(event.key)) show(index - 1);
    else if (event.key === "ArrowDown" && more.hidden) show(index + 1);
    else if (event.key === "ArrowUp" && viewport.scrollTop === 0) show(index - 1);
    else if (event.key === "ArrowUp" || event.key === "ArrowDown") viewport.scrollBy(0, event.key === "ArrowUp" ? -64 : 64);
    else if (event.key === "Home") show(0);
    else if (event.key === "End") show(slides.length - 1);
    else return;
    event.preventDefault();
  });

  // Never take over horizontal scrolling, selection, pinch or embedded controls.
  let start;
  viewport.addEventListener("touchstart", event => {
    start = null;
    if (!presenting || event.touches.length !== 1 || event.target.closest("a, button, input, summary, [contenteditable], .post-component")) return;
    for (let node = event.target; node !== viewport; node = node.parentElement) {
      if (node.scrollWidth > node.clientWidth && node.clientWidth) return;
    }
    start = event.touches[0];
  }, { passive: true });
  viewport.addEventListener("touchend", event => {
    if (!presenting || !start || event.touches.length || !window.getSelection()?.isCollapsed) return;
    const end = event.changedTouches[0];
    const dx = end.clientX - start.clientX;
    const dy = end.clientY - start.clientY;
    if (Math.abs(dx) > Math.max(50, 2 * Math.abs(dy))) show(index + (dx < 0 ? 1 : -1));
    start = null;
  }, { passive: true });
  form.hidden = false;
  button.hidden = false;
  position.hidden = false;
  syncReader();
}

// arto pull to reload, for the installed app (display-mode standalone) on
// touch screens, where the browser offers no pull-to-refresh of its own.
// Browser tabs keep their native gesture; nothing runs there.
//
// Pulling down from the top of the page slides it down over a strip that
// reads "Pull to reload", with a lime line that fills as you pull. At the
// threshold the strip reads "Release to reload"; letting go there reloads
// the page, letting go earlier springs it back.
//
// Loaded from ui-head on every app page, the offline page included (a pull
// there tries again). Skipped on full-page artifacts, in focus, while slides
// present, while a dialog or menu is open and while a field has focus.

const root = document.documentElement;

const standalone =
  window.matchMedia("(display-mode: standalone)").matches ||
  ("standalone" in navigator && navigator.standalone === true);
const coarse = window.matchMedia("(pointer: coarse)").matches;

const SLOP = 10; // px before a touch is a pull: less is still a tap
const RESISTANCE = 0.5; // the page moves half as far as the finger
const OVERPULL = 1.5; // how far past the threshold the page may go
const SETTLE_FALLBACK_MS = 400; // if transitionend never fires

const LABELS = { pull: "Pull to reload", armed: "Release to reload", reloading: "Reloading" };

if (standalone && coarse) setup();

function typing(element) {
  return (
    element instanceof HTMLElement &&
    (element.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(element.tagName))
  );
}

function blocked(target) {
  const body = document.body;
  if (body.hasAttribute("data-artifact-page") || body.hasAttribute("data-focus")) return true;
  if (root.classList.contains("slides-open")) return true;
  if (document.querySelector("dialog[open], details[data-menu][open], :popover-open")) return true;
  if (typing(document.activeElement)) return true;
  if (window.scrollY > 0) return true;
  // A touch inside a scrolled-down panel scrolls that panel back first.
  for (let el = target instanceof Element ? target : null; el && el !== body; el = el.parentElement) {
    if (el.scrollTop > 0 && el.scrollHeight > el.clientHeight) return true;
  }
  return false;
}

function build() {
  const strip = document.createElement("div");
  strip.className = "pull-reload";
  strip.setAttribute("aria-hidden", "true");
  const inner = document.createElement("div");
  inner.className = "pull-reload__inner";
  const label = document.createElement("span");
  label.className = "pull-reload__label";
  const mark = document.createElement("span");
  mark.className = "pull-reload__mark";
  mark.textContent = "//";
  const text = document.createElement("span");
  text.textContent = LABELS.pull;
  label.append(mark, text);
  const line = document.createElement("span");
  line.className = "pull-reload__line";
  inner.append(label, line);
  strip.append(inner);
  document.body.append(strip);
  return { strip, inner, text };
}

function setup() {
  const { strip, inner, text } = build();

  let tracking = false;
  let pulling = false;
  let reloading = false;
  let startX = 0;
  let startY = 0;
  let distance = 0;
  let threshold = 0;
  let settleTimer = 0;

  const setState = (state) => {
    if (strip.dataset.state === state) return;
    strip.dataset.state = state;
    text.textContent = LABELS[state];
  };

  const render = (y) => {
    distance = y;
    root.style.setProperty("--pull-y", `${y}px`);
    root.style.setProperty("--pull-progress", String(threshold ? Math.min(1, y / threshold) : 0));
    if (!reloading) setState(y >= threshold ? "armed" : "pull");
  };

  const settled = () => {
    window.clearTimeout(settleTimer);
    root.classList.remove("is-pulling", "is-pull-settling");
    root.style.removeProperty("--pull-y");
    root.style.removeProperty("--pull-progress");
  };

  const finish = (release) => {
    tracking = false;
    if (!pulling) return;
    pulling = false;
    root.classList.add("is-pull-settling");
    if (release && distance >= threshold) {
      reloading = true;
      setState("reloading");
      render(threshold);
      window.location.reload();
      return;
    }
    render(0);
    settleTimer = window.setTimeout(settled, SETTLE_FALLBACK_MS);
  };

  // The strip's own height transition ends the spring back (the label's
  // colour transition bubbles here too and is ignored).
  strip.addEventListener("transitionend", (event) => {
    if (event.target === strip && event.propertyName === "height" && !pulling && !reloading) settled();
  });

  document.addEventListener(
    "touchstart",
    (event) => {
      tracking = false;
      if (reloading || pulling || event.touches.length !== 1 || blocked(event.target)) return;
      tracking = true;
      startX = event.touches[0].clientX;
      startY = event.touches[0].clientY;
    },
    { passive: true },
  );

  document.addEventListener(
    "touchmove",
    (event) => {
      if (!tracking) return;
      if (event.touches.length !== 1) {
        finish(false);
        return;
      }
      const dx = event.touches[0].clientX - startX;
      let dy = event.touches[0].clientY - startY;
      if (!pulling) {
        if (Math.hypot(dx, dy) < SLOP) return;
        // Only a downward-led drag pulls; anything else scrolls as usual.
        if (dy <= 0 || Math.abs(dx) >= dy || window.scrollY > 0) {
          tracking = false;
          return;
        }
        pulling = true;
        startY += dy; // no jump as it starts to move
        dy = 0;
        settled();
        root.classList.add("is-pulling");
        threshold = inner.offsetHeight; // --pull-reveal, measured once shown
      }
      if (event.cancelable) event.preventDefault();
      render(Math.min(threshold * OVERPULL, Math.max(0, dy) * RESISTANCE));
    },
    { passive: false },
  );

  document.addEventListener("touchend", () => finish(true));
  document.addEventListener("touchcancel", () => finish(false));
  // Back from the page cache after a reload elsewhere: start clean.
  window.addEventListener("pageshow", () => {
    reloading = false;
    tracking = false;
    pulling = false;
    settled();
  });
}

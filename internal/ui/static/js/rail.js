// The sidebar's width from 64rem, shared by the Go and React shells. Its edge
// (data-rail-resize, a focusable separator beside the rail it names in
// aria-controls) drags the width; the arrow keys step it, Home and End take
// the limits and a double click returns the default. The width is remembered
// per browser and theme.js applies it before first paint.
//
// Dragged past the minimum by --rail-snap the sidebar hides, as the menu
// button hides it, and keeps the width it had for when it opens again.
// Escape during a drag puts everything back. A change of hidden state
// dispatches "arto:rail" on document so the menu buttons can follow.

const WIDTH_KEY = "arto-rail-width";
const RAIL_KEY = "arto-rail";
const STEP = 16;
const root = document.documentElement;

/** A length token in px; the drag range tokens are rem.
 * @param {CSSStyleDeclaration} style @param {string} name */
function length(style, name) {
  const value = style.getPropertyValue(name).trim();
  const number = Number.parseFloat(value);
  return value.endsWith("rem") ? number * Number.parseFloat(style.fontSize) : number;
}

function range() {
  const style = getComputedStyle(root);
  return { min: length(style, "--rail-w-min"), max: length(style, "--rail-w-max"), snap: length(style, "--rail-snap") };
}

/** @param {Element} handle */
function railOf(handle) {
  return document.getElementById(handle.getAttribute("aria-controls") || "nav");
}

/** @param {number} width */
function apply(width) {
  root.style.setProperty("--rail-w-user", `${Math.round(width)}px`);
}

/** Put back a width as it was: the stored value, or none.
 * @param {string} value */
function restore(value) {
  if (value) root.style.setProperty("--rail-w-user", value);
  else root.style.removeProperty("--rail-w-user");
}

/** @param {number} width */
function save(width) {
  try {
    window.localStorage.setItem(WIDTH_KEY, String(Math.round(width)));
  } catch {
    // Storage blocked: the width lasts for this page only.
  }
}

/** @param {boolean} hidden */
function hide(hidden) {
  if (root.hasAttribute("data-rail-collapsed") === hidden) return;
  root.toggleAttribute("data-rail-collapsed", hidden);
  document.dispatchEvent(new CustomEvent("arto:rail", { detail: { collapsed: hidden } }));
}

/** @param {Element} handle */
function describe(handle) {
  const rail = railOf(handle);
  if (!rail) return;
  const { min, max } = range();
  handle.setAttribute("aria-valuemin", String(Math.round(min)));
  handle.setAttribute("aria-valuemax", String(Math.round(max)));
  handle.setAttribute("aria-valuenow", String(Math.round(rail.getBoundingClientRect().width)));
}

/** @param {EventTarget | null} target */
function handleOf(target) {
  return target instanceof Element ? target.closest("[data-rail-resize]") : null;
}

/** @param {Element} handle */
function reset(handle) {
  root.style.removeProperty("--rail-w-user");
  try {
    window.localStorage.removeItem(WIDTH_KEY);
  } catch {
    // Storage blocked: the default lasts for this page only.
  }
  describe(handle);
}

// A second press soon after the first is a double click. Counted here: the
// drag takes the page's pointer events, so no dblclick reaches the edge.
const DOUBLE_MS = 500;
let lastPress = Number.NEGATIVE_INFINITY;

document.addEventListener("pointerdown", (event) => {
  const handle = handleOf(event.target);
  const rail = handle && railOf(handle);
  if (!handle || !rail || event.button !== 0 || !event.isPrimary) return;
  event.preventDefault();
  if (event.timeStamp - lastPress < DOUBLE_MS) {
    lastPress = Number.NEGATIVE_INFINITY;
    reset(handle);
    return;
  }
  lastPress = event.timeStamp;
  const box = rail.getBoundingClientRect();
  const before = root.style.getPropertyValue("--rail-w-user");
  const { min, max, snap } = range();
  let x = event.clientX;
  let width = box.width;
  let hidden = false;
  let frame = 0;
  root.setAttribute("data-rail-resizing", "");

  function update() {
    frame = 0;
    const wanted = x - box.left;
    hidden = wanted < min - snap;
    hide(hidden);
    if (hidden) return;
    width = Math.min(max, Math.max(min, wanted));
    apply(width);
  }
  /** @param {PointerEvent} move */
  function onMove(move) {
    if (move.pointerId !== event.pointerId) return;
    x = move.clientX;
    if (!frame) frame = requestAnimationFrame(update);
  }
  /** @param {boolean} keep */
  function finish(keep) {
    window.removeEventListener("pointermove", onMove);
    window.removeEventListener("pointerup", onUp);
    window.removeEventListener("pointercancel", onCancel);
    window.removeEventListener("keydown", onKey, true);
    if (frame) {
      cancelAnimationFrame(frame);
      update();
    }
    root.removeAttribute("data-rail-resizing");
    // A press that dragged does not start a double click.
    if (x !== event.clientX) lastPress = Number.NEGATIVE_INFINITY;
    if (!keep) {
      restore(before);
      hide(false);
    } else if (hidden) {
      // Hidden by the drag: as the menu button would, with the width it had.
      restore(before);
      try {
        window.localStorage.setItem(RAIL_KEY, "collapsed");
      } catch {
        // Storage blocked: hidden for this page only.
      }
    } else if (Math.round(width) !== Math.round(box.width)) {
      save(width);
    }
    describe(handle);
  }
  /** @param {PointerEvent} up */
  function onUp(up) {
    if (up.pointerId === event.pointerId) finish(true);
  }
  /** @param {PointerEvent} cancel */
  function onCancel(cancel) {
    if (cancel.pointerId === event.pointerId) finish(false);
  }
  /** @param {KeyboardEvent} key */
  function onKey(key) {
    if (key.key !== "Escape") return;
    key.preventDefault();
    key.stopPropagation();
    finish(false);
  }
  window.addEventListener("pointermove", onMove);
  window.addEventListener("pointerup", onUp);
  window.addEventListener("pointercancel", onCancel);
  window.addEventListener("keydown", onKey, true);
});

document.addEventListener("keydown", (event) => {
  const handle = handleOf(event.target);
  const rail = handle && railOf(handle);
  if (!handle || !rail || event.altKey || event.ctrlKey || event.metaKey) return;
  const { min, max } = range();
  const now = rail.getBoundingClientRect().width;
  const widths = { ArrowLeft: now - STEP, ArrowRight: now + STEP, Home: min, End: max };
  if (!(event.key in widths)) return;
  event.preventDefault();
  const width = Math.min(max, Math.max(min, widths[/** @type {keyof widths} */ (event.key)]));
  apply(width);
  save(width);
  describe(handle);
});

document.addEventListener("focusin", (event) => {
  const handle = handleOf(event.target);
  if (handle) describe(handle);
});

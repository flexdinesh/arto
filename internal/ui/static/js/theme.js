// arto theme. Classic (blocking) script in <head> so a saved light/dark
// choice applies before first paint. Without JS the OS preference applies and
// the switch stays hidden.
//
// Markup: <div class="theme-switch" role="group" aria-label="Theme" data-theme-switch hidden>
//           <button type="button" data-theme-set="system|light|dark" aria-pressed="false">…</button>
//         </div>
// Sets <html data-theme="light|dark"> (absent = system) and data-scheme with
// the effective scheme, and dispatches "arto:theme" on document on change.
(() => {
  const KEY = "arto-theme";
  const COLORS = { light: "#ffffff", dark: "#202226" };
  const root = document.documentElement;
  const darkQuery = window.matchMedia("(prefers-color-scheme: dark)");
  const reduceMotion = window.matchMedia("(prefers-reduced-motion: reduce)");

  // A hidden sidebar stays hidden from the first paint, and a
  // dragged width (rail.js) is its width from the first paint; the stylesheet
  // keeps it inside the drag range.
  try {
    if (window.localStorage.getItem("arto-rail") === "collapsed") root.setAttribute("data-rail-collapsed", "");
    const width = Number(window.localStorage.getItem("arto-rail-width"));
    if (Number.isFinite(width) && width > 0) root.style.setProperty("--rail-w-user", `${Math.round(width)}px`);
  } catch {
    // Storage blocked: the sidebar starts shown at its default width.
  }

  function saved() {
    try {
      const value = window.localStorage.getItem(KEY);
      return value === "light" || value === "dark" ? value : "system";
    } catch {
      return "system";
    }
  }

  function store(pref) {
    try {
      if (pref === "system") window.localStorage.removeItem(KEY);
      else window.localStorage.setItem(KEY, pref);
    } catch {
      // Private mode or blocked storage: the choice lasts for this page only.
    }
  }

  function scheme(pref) {
    if (pref === "system") return darkQuery.matches ? "dark" : "light";
    return pref;
  }

  function apply(pref) {
    if (pref === "system") delete root.dataset.theme;
    else root.dataset.theme = pref;
    root.dataset.scheme = scheme(pref);
    for (const meta of document.querySelectorAll('meta[name="theme-color"]')) {
      const forMedia = meta.media.includes("dark") ? "dark" : "light";
      meta.content = COLORS[pref === "system" ? forMedia : pref];
    }
  }

  function sync(pref) {
    for (const button of document.querySelectorAll("[data-theme-set]")) {
      button.setAttribute("aria-pressed", String(button.dataset.themeSet === pref));
    }
  }

  function notify() {
    document.dispatchEvent(new CustomEvent("arto:theme", { detail: { scheme: root.dataset.scheme } }));
  }

  function choose(pref) {
    store(pref);
    const swap = () => {
      apply(pref);
      sync(pref);
    };
    // WebKitGTK can crash while capturing a custom-scheme document.
    if (location.protocol !== "mygo:" && document.startViewTransition && !reduceMotion.matches) document.startViewTransition(swap);
    else swap();
    notify();
  }

  apply(saved());

  darkQuery.addEventListener("change", () => {
    if (saved() !== "system") return;
    apply("system");
    notify();
  });
  window.addEventListener("storage", (event) => {
    if (event.key !== KEY) return;
    const pref = saved();
    apply(pref);
    sync(pref);
    notify();
  });
  document.addEventListener("click", (event) => {
    const button = event.target instanceof Element ? event.target.closest("[data-theme-set]") : null;
    if (button instanceof HTMLElement && button.dataset.themeSet) choose(button.dataset.themeSet);
  });
  document.addEventListener("DOMContentLoaded", () => {
    apply(saved());
    sync(saved());
    for (const group of document.querySelectorAll("[data-theme-switch]")) group.hidden = false;
  });
})();

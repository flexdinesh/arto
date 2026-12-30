// A page's viewer section shown over the page it was opened from, so closing
// returns to the same place: source over an artifact (source-viewer.js).
// Opening adds one history entry and
// stepping replaces it, so Back closes the viewer. The section comes from the
// page its link opens, which is also what a failure falls back to.

/** Whether a click follows its link in this tab. */
export const plainClick = (event) =>
  !event.defaultPrevented && event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey;

/**
 * @param {object} options
 * @param {string} options.name names the history entries
 * @param {string} options.section selects the viewer in its page
 * @param {string} options.label id of the viewer's title
 * @param {(viewer: Element, signal: AbortSignal) => void} options.bind enhances a viewer until signal aborts
 * @param {(viewer: Element, url: URL) => string} [options.shown] runs after each one opens; returns its announcement
 * @param {() => void} [options.closed] runs after closing, to place focus
 */
export function createViewer({ name, section, label, bind, shown, closed }) {
  /** @type {HTMLDialogElement | undefined} */
  let dialog;
  /** @type {AbortController | undefined} */
  let bound;
  /** @type {AbortController | undefined} */
  let pending;
  // Whether this document pushed the viewer's history entry.
  let pushed = false;
  let pageURL = location.href;
  let pageTitle = document.title;

  function rebind(viewer) {
    bound?.abort();
    bound = new AbortController();
    bind(viewer, bound.signal);
  }

  function ensureDialog() {
    if (dialog) return dialog;
    dialog = document.createElement("dialog");
    dialog.className = "viewer-dialog";
    dialog.tabIndex = -1;
    dialog.setAttribute("aria-labelledby", label);
    const slot = document.createElement("div");
    slot.className = "viewer-dialog__slot";
    const status = document.createElement("p");
    status.className = "visually-hidden";
    status.setAttribute("role", "status");
    dialog.append(slot, status);
    // Escape and the scrim leave through history, like the Close link.
    dialog.addEventListener("cancel", (event) => {
      if (event.target !== dialog) return;
      event.preventDefault();
      leave();
    });
    dialog.addEventListener("click", (event) => { if (event.target === dialog) leave(); });
    dialog.addEventListener("close", (event) => {
      if (event.target !== dialog) return;
      pending?.abort();
      bound?.abort();
      slot.replaceChildren();
      document.title = pageTitle;
      closed?.();
    });
    document.body.append(dialog);
    return dialog;
  }

  function leave() {
    if (pushed) {
      history.back();
      return;
    }
    history.replaceState(null, "", pageURL);
    dialog?.close();
  }

  /** @param {"push" | "replace" | "keep"} entry */
  async function show(url, entry) {
    pending?.abort();
    const controller = new AbortController();
    pending = controller;
    dialog?.setAttribute("aria-busy", "true");
    try {
      const response = await fetch(url, { signal: controller.signal, headers: { Accept: "text/html" }, credentials: "same-origin" });
      if (!response.ok) throw new Error(`${name}: ${response.status}`);
      const page = new DOMParser().parseFromString(await response.text(), "text/html");
      const viewer = page.querySelector(section);
      if (!viewer) throw new Error(`${name}: no viewer`);
      if (pending !== controller) return;
      const box = ensureDialog();
      if (!box.open) pageTitle = document.title;
      const focused = document.activeElement instanceof HTMLElement && box.contains(document.activeElement)
        ? document.activeElement.dataset.viewerStep : undefined;
      box.querySelector(".viewer-dialog__slot")?.replaceChildren(document.adoptNode(viewer));
      if (entry === "push") {
        pageURL = location.href;
        history.pushState({ viewer: name }, "", url);
        pushed = true;
      } else if (entry === "replace") history.replaceState({ viewer: name }, "", url);
      document.title = page.title;
      if (!box.open) box.showModal();
      rebind(viewer);
      const focus = focused && box.querySelector(`[data-viewer-step="${focused}"]`);
      (focus instanceof HTMLElement ? focus : box).focus({ preventScroll: true });
      box.scrollTop = 0;
      const said = shown?.(viewer, new URL(url, location.href));
      const status = box.querySelector(":scope > [role=status]");
      if (status && said) status.textContent = said;
    } catch (err) {
      if (err instanceof DOMException && err.name === "AbortError") return;
      location.assign(url);
    } finally {
      if (pending === controller) dialog?.removeAttribute("aria-busy");
    }
  }

  /** Follows this viewer's history entries from the page it opens over. */
  function follow() {
    window.addEventListener("popstate", (event) => {
      if (event.state?.viewer === name) {
        pushed = true;
        show(location.href, "keep");
        return;
      }
      pushed = false;
      pending?.abort();
      if (dialog?.open) dialog.close();
    });
  }

  /** Enhances the viewer on its own page, if this is one. */
  function ownPage(closeLink) {
    const viewer = document.querySelector(section);
    if (!viewer) return;
    rebind(viewer);
    // A reloaded viewer still follows the history entries of the page under it.
    const here = location.pathname + location.search;
    window.addEventListener("popstate", () => { if (location.pathname + location.search !== here) location.reload(); });
    document.addEventListener("keydown", (event) => {
      if (event.key !== "Escape" || event.defaultPrevented || document.querySelector("dialog[open], details[data-menu][open]")) return;
      const close = viewer.querySelector(closeLink);
      if (close instanceof HTMLAnchorElement) close.click();
    });
  }

  return { show, leave, follow, ownPage };
}

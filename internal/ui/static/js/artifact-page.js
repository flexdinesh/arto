import { bindFrame } from "./artifact-frame.js";

export function enhanceArtifactFrames(root = document) {
  for (const frame of root.querySelectorAll("iframe[data-artifact-frame]")) bindFrame(frame);
}

enhanceArtifactFrames();

const page = document.querySelector("[data-artifact-page]");
if (page) {
  const menu = page.querySelector("[data-artifact-menu]");
  const explanation = page.querySelector("[data-artifact-explanation]");
  const explainLink = page.querySelector("[data-artifact-explain]");
  const status = page.querySelector("[data-artifact-status]");
  const copy = page.querySelector("[data-artifact-copy]");
  const showExplanation = (show, focus = true) => {
    if (!(explanation instanceof HTMLElement)) return;
    explanation.hidden = !show;
    page.dataset.explanationOpen = String(show);
    if (menu instanceof HTMLDetailsElement) menu.open = false;
    if (focus && show) explanation.focus();
    else if (focus && menu instanceof HTMLDetailsElement) menu.querySelector("summary")?.focus();
  };
  showExplanation(location.hash === "#artifact-explanation", false);
  page.addEventListener("click", async (event) => {
    const target = event.target instanceof Element ? event.target : null;
    if (target?.closest("[data-artifact-explain]")) {
      event.preventDefault();
      showExplanation(true);
    } else if (target?.closest("[data-artifact-close-explanation]")) {
      event.preventDefault();
      showExplanation(false);
    } else if (target?.closest("[data-artifact-reload]")) {
      const old = page.querySelector("iframe[data-artifact-frame]");
      if (!(old instanceof HTMLIFrameElement)) return;
      event.preventDefault();
      const fresh = old.cloneNode();
      fresh.removeAttribute("data-ready");
      old.dispatchEvent(new Event("arto:artifact:dispose"));
      old.replaceWith(fresh);
      enhanceArtifactFrames(page);
      if (status) status.textContent = "Artifact reloaded.";
    } else if (copy instanceof HTMLElement && target?.closest("[data-artifact-copy]") === copy) {
      const url = copy.dataset.artifactCopy || new URL(location.pathname, location.origin).href;
      try {
        await navigator.clipboard.writeText(url);
        if (status) status.textContent = "Link copied.";
      } catch {
        showExplanation(true);
        if (status) status.textContent = "Select the link in the explanation to copy it.";
      }
    }
  });
  if (copy instanceof HTMLElement && navigator.clipboard?.writeText) copy.hidden = false;
  document.addEventListener("keydown", (event) => {
    if (event.key !== "Escape" || document.querySelector("dialog[open]")) return;
    if (explanation instanceof HTMLElement && !explanation.hidden) showExplanation(false);
    else if (menu instanceof HTMLDetailsElement && menu.open) {
      menu.open = false;
      menu.querySelector("summary")?.focus();
    } else if (page instanceof HTMLElement && page.dataset.focusExit) {
      location.assign(page.dataset.focusExit);
    }
  });
  // Native details and anchor navigation remain the no-JS fallback.
  if (explainLink) explainLink.setAttribute("aria-controls", "artifact-explanation");
}

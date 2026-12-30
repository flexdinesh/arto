// An artifact's source, over the artifact. It is its own page
// (?view=source); View source opens that page's viewer in a dialog, and
// modified clicks, failures and pages without JavaScript use the link.

import "./copy-file.js";
import "./menu.js";
import { showCopyFile } from "./copy-file.js";
import { createViewer, plainClick } from "./viewer.js";

/** @type {HTMLElement | undefined} */
let opener;

const viewer = createViewer({
  name: "source",
  section: "[data-source-viewer]",
  label: "source-title",
  bind(section, signal) {
    showCopyFile(section);
    // On its own page the section's script enhances JSON.
    if (section.matches("[data-json-reader]") && section.closest("dialog")) {
      import("./json-reader.js").then(({ enhanceJSONReader }) => {
        if (!signal.aborted) enhanceJSONReader(section, signal);
      });
    }
  },
  shown: (section) => `Source of ${section.querySelector("#source-title")?.textContent}`,
  closed: () => opener?.focus({ preventScroll: true }),
});

/** Opens a source page over this one, as a click on View source does. */
document.addEventListener("arto:source", (event) => {
  if (!(event instanceof CustomEvent) || !isArtifact()) return;
  event.preventDefault();
  opener = document.activeElement instanceof HTMLElement ? document.activeElement : undefined;
  viewer.show(event.detail, "push");
});

const isArtifact = () => Boolean(document.querySelector("[data-source-open]"));

document.addEventListener("click", (event) => {
  if (!plainClick(event) || !(event.target instanceof Element)) return;
  const link = event.target.closest("a[data-source-open], a[data-source-step], a[data-source-close]");
  if (!(link instanceof HTMLAnchorElement) || !isArtifact()) return;
  event.preventDefault();
  if (link.hasAttribute("data-source-close")) viewer.leave();
  else if (link.hasAttribute("data-source-step")) viewer.show(link.href, "replace");
  else {
    // A link in a closed menu cannot take focus back; its menu button can.
    const menu = link.closest("details");
    opener = undefined;
    if (menu?.open) {
      opener = menu.querySelector("summary") ?? undefined;
      menu.open = false;
    } else if (document.activeElement instanceof HTMLElement) opener = document.activeElement;
    viewer.show(link.href, "push");
  }
});

if (isArtifact()) viewer.follow();
else viewer.ownPage("a[data-source-close]");

// Copy file: <button data-copy-file="{download URL}" hidden> copies an
// artifact's whole original, read through the same access check as Download.

import { announce, copyText } from "./clipboard.js";

const ICON_CHECK =
  '<svg class="icon icon--sm" viewBox="0 0 24 24" aria-hidden="true"><path d="M20 6.5 9 17.5l-5-5"/></svg>';

/** What each button said before its result. @type {WeakMap<Element, {text: string, icon: Element | null, timer: number}>} */
const idle = new WeakMap();

/** Shows the buttons under root, which need JavaScript. */
export function showCopyFile(root) {
  for (const button of root.querySelectorAll("[data-copy-file][hidden]")) button.hidden = false;
}

async function readFile(url) {
  const response = await fetch(url, { redirect: "error" });
  if (!response.ok || !response.headers.get("Content-Disposition")?.startsWith("attachment")) {
    throw new Error("File unavailable");
  }
  return response.text();
}

function reset(button) {
  const was = idle.get(button);
  if (!was) return;
  window.clearTimeout(was.timer);
  idle.delete(button);
  button.querySelector("[data-copy-label]").textContent = was.text;
  if (was.icon) button.querySelector(".icon")?.replaceWith(was.icon);
}

function result(button, text, copied) {
  reset(button);
  const label = button.querySelector("[data-copy-label]");
  const icon = copied ? button.querySelector(".icon") : null;
  idle.set(button, { text: label.textContent, icon, timer: window.setTimeout(() => reset(button), 1800) });
  label.textContent = text;
  if (icon) icon.outerHTML = ICON_CHECK;
}

document.addEventListener("click", async (event) => {
  const button = event.target instanceof Element ? event.target.closest("[data-copy-file]") : null;
  if (!(button instanceof HTMLButtonElement) || button.hasAttribute("aria-busy")) return;
  button.setAttribute("aria-busy", "true");
  try {
    // Hand off the item during the gesture, before the network request
    // finishes, for browsers that expire clipboard activation on await.
    if (navigator.clipboard?.write && typeof ClipboardItem === "function") {
      const data = readFile(button.dataset.copyFile).then((text) => new Blob([text], { type: "text/plain" }));
      await navigator.clipboard.write([new ClipboardItem({ "text/plain": data })]);
    } else {
      await copyText(await readFile(button.dataset.copyFile), button);
    }
    result(button, "Copied", true);
    announce("File copied to clipboard", button);
  } catch {
    result(button, "Copy failed", false);
    announce("Copy failed. Use Download to save the file.", button);
  } finally {
    button.removeAttribute("aria-busy");
  }
});

showCopyFile(document);

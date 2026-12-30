// Copying text, and saying so.

/** A status region inside the open dialog or the page, whichever is live. */
const regions = new WeakMap();

/** @param {string} text @param {Element} [near] the control that acted */
export function announce(text, near) {
  const root = near?.closest("dialog") ?? document.body;
  let region = regions.get(root);
  if (!region?.isConnected) {
    region = document.createElement("div");
    region.className = "visually-hidden";
    region.setAttribute("role", "status");
    region.setAttribute("aria-live", "polite");
    root.append(region);
    regions.set(root, region);
  }
  region.textContent = "";
  window.setTimeout(() => { region.textContent = text; }, 50);
}

/** @param {string} text @param {Element} [near] */
export async function copyText(text, near) {
  if (navigator.clipboard && window.isSecureContext) {
    await navigator.clipboard.writeText(text);
    return;
  }
  const area = document.createElement("textarea");
  area.value = text;
  area.setAttribute("readonly", "");
  area.style.position = "fixed";
  area.style.opacity = "0";
  // Outside an open dialog the field could not take the selection.
  (near?.closest("dialog") ?? document.body).append(area);
  area.select();
  const ok = document.execCommand("copy");
  area.remove();
  if (!ok) throw new Error("copy failed");
}

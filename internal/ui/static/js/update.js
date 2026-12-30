// The update prompt (ui-update, in the app shell of signed-in pages on a
// deployed server): a page left open while the server was updated offers to
// reload. It never reloads by itself, which would lose what someone is typing.
//
// Every page arrives fresh from the server, so what can be old is the page on
// screen: it carries the build that made it, and this compares that with the
// server's. A new service worker is no such sign, as it also takes over pages
// that are already new.

const BUILD_URL = "/_/build";
const EVERY = 15 * 60 * 1000; // ms between checks while the page stays in view
const APART = 60 * 1000; // ms at least between checks, however often it returns

const region = document.querySelector("[data-update]");
const panel = region?.querySelector("[data-update-panel]");
const own = region?.getAttribute("data-update");
/** @type {string | undefined} */
let closed; // the build whose prompt was closed on this page
let latest = "";
let checked = -Infinity;

/** Ask the server for its build; show the prompt when this page is older. */
export async function checkForUpdate() {
  if (!(panel instanceof HTMLElement) || !own) return;
  checked = performance.now();
  try {
    const res = await fetch(BUILD_URL, { cache: "no-store", credentials: "same-origin" });
    if (!res.ok) return;
    const build = await res.text();
    // Anything else is a proxy's or a network's own page.
    if (!/^[0-9a-f]{12}$/.test(build)) return;
    latest = build;
    panel.hidden = build === own || build === closed;
  } catch {
    // Offline, or the server is restarting: the next check asks again.
  }
}

function due() {
  if (!document.hidden && performance.now() - checked >= APART) void checkForUpdate();
}

if (panel instanceof HTMLElement && own) {
  panel.querySelector("[data-update-reload]")?.addEventListener("click", (event) => {
    if (event.currentTarget instanceof Element) event.currentTarget.classList.add("is-loading");
    location.reload();
  });
  panel.querySelector("[data-update-close]")?.addEventListener("click", () => {
    closed = latest;
    panel.hidden = true;
  });
  // An installed app comes back to the page it was left on, hours later.
  document.addEventListener("visibilitychange", due);
  window.addEventListener("pageshow", (event) => { if (event.persisted) due(); });
  window.addEventListener("online", due);
  window.setInterval(due, EVERY);
}

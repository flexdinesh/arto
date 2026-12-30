// arto service worker, served at /sw.js (scope /). The server prepends
// its build constants:
//   CACHE     versioned cache name ("arto-<hash>")
//   OFFLINE   the offline page URL; LAUNCH  the launch page URL
//   PRECACHE  both pages plus the fingerprinted assets they render with
//   ICON      notification icon URL; BADGE  monochrome badge URL
//
// Pages are private and no-store: the worker never caches a response other
// than PRECACHE. Navigations go to the network and fall back to the offline
// page; everything else (non-GET, cross-origin, other assets) is untouched.
//
// A cold start (the app's icon, a notification, a new tab on "/") has no
// earlier page to keep on screen, so when the server takes longer than
// LAUNCH_AFTER the worker answers with the launch page: the library's frame
// with skeletons and no user data. That page asks for /?launched=1 and gets
// the response the worker was already waiting for.

const PREFIX = "arto-";
const POSTS_TAG = "arto-new-posts";
const TEST_TAG = "arto-test";
const LAUNCH_AFTER = 150; // ms
const LAUNCH_TTL = 60000; // ms a held response stays good for
// Cache key saying the last page loaded was a signed-in one (pwa.js): signed
// out, "/" goes to the login page, which the launch page does not look like.
const SIGNED_IN = "/launch?signed-in";

self.addEventListener("install", (event) => {
  event.waitUntil((async () => {
    const cache = await caches.open(CACHE);
    await cache.addAll(PRECACHE.map((url) => new Request(url, { cache: "reload" })));
    await self.skipWaiting();
  })());
});

self.addEventListener("activate", (event) => {
  event.waitUntil((async () => {
    for (const key of await caches.keys()) {
      if (key.startsWith(PREFIX) && key !== CACHE) await caches.delete(key);
    }
    // Navigation preload starts the page request while the worker boots.
    await self.registration.navigationPreload?.enable();
    await self.clients.claim();
  })());
});

self.addEventListener("fetch", (event) => {
  const { request } = event;
  if (request.method !== "GET") return;
  const url = new URL(request.url);
  if (url.origin !== self.location.origin) return;
  // Original and paged file requests use their own authorization and error
  // responses. A download must never be replaced by the offline HTML page.
  if (url.pathname.startsWith("/_/files/")) return;
  if (request.mode === "navigate") {
    event.respondWith(navigate(event));
    return;
  }
  // The offline page's own assets: fingerprinted, so the cached bytes are
  // the current ones. Read from the cache, never written to it.
  if (url.pathname.startsWith("/static/") && PRECACHE.includes(url.pathname + url.search)) {
    event.respondWith(fromCache(request));
  }
});

/** @type {{page: Promise<Response>, at: number} | undefined} */
let held;

async function navigate(event) {
  const url = new URL(event.request.url);
  const launched = url.pathname === "/" && url.searchParams.has("launched");
  if (launched && held) {
    const { page, at } = held;
    held = undefined;
    // The browser preloaded this request too; the held response came first.
    event.waitUntil(Promise.resolve(event.preloadResponse).catch(() => {}));
    if (Date.now() - at < LAUNCH_TTL) return orOffline(page.catch(() => fetch(event.request)));
  }
  const page = fromNetwork(event);
  if (launched || url.pathname !== "/" || url.search || event.request.referrer) return orOffline(page);
  const answered = page.then(() => true, () => true);
  const late = new Promise((resolve) => { setTimeout(() => resolve(false), LAUNCH_AFTER); });
  if (await Promise.race([answered, late])) return orOffline(page);
  const launch = await launchPage();
  if (!launch) return orOffline(page);
  held = { page, at: Date.now() };
  // The browser drops a preloaded response with its event, so the event lasts
  // until the whole page has arrived, not just its headers.
  event.waitUntil(page.then((response) => response.clone().arrayBuffer()).catch(() => {}));
  return launch;
}

async function fromNetwork(event) {
  return (await event.preloadResponse) || fetch(event.request);
}

async function orOffline(page) {
  try {
    return await page;
  } catch {
    const cache = await caches.open(CACHE);
    return (await cache.match(OFFLINE)) || Response.error();
  }
}

async function launchPage() {
  const cache = await caches.open(CACHE);
  return (await cache.match(SIGNED_IN)) && cache.match(LAUNCH);
}

self.addEventListener("message", (event) => {
  if (typeof event.data?.signedIn !== "boolean") return;
  event.waitUntil((async () => {
    const cache = await caches.open(CACHE);
    if (event.data.signedIn) await cache.put(SIGNED_IN, new Response());
    else await cache.delete(SIGNED_IN);
  })());
});

async function fromCache(request) {
  const cache = await caches.open(CACHE);
  return (await cache.match(request)) || fetch(request);
}

// ---------- push ----------
// Payload: {"type":"post"|"test","title":string,"body":string,"url":string},
// url a same-origin path. New posts share one notification: while one is
// showing, the next replaces it with a silent "N new posts" that opens the
// library. A missing or malformed payload still shows a notification (browsers
// penalise pushes that show nothing).
self.addEventListener("push", (event) => {
  event.waitUntil(showPush(parse(event.data)));
});

function parse(data) {
  let msg;
  try {
    msg = data ? data.json() : null;
  } catch {
    msg = null;
  }
  if (!msg || typeof msg !== "object" || (msg.type !== "post" && msg.type !== "test")) {
    return { type: "post", title: "New post", body: "", url: "/" };
  }
  return {
    type: msg.type,
    title: typeof msg.title === "string" && msg.title.trim() ? msg.title
      : msg.type === "test" ? "Test notification" : "New post",
    body: typeof msg.body === "string" ? msg.body : "",
    url: samePath(msg.url),
  };
}

// samePath returns url as a path on this origin, or "/".
function samePath(url) {
  if (typeof url !== "string" || !url.startsWith("/")) return "/";
  try {
    const parsed = new URL(url, self.location.origin);
    if (parsed.origin !== self.location.origin) return "/";
    return parsed.pathname + parsed.search + parsed.hash;
  } catch {
    return "/";
  }
}

async function showPush(msg) {
  const show = (title, options) =>
    self.registration.showNotification(title, { icon: ICON, badge: BADGE, ...options });
  if (msg.type === "test") {
    return show(msg.title, { body: msg.body, tag: TEST_TAG, renotify: true, data: { url: msg.url, count: 1 } });
  }
  const [shown] = await self.registration.getNotifications({ tag: POSTS_TAG });
  if (shown) {
    const count = Number.isInteger(shown.data?.count) && shown.data.count > 0 ? shown.data.count : 1;
    return show(`${count + 1} new posts`, {
      body: msg.title,
      tag: POSTS_TAG,
      renotify: false,
      data: { url: "/", count: count + 1 },
    });
  }
  return show(msg.title, { body: msg.body, tag: POSTS_TAG, renotify: true, data: { url: msg.url, count: 1 } });
}

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  const url = new URL(samePath(event.notification.data?.url), self.location.origin).href;
  event.waitUntil(openPage(url));
});

// openPage focuses an open arto window and takes it to url, or opens one.
async function openPage(url) {
  const windows = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
  const same = windows.filter((client) => new URL(client.url).origin === self.location.origin);
  const exact = same.find((client) => client.url === url);
  if (exact) return exact.focus();
  for (const client of same) {
    try {
      const focused = await client.focus();
      // navigate() works only on windows this worker controls.
      return await focused.navigate(url);
    } catch {
      // Uncontrolled or gone: try the next window.
    }
  }
  return self.clients.openWindow(url);
}

// pushsubscriptionchange: no server sync in v1. A rotated or expired
// subscription simply stops; the owner re-enables notifications in Settings.

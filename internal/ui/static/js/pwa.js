// arto app shell. On signed-in pages (<body data-signed-in>) registers the
// service worker (/sw.js, scope /) that shows push notifications and the
// offline page; opening the library clears the "new posts" notification.
// It also tells the worker whether this page is signed in, which decides
// whether a cold start may show the launch page (pwa/launch.html).
// Without service workers (or JavaScript) every page works as before.
//
// Settings import the helpers:
//   swRegistration()            → the active registration (registers first)
//   closeNewPostNotifications() → closes the coalesced new-posts notification

import "./update.js"; // the prompt to reload a page older than the server

const WORKER = "/sw.js";
const SCOPE = "/";
const NEW_POSTS_TAG = "arto-new-posts";

const supported = "serviceWorker" in navigator;

function register() {
  return navigator.serviceWorker.register(WORKER, { scope: SCOPE });
}

export async function swRegistration() {
  if (!supported) throw new Error("This browser doesn’t support service workers.");
  if (!(await navigator.serviceWorker.getRegistration(SCOPE))) await register();
  return navigator.serviceWorker.ready;
}

export async function closeNewPostNotifications() {
  if (!supported) return;
  const registration = await navigator.serviceWorker.getRegistration(SCOPE);
  if (!registration) return;
  for (const notification of await registration.getNotifications({ tag: NEW_POSTS_TAG })) {
    notification.close();
  }
}

// The launch page's marker (js/launch.js) has done its job.
const address = new URL(location.href);
if (address.searchParams.has("launched")) {
  address.searchParams.delete("launched");
  history.replaceState(history.state, "", address);
}

if (supported && document.body?.dataset.signedIn !== undefined) {
  // After load, so the worker's install never competes with the page.
  const start = () => {
    // A failed registration leaves the site as it is without a worker.
    register()
      .then(() => navigator.serviceWorker.ready)
      .then((registration) => registration.active?.postMessage({ signedIn: true }))
      .catch(() => {});
    if (location.pathname === "/") closeNewPostNotifications().catch(() => {});
  };
  if (document.readyState === "complete") start();
  else window.addEventListener("load", start, { once: true });
} else if (supported) {
  navigator.serviceWorker.controller?.postMessage({ signedIn: false });
}

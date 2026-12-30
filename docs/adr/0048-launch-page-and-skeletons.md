# 0048. Launch page and skeletons

Status: accepted (extends the worker of [ADR 0012](0012-web-push.md))

## Context

Opening the installed app showed a blank window until the server answered and
the stylesheet (198 KB, uncompressed) arrived. The desktop app was blank until
its service was ready. Pages are private and `no-store`, so the last library
cannot be kept on the device to fill the gap.

## Decision

- `/launch` is the library's frame with skeletons and no user data. The
  worker precaches it beside `/offline`; the desktop shell serves it from its
  own binary.
- The worker answers with it only for a cold start: a navigation to exactly
  `/` with no referrer, after a signed-in page was last seen, when the server
  takes longer than 150ms. Signed out, `/` is the landing page.
- The launch page then asks for `/?launched=1`. The worker hands over the
  response it is already waiting for. A marked request never gets the launch
  page, so it cannot loop, and `pwa.js` drops the marker from the address.
- The worker keeps one flag on the device, whether the last page was signed
  in, in its own cache.
- `ui` serves text assets gzipped to clients that accept it, preloads Geist
  and gives it a fallback with the same metrics.
- Skeletons are shared partials on the real components' markup. The app shell
  carries one per kind of page in `<template>` elements, and `js/navigate.js`
  puts the matching one over the page being left when the next takes longer
  than 150ms. The browser still does the navigation, so history, scroll
  position, downloads and no-JavaScript use are unchanged. (Removed with the
  Go app shell: [ADR 0055](0055-react-app.md), sixth stage. React shows its own
  skeletons, [ADR 0058](0058-cached-navigation.md).)

## Alternatives

- Cache the last library page: keeps private titles on the device after
  logout. Rejected.
- A streamed shell with the library appended: needs every page split into a
  shell and a body, and leaves the CSP and redirects to the worker. Rejected.
- Client-side navigation (fetch and swap `main`): faster repeats, but it
  would own history, focus, scripts and per-page CSP. Rejected.

## Consequences

A slow cold start sends one extra request: the browser preloads the marked
navigation too. An expired session shows the frame once before the landing
page. The first visit, before the worker installs, still starts blank.

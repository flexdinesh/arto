# 0054. Offer to reload a page older than the server

Status: accepted (extends [ADR 0048](0048-launch-page-and-skeletons.md))

## Context

Every navigation gets a fresh page, and the service worker replaces itself. What
goes stale is a page left open: an installed app comes back, hours later, to the
page it was left on, with the old scripts and styles against an updated server.

## Decision

- `ui.BuildID` hashes the server's version and every embedded asset. Signed-in
  pages carry it, and `GET /_/build` answers with it: no session, `no-store`.
- `js/update.js` compares the two when the page comes back into view, comes back
  online or returns from the back/forward cache, and every 15 minutes while it is
  in view, at most once a minute. A failed or unexpected answer changes nothing.
- An older page shows `ui-update`: Reload, or close it until a newer build. It
  never reloads by itself, which would lose what someone is typing.
- It lives in the app shell of deployed pages, in browser tabs too. Focus,
  presentations and full-page HTML artifacts stay free of it.

## Alternatives

- Service worker events (`updatefound`, `controllerchange`): a navigation to an
  already new page also installs the new worker, so current pages would offer a
  reload. The worker also changes only with the assets it precaches. Rejected.
- Hold the new worker until Reload: the pages come from the server, so the old
  worker would serve new pages. Rejected.
- Reload unasked when the page comes back: loses unsaved fields. Rejected.

## Consequences

- A release that changes only the server also prompts pages left open.
- Replicas of different builds would prompt in turn; run them at the same version,
  as the schema guard already requires.
- Images built without `VERSION` differ only by their assets, so a change in
  templates alone goes unnoticed there.
- The local app has its own updater and shows no prompt.

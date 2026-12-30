# 0058. Cached navigation in the React app

Status: accepted. Amends [ADR 0057](0057-persistent-shell-and-route-loading.md):
replaces "Private data stays strict: no rows are reused across visits" and
its `pendingMs: 0`.

## Context

Every React page change flashed a skeleton, even when the data answered in
30ms. Revisits and Back always loaded from scratch. Returning to a hidden tab
in the installed app blanked the whole page until every query answered again,
and a page restored from the back/forward cache reloaded.

## Decision

- Reading pages stay in the in-memory Query cache for five minutes after
  their last use (`gcTime`): the library and its infinite pages, collections,
  series, groups, Media and its viewer, the artifact reader with its source
  views and details, revisions, diffs, Recent and search results. Nothing is
  persisted to storage. Keys stay scoped by user and team.
- A revisit renders the cached view at once and revalidates it in the
  background, updating rows in place with stable keys. The response that just
  loaded a page counts as fresh for two seconds, so a cold visit reads once.
  A failed recheck replaces the page with its error or 404; a 401 or another
  user ends the session.
- Forms never reuse a response: settings, admin, team settings, metadata,
  add-to, new group, group edit, add and share, and member removal keep
  `gcTime: 0` and hide any earlier response until their own read answers.
  `useData` takes the cache kind explicitly (`"read"` or `"form"`).
- Each reading route's loader prefetches its page query through the same
  query options as its component (`api/pages.ts`). A cached page returns at
  once. Otherwise the router keeps the previous page up to 300ms, then shows
  the route's skeleton for at least 300ms (`pendingMs`, `pendingMinMs`). A
  page whose session has not loaded yet waits for it within the same delay.
  Loaders return nothing: private data stays out of the router's match cache.
  Errors reach the page through its own query.
- In-page loads that used to show a skeleton at once (collection and series
  filters, revision and diff paging) keep the current view up to 300ms with
  the same minimum (`useDelayedPending`).
- Hovering or touching a link runs the target route's loader
  (`defaultPreload: "intent"`, `defaultPreloadStaleTime: 0`), prefetching its
  page query. Form routes have no data loader, so a preload never caches form
  data; preloads never write and never revalidate the session.
- Every successful write revalidates the user's pages on screen and drops
  their other cached pages, so no revisit shows what the write replaced.
- Returning to a hidden tab keeps the page visible and refetches every active
  query in the background. A page restored from the back/forward cache does
  the same. A 401 or another user ends the session; any other failure shows
  in the page that made the request.

## Alternatives

- Persist the cache to disk or storage: survives reloads, but writes private
  data outside memory ([ADR 0055](0055-react-app.md)). Rejected.
- Ask the server for a revision before showing a cached page: never stale,
  but needs a migration and triggers on every content table. Rejected for now;
  the five-minute bound, focus and reconnect refetches and write invalidation
  keep views fresh.
- A shorter window shows fewer stale views but misses ordinary Back trips; a
  longer one leaves old views in long-lived desktop and installed windows.

## Consequences

A revisited page can show data one background refetch old, never older than
five minutes unused. Lost access surfaces on that refetch: a 401 ends the
session and a 404 replaces the page. A returning tab shows its last view while
the session check runs. Back across the settings and admin document boundary
is instant only when the browser keeps the page in its back/forward cache.
React documents stay `private, no-store`: their title, preview tags and flash
notices carry private text, so Safari, the desktop shell and Firefox reload
them. A new reading route adds a loader and query
options in `api/pages.ts`; a new form passes `"form"` to `useData`.

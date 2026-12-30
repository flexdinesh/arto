# 0057. Persistent shell, data-only page changes and route-owned navigation state

Status: accepted, amended by [ADR 0058](0058-cached-navigation.md) (cached
revisits, 300ms pending delay). Extends [ADR 0055](0055-react-app.md) and applies
[ADR 0048](0048-launch-page-and-skeletons.md)'s skeletons to the React app.

## Context

Each React page rendered its own shell (navigation, search, Recent and the
account menu) inside its data load. Opening an artifact removed the navigation
until the artifact answered, Recent blinked on every page and Back rebuilt the
whole screen. The rail derived its highlight from router URL matching: the
library's Artifacts link was current only when the address carried exactly one
query parameter, and artifact, group and image pages marked nothing.

## Decision

- Pathless layout routes (`_app` for the reading app, `_section` for settings
  and admin, which keep their own document) mount the shell once. Pages render
  only their main region. A page reports what only its response knows, its team
  and an artifact's group, through a small place context set before paint.
- Every route names its rail destination and skeleton in static data. The rail
  sets `aria-current` itself: `page` on a destination with any filters or view,
  `true` on a page inside one (an artifact, group, new group or image). An
  artifact counts as inside the area it was opened from: a collection or series
  when read in a group, otherwise Artifacts.
- A page change shows the route's skeleton in the main region at once
  (`pendingMs: 0`, no minimum). Components show the same skeleton while their
  query loads, ported from Go's `ui-page-skeleton` markup. Settings and admin
  keep their real bar and tabs and load only the body. The reader skeleton takes
  the clicked row's title and format from memory, never history state or
  storage; the artifact's response or its 404 replaces it.
- Private data stays strict: no rows are reused across visits, so Back shows a
  skeleton until the library answers. Recent stays mounted and refreshes when
  stale after a page change, keeping its rows on screen. Search keeps its state
  until the query or team changes.
- Only a cold start waits for the session. Entering a page afterwards
  revalidates it in the background; Go authorizes every request, a 401 or
  another user ends the session, and returning to a hidden tab rechecks every
  active query before showing it.

## Alternatives

- Reuse library rows from memory on Back: instant, but shows rows whose access
  may have changed. Rejected for now.
- Keep the previous page until the next one loads: no skeleton for fast pages,
  but a click looks ignored on slow ones. Rejected.
- Router `activeOptions` per link: cannot express "inside this destination" and
  depends on query parameter counts. Rejected.

## Consequences

Route files live under `routes/_app/` and `routes/_section/`. A new route must
declare `staticData` (`nav`, `skeleton`). Vite names chunks without a leading
underscore because `go:embed` skips such files. The Go root placeholder shows
the pending rail so the first paint matches what React mounts.

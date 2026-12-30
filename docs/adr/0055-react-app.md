# 0055. Migrate the signed-in and local app to React in stages

Status: accepted. Partially supersedes [ADR 0001](0001-server-rendered-ui.md)
and [ADR 0009](0009-tailwind-design-tokens.md) for the React app.

## Context

The library, search, readers and panels share filters, navigation and selection.
Coordinating these across Go templates and individual enhancement scripts makes
it hard to keep the URL, focus and visible content in sync. We want one client
model for these interactions while keeping one binary, shareable document URLs
and the existing access checks.

## Decision

Allow a Node build and require JavaScript on routes migrated to React. Go still
owns the HTTP entry points and chooses the document after resolving identity,
access and canonical redirects. Keep JavaScript optional on Go pages.

The [React app](../storage.md#react-app) is the only interface for signed-in
and local use. Anonymous reads, landing, authentication and consent stay in Go. Use full document navigation across that boundary.

The first stage was an opt-in pilot for the library and the normal and focus
views of Page and Markdown artifacts. The second stage extended the switch
to all artifact formats, focus, HTML About and source views.

The third stage added group context, artifact panels, edits, revision history,
diffs, collections, series and media. Use the same Go services and validation
for JSON and document forms. Send versioned edits once, surface conflicts
and preserve input so the user can review changes before resubmitting.

The fourth stage moved settings and admin to React. They share the Vite entry
and use a separate document with their original content security policy.
Load their display data through the account and admin adapters. Keep sensitive
submissions and validation responses in Go. The [route map](../architecture.md#react-app)
tracks current ownership.

- Build `frontend/` with pnpm, Vite, React 19 and strict TypeScript. Use lazy
  file routes in TanStack Router and TanStack Query for server data. Adapt
  shadcn components built on Base UI to Arto's Tailwind 4 tokens and
  [design rules](../../DESIGN.md). Keep the standalone CSS build for Go.
- Embed the Vite manifest and hashed assets in Go. Resolve entries through the
  manifest and serve assets under `/static/spa/`. Node and pnpm are build tools.
  The server and desktop need no frontend process or CDN.
- Use a typed, same-origin JSON API under `/_/api/v1/` and
  `/t/{slug}/_/api/v1/`. Keep the [OpenAPI contract](../../frontend/api/openapi.json),
  generated TypeScript, Go handlers and isolation tests aligned in each change.
  Keep filters and focus in the URL. Scope query data by identity and team,
  and keep private responses out of persistent caches.
- Keep session and local owner resolution, membership, role checks,
  404s for inaccessible private content, same-origin writes and domain
  validation in Go. Preserve the desktop origin and deep links, PWA launch,
  offline and update behavior, and each document's CSP. Only render
  server-sanitized prose. Authored scripts stay in opaque-origin sandboxed frames.

## Rollout

The rollout covered direct links, keyboard and Back behavior, the desktop
bridge, checks on access and team isolation, and restarts with the same database
in both renderers. While it ran, `react = false` under `[ui]` restored the Go
pages.

The fifth stage removed that switch and the duplicate Go pages. An existing
configuration may keep `ui.react`: it has no effect, and startup and
`arto config check` say so.

The sixth stage moved refused forms and new one-time links into React and
removed the Go app shell with its scripts. Go still validates each form. A
response that does not redirect carries its errors, the submitted values or the
link in the document itself, never through an API that could be read again. A
password is never sent back. Error pages for signed-in users and admins are
plain Go pages with a way back, outside the app's navigation.

## Consequences

Each screen has one implementation. We maintain a versioned browser API.
React pages need JavaScript and a matching asset build, and a binary without
its assets does not start. Go still renders pages for signed-out readers.
Undoing a bad interface change means running an earlier build that supports the
same database schema.

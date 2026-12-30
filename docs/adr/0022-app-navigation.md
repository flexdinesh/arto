# 0022: App navigation: artifacts library, owner controls in place

Status: accepted. Date: 2026-12-07. Replaces the signed-in feed, `/search` and the separate
`/manage` area; amends the navigation part of [0021](0021-admin-in-web-app.md). Amended by
[0026](0026-no-public-profiles.md): public profile and persona lists are gone, and with them
`posts.PublicFeed`. Amended by [0042](0042-teams.md): the library is the team's (own artifacts
plus members' `team` and `link` ones) under `/t/{team-slug}/` with a team switcher; desktop and
teams-off hide both. Amended by [0050](0050-one-bar-and-a-drawer.md): one bar per page and a
drawer replace the app bar, phone tabs and the areas' own navigation, and by
[0051](0051-navigation-as-a-page.md): a page replaces the drawer.

## Context

Signed-in arto read like a website: a reverse-chronological feed at `/`, a separate `/search`, and a
CMS at `/manage` that repeated each post's page with owner controls. Owners use arto to find and
manage what their agents made, closer to a library of artifacts than a timeline. Two places per
post (reader page and manage detail) split one task across two URLs, and the feed had nothing a
filtered list did not do better.

## Decision

- **App shell.** Signed-in web pages sit in one shell: a collapsible left rail (Artifacts, Media,
  the five most recently updated artifacts, the account menu) from 64rem, and an app bar with
  bottom tabs (Artifacts, Media) below. Settings, Admin for admins, Theme and Log out are in the
  account menu. The collapse choice is per browser and applied before first paint.
- **Library at `/`.** The signed-in home lists every own artifact at any status: format tabs with
  counts (All, Articles, Slides, HTML), full-text search, status, visibility and persona filters,
  sort (updated by default) and paging, as a table or a grid of thumbnails (`?view=grid`). Search
  is the library's query; `/search` redirects there. The feed is gone.
- **Owner controls on the artifact page.** `/p/{id}` shows the owner a bar with Preview / Markdown
  (/ HTML) views, status and visibility pickers, copy link, focus and a menu with delete, and a
  side panel with Details (sharing, link preview, metadata) and Revisions. Revisions and diffs live
  at `/p/{id}/revisions/{v}[/diff]`. Media moves to `/media`. Readers who are not the owner get the
  page without controls.
- **Focus view.** `?focus=1` shows the artifact alone with a small dock (exit, present for slides,
  copy link). Keys: F focus, I panel, Esc exit.
- **Thumbnails.** A grid tile shows the post's cover, else its link preview card from
  `/_/thumbs/{id}.png`, served only to the signed-in owner (drafts and private posts included).
- **Settings and Admin are areas.** They keep their own pages; in them the rail becomes the
  area's sections under "Artifacts" (back). Below 64rem the sections show as a strip above the
  page. Settings owns persona editing.
- **Signed-out readers.** A public post reads as a clean page: site bar, article, contents, no
  trail. Public profile and persona lists use library-style rows.
- **One adapter.** `internal/manage` folds into `internal/web`. Every old `/manage/*` URL answers
  301 to its new home so bookmarks and MCP `admin_url`s keep working; `admin_url` now points at
  `/p/{id}`.

## Update

[ADR 0062](0062-library-rows.md) replaces the table and the grid with compact
and preview rows. `?view=grid` opens previews.

## Consequences

- The signed-in home costs a stats query, a list query and the rail's counts and recent items on
  every shell page; all are owner-scoped and indexed, and rail lookups fail soft.
- Thumbnails render a PNG per uncached card. URLs carry the card's version and the browser keeps
  them a day, so a grid page renders each card once per change.
- `posts.Feed` has no production caller; profile and persona pages still page their public posts
  through `posts.PublicFeed`.
- Agents' plugin skills that mention the feed or `/manage` need a wording pass (tracked outside this
  repo).

# 0041 Team library and sharing screens

Status: superseded by [0042](0042-teams.md) (team library, search and media under
`/t/{team-slug}/`; no audience review page). Date: 2026-12-12.

## Context

Posts can be shared read-only with one shared team and read by its members
([ADR 0039](0039-artifact-team-audiences.md)), and people provision, join and manage teams
([ADR 0037](0037-team-membership-and-invitations.md), [ADR 0038](0038-joining-a-team.md)), but the
web app had no way to choose a team audience or read what a team shares. The release is
deployed-only behind `[teams] enabled`; local mode stays single-owner with no team screens. The
personal library at `/` stays the landing page.

## Decision

- **One audience, reviewed before it changes.** An owner who belongs to a shared team, or whose
  artifact is shared with one, picks Private, Unlisted or one of their teams at
  `GET /p/{id}/audience`, a server-rendered page that works without JavaScript. Choosing is a GET
  that only renders a review: who gains and loses access, that an unlisted link stops working for
  anyone not entitled, that link previews already shown and downloaded copies are not recalled,
  and that uploaded images stay viewable by anyone with their URL while external resources load
  from their own hosts. The confirm is a same-origin `POST /p/{id}/audience` carrying the reviewed
  version: `posts.SetTeamAudience` with it as the expected version, or `SetVisibility` after the
  same check. A stale version reopens the review with a notice; a domain refusal (no longer a
  member, a draft) shows its message. Team options appear only while the artifact is published.
  Owners with no team and no team share keep the one-click visibility picker and never see team
  choices; for them, for anyone else and with teams off, `/p/{id}/audience` is the legacy reader
  path it would otherwise be.
- **Reads go through `readablePost`.** The artifact page (canonical, legacy and focus), the HTML
  sandbox document `/_/artifacts/{id}` and the Markdown download `/_/md/{id}` check, on every
  request: the viewer's own post, then (teams on) `posts.GetTeamReadable`, then (deployed)
  `posts.GetPublic`. A team read is built only from the reader DTO: no owner id, version or
  revisions, the persona byline (never the author's account name), "Shared with {team} · read
  only" and a way back to the team's artifacts. It has no description or link preview tags. The
  DTO now carries the Markdown source and canonical URL on single reads, which every reader of a
  Markdown file may view and download. Revisions, diffs, thumbnails, owner mutations and the
  audience page stay owner-only; `/og/` cards stay `GetPublic`-only, so a team artifact never
  unfurls.
- **Team library.** `/teams` lists the user's own memberships; `/teams/{id}/artifacts` lists what
  is shared with one team through `ListTeamArtifacts`: updated descending with an id tie break,
  by cursor (Newest and Older), format glyph, title and age. No thumbnails, counts, search,
  filters, "Shared with me", direct sharing with people or notifications. Non-members get the
  404, anonymous visitors the login redirect.
- **Navigation only for members.** A Teams rail item and phone tab (Lucide `users`, no count) and
  Settings → Teams show only to someone in at least one shared team, in the app, settings and
  admin areas alike. Someone in no team meets teams only by following an invitation; `/teams`
  typed by hand shows an empty state.
- **Off means absent.** With teams off every team route is the 404, owners see a dormant share as
  Private with no team name (state chips, library filter, revisions and diffs) and members lose
  access. Local mode registers no team routes.
- **Headers.** Team pages keep the app's headers: `Cache-Control: private, no-store` (the PWA
  worker never caches pages), nosniff, the CSP and the app-wide
  `strict-origin-when-cross-origin` referrer policy, which already sends other hosts only the
  origin. `no-referrer` was considered and dropped: it makes browsers send `Origin: null` on the
  pages' own form POSTs, which `authn.SameOrigin` refuses (ADR 0038), for little gain.

## Consequences

- Sharing with a team ends an unlisted link and its preview card in the same commit; copies
  already distributed and previews other services cached are outside this control, and the review
  says so.
- `webTabs` takes a teams flag; the account and admin chromes look up the user's memberships to
  show the Teams tab and section.
- No new component; the audience page uses `ui-panel`, `ui-field` (select), `ui-status` and
  `ui-btn`.

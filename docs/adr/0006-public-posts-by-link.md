# 0006. Public posts by link

Status: accepted (partially supersedes [0005](0005-identity-and-access.md): "posts are private to
their owner"). [0026](0026-no-public-profiles.md) keeps public posts unlisted (no profiles).
[0027](0027-unlisted-not-public.md) renamed the value `public` to `unlisted`.
Amended by [0042](0042-teams.md): visibility is `private` < `team` < `link` (`link` replaces
`unlisted`); default visibility is a team setting with a per-user override.

## Context
Under 0005 every post is private to its owner, so nothing can be shared without the reader having
an account on the same instance. Users want to send a post's URL to anyone. They should still be
able to keep some posts private, and to choose the default for new posts.

## Decision
- **Per-post visibility.** `posts.visibility` is `private` or `public`. A post that is both
  `published` and `public` can be read at `/p/{id}/{slug}` by anyone with the link. Drafts are never
  reachable, whatever their visibility.
- **Per-user default.** `post_preferences(user_id, new_posts_public)` lives in the posts domain. A
  missing row means public. `posts.Create` reads it in its write transaction when the input leaves
  `Visibility` empty, so web, MCP and seeding all get the same default.
- **Backfill.** Migration `0005` makes every existing post public. Earlier revisions record
  `private`, since that is what they were.
- **Versioned changes.** Changing visibility (`SetVisibility`, or `Update` with `Visibility`) bumps
  the post version and writes a revision with the visibility and `via`, like a status change.
- **Post page.** Signed-in owner: `GetPublished(owner, id)` → the full owner view. Otherwise
  `posts.GetPublic(id)` → a minimal view: persona and tags as plain text; for anonymous visitors no
  search box or "All posts" link, and a "Sign in" link. Not found: anonymous → 303
  `/login?next=…` for every id (existing or not, so nothing leaks); signed-in non-owner → 404.
- **Disabled owners.** `GetPublic` excludes posts whose owner has `disabled_at` set → 404.
- **Still unlisted.** Pages stay `noindex`, `robots.txt` still disallows all, no OG or twitter meta,
  no Atom feed. HTML stays `Cache-Control: private, no-store`, so a post made private disappears at
  once. Feed, tag, persona and search pages still require sign-in and list only the owner's posts.
- **Media public by id.** `/media/{id}.{ext}` serves any image that has at least one owner to anyone,
  with `Cache-Control: public, max-age=31536000, immutable`, so public posts show their images.
  Listing, alt text and deletion stay owner-scoped.
- **Two new unscoped reads.** `posts.GetPublic` and `media.OpenPublic` join `RerenderStale` as the
  only ops not scoped to an owner.
- **Surfaces.** MCP `create_post` / `update_post` take an optional `visibility`; `get_post` and
  `list_posts` return it and `list_posts` filters by it. `/admin/posts/{id}` has a Public/Private
  toggle (`POST /admin/posts/{id}/visibility`); `/admin/posts` shows a badge and filters by
  `visibility`. `/settings` has a "Posts" section (`POST /settings/posts`) for the default.

## Consequences
- Every existing published post becomes readable by anyone holding its link after the migration.
- Image ids are a SHA-256 prefix of the bytes, so anyone who has an image's bytes can check whether
  this instance stores it. Images of private posts are reachable by anyone who learns the URL.
- With public caching, a deleted image may keep being served by CDNs and proxies until they expire it.
- `posts.GetPublic` reads `users.disabled_at`, a small read of an identity table from posts SQL
  (migrations already reference `users`).
- Indexing, link previews and public persona pages remain future decisions. (Link previews:
  [ADR 0018](0018-link-previews.md).)

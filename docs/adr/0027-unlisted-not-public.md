# 0027: Unlisted, not public

Status: accepted. Date: 2026-12-09. Amends [0006](0006-public-posts-by-link.md) (the visibility
value `public` is now `unlisted`) and [0026](0026-no-public-profiles.md) (which made such posts
unlisted in fact). Amended by [0042](0042-teams.md): the value `unlisted` is now `link`
(agents may send `unlisted` as a temporary alias), and link posts are also listed in their
team's library.

## Context

0006 named the shareable visibility `public`: a published `public` post opens for anyone holding
its link. Since 0026 removed profiles, nothing lists or searches such a post anywhere; the link is
the only way in. "Public" overstated that. It read as "anyone can find this", which alarmed owners
choosing it, and it was inaccurate: there is no browsing, feed, index or search across owners.
"Unlisted" says what the setting does.

## Decision

- **Rename the value everywhere.** `posts.visibility` and `post_revisions.visibility` are `private`
  or `unlisted`. The meaning is unchanged: a published unlisted post opens for anyone with its link
  and is listed and searchable nowhere but its owner's library; a private post opens only for its
  owner. Drafts stay unreachable at any visibility.
- **Migrations.** Postgres `0016_unlisted_visibility.sql` moves current and past rows from
  `public` to `unlisted`, replaces both CHECK constraints and renames
  `post_preferences.new_posts_public` to `new_posts_unlisted`. SQLite
  `0008_unlisted_visibility.sql` does the same, rebuilding `posts` and `post_revisions` (SQLite
  cannot alter a CHECK) with every column, constraint, index and search trigger, keeping `seq`
  values and the AUTOINCREMENT counter.
- **Hard break, no alias.** `public` is rejected on every input path (MCP `create_post`,
  `update_post` and `list_posts`, the local CLI, the web visibility form) with a validation error
  naming the valid values (`posts.VisibilityMessage`, "must be private or unlisted"; the
  `list_posts` filter takes "unlisted, private or all"). The library's `?visibility=public` is
  ignored like any invalid filter, and the settings form reads only `new_posts_unlisted`. Accepting
  both would keep the wrong word alive in agent prompts and stored data.
- **Identifiers follow.** `posts.VisibilityUnlisted`, `Post.IsUnlisted`, `NewPostsUnlisted` and
  friends. Names of the anonymous-read paths stay (`posts.GetPublic`, `media.OpenPublic`,
  `posts.Options.PublicReads`): they describe who may read, not the value.
- **Copy.** The visibility picker and chip read "Unlisted" with the Lucide `link` icon ("Anyone
  with the link can open it while it’s published. Not listed or searchable.") and "Private" with
  `lock` ("Only you can open it."). The deployed status picker hints are "Ready. It can be shared."
  and "Not ready. It can’t be shared yet." Settings offers "Make new posts unlisted".
- **Coordinated plugin release.** The agent plugin's publish skill (`flexdinesh/arto-plugins`,
  [docs/plugins.md](../plugins.md)) names the value, so it ships a matching release with this change.

## Consequences

- Agents or scripts still sending `visibility: "public"` fail with an actionable error until they
  update; nothing is silently mapped.
- Existing posts, revisions and preferences keep their meaning across the migration.
- A binary older than migration 16 (Postgres) or 8 (SQLite) refuses the newer schema, as usual.

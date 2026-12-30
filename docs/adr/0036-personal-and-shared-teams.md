# 0036 Personal and shared teams

Status: superseded by [0042](0042-teams.md) (no personal teams; posts belong to one team;
team roles `admin`/`member`). Date: 2026-12-11.

## Context

Deployed instances will let people share artifacts read-only with named teams. Artifacts,
personas, revisions and images are owned by a user through `owner_id`/`user_id`, and every
owner-scoped query filters on it ([ADR 0005](0005-identity-and-access.md)). Teams must not
weaken that model or change existing data, URLs or local mode, and the instance admin role
must not become a back door into anyone's content.

## Decision

- **One personal team per account.** Every account, including admins, disabled accounts and
  the email-less local owner, has exactly one personal team. Its id is `personal-<user id>`,
  a namespace shared team ids may not use, so ids never collide and stay stable. The team row
  is the only record of its owner (`teams.personal_owner_id`, unique, implied owner role); a
  personal team has no name, no `team_members` rows and never takes invitations.
- **Existing ownership is the personal library.** Posts, revisions, personas, media and
  settings keep their owner column; it identifies the owner's personal team. Nothing is
  rewritten and no URL changes. There is no default or shared team across accounts.
- **Created with the account.** The migration backfills every existing account. New accounts
  get their team in the transaction that inserts the `users` row: `store.InsertPersonalTeam`
  from identity's account creation (setup, password signup, Google and invite signup) and
  from `store.BootstrapLocal`. Reads never create teams.
- **Named shared teams** have an opaque id, a non-empty display name (not unique) and no
  personal owner. Their roles (`owner`, `member`) live only in `team_members`, one row per
  team and user. Shared-only references point at `teams (id, kind)` with a kind column fixed
  to `shared` (a check plus composite foreign key), so no membership row can name a personal
  team. Team invitations, when added, use the same composite key and therefore cannot target
  a personal team.
- **Independent administration.** Team roles are separate from the instance `member`/`admin`
  role. An instance admin can provision shared teams but gets no membership and no content
  access from it.
- **No implicit content grants.** A team, personal or shared, grants nothing by itself.
  Artifacts stay author-owned; a later change may share one read-only with one named team
  through an explicit grant.
- Local mode keeps a single owner and its personal team, and has no shared teams.

## Consequences

- `teams` and `team_members` exist on both engines (`0007_teams.sql` in each sequence).
- Code that creates a `users` row must call `store.InsertPersonalTeam` in the same
  transaction; test fixtures do so through `storetest.InsertOwner`.
- Deleting an account removes its personal team and memberships.
- Owner-scoped queries are unchanged; a team-scoped read path must name its grant explicitly.

# 0039 Artifact team audiences

Status: superseded by [0042](0042-teams.md) (posts belong to a team; visibility
`private` < `team` < `link`; no read-only audience grant). Date: 2026-12-11.

## Context

Shared teams and memberships exist ([ADR 0036](0036-personal-and-shared-teams.md),
[ADR 0037](0037-team-membership-and-invitations.md)) but grant nothing. Authors want to share a
published artifact read-only with one team without giving up ownership, without a public link and
without a general access-control system. Posts are owner-scoped in SQL ([ADR 0005](0005-identity-and-access.md)),
and `posts.GetPublic` is the only cross-owner read ([ADR 0027](0027-unlisted-not-public.md)). The
feature is deployed-only behind `[teams] enabled`; local mode stays single-owner.

## Decision

- **One audience per post.** `visibility` is `private`, `unlisted` or `team`; a team post names
  exactly one shared team (`posts.audience_team_id`, with `audience_team_kind` fixed to `shared` in
  a composite foreign key to `teams (id, kind)`). Database checks keep the three mutually exclusive
  and allow `team` only while published. Ownership, editing, personas, revisions and deletion stay
  with the author. The upgrade shares nothing.
- **Only an explicit share sets it.** `posts.SetTeamAudience` takes the owner, post, team and a
  required expected version (stale → `ErrConflict`). In one `store.Tx` it rechecks the owner's
  post, that it is published, and that the author is an enabled member of the shared team
  (`team_members` joined to `teams` and `users`; otherwise a validation error on `team_id`), then
  changes the audience with one version bump and one revision. Switching teams is the same single
  change; sharing with the current team is a no-op. It is for people only: the architecture test
  lets only `posts` and `web` call it, never agent transports. Generic `Create`, `Update`,
  `SetVisibility` and filters reject `team`, so no other path creates or moves a share.
- **Revisions snapshot the target.** `post_revisions.audience_team_id` and `audience_team_name`
  record the team's id and its name when the revision was written (no foreign key); old revisions
  are kept and never re-resolved.
- **Withdrawal is permanent.** Choosing private or unlisted (teams on or off), moving to draft
  (`Update` or `SetStatus`; the post becomes private, and republishing leaves it private) or the
  author's membership ending clears the share. Nothing restores it but a fresh share.
- **Membership end, same transaction.** Identity owns a consumer-side `MembershipEvents`
  interface; its one membership-ending helper (leave, removal) calls
  `TeamMembershipEndedTx(ctx, tx, team, user)`, which the composition root wires to
  `posts.Service`. Posts ends that author's shares with that team in two set-based statements
  (insert one revision per share, then make each private with one version bump); no other side
  effects. Postgres SERIALIZABLE and the SQLite single writer order a racing share and removal:
  the share's membership read conflicts with the removal, so no share outlives the membership.
- **Team reads in one statement.** `posts.GetTeamReadable(viewer, id)` and
  `ListTeamArtifacts(viewer, team, cursor, limit)` return a reader DTO (title, summary, excerpt,
  rendered body and sandboxed source on single reads, format, cover, persona byline, team id and
  name, times; never the owner, status or revisions). One SQL statement admits a post only while
  it is a published team share, the team is shared, and both the viewer and the author are
  enabled members of it. Listings page by `(updated_at, id)` descending on a partial index.
  Anyone else gets `ErrNotFound` (a listing by a non-member too); an empty viewer is a validation
  error. Disabling an author or viewer suspends reads; re-enabling returns them.
- **Gated by mode wiring.** `posts.Options.Teams` comes from `[teams] enabled` in deployed
  composition; local leaves it off. Off, `SetTeamAudience` and both reads return
  `ErrTeamsDisabled`, shares stay in the database, owners can still edit, retract or pick private
  or unlisted (which replaces the share for good). `GetPublic` and link preview cards never serve a
  team post, so moving an unlisted post to a team ends its anonymous page and card in the same
  commit.
- **Sanctioned cross-package SQL.** Posts reads identity's tables only here: the membership check
  in `SetTeamAudience`, the team name snapshot in revisions, and the viewer/author/team joins of the
  two team reads. Identity never imports posts.

## Consequences

- `0009_team_audiences.sql` in both sequences; SQLite rebuilds `posts` and `post_revisions`
  (sequence numbers, indexes and FTS triggers kept). A SQLite opener whose `BEGIN` finds another
  process migrating now retries for up to a minute instead of failing after the 5s lock wait, so
  concurrent first opens survive the longer rebuild.
- The sharing screens and team library build on these operations ([ADR 0041](0041-team-library-and-sharing.md)); single team reads also return the Markdown source and canonical URL for the reader view and download. Agents read
  team audiences but never share ([ADR 0040](0040-team-audiences-in-agent-contracts.md)).
- Media keeps its link-readable contract; team sharing does not make images private.

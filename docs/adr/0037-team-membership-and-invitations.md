# 0037 Team membership and invitations

Status: accepted. Date: 2026-12-11. Amended by [0042](0042-teams.md): roles are
`admin`/`member` (`owner` becomes `admin`), teams have slugs and a default visibility, no
personal teams or team kinds, the last enabled team admin is kept, teamless users are blocked,
and team creation goes through one policy point. Invitations and live issuer authority stay.

## Context

[ADR 0036](0036-personal-and-shared-teams.md) gives every account a personal team and defines
named shared teams with `owner`/`member` roles in `team_members`, but nothing creates a shared
team or a membership yet. People must be able to join a team without SMTP, instance admins must
be able to set teams up and recover them without reading their content, and a compromised
account must stay easy to disable. The feature is deployed-only behind `[teams] enabled`.

## Decision

- **Identity owns it.** Shared teams, memberships, team invitations and team-role checks live in
  `internal/identity` (`teams.go`). Every operation takes the acting user, rechecks in its write
  transaction that the actor is enabled, the team is shared and the actor's live role allows it,
  and filters on the actor; another team, a personal team or an unknown team is `ErrNotFound`.
- **Default-off gate in composition.** `identity.Options.Teams` comes from `[teams] enabled` in
  deployed composition; local never builds identity. Off, every team operation returns
  `ErrTeamsDisabled`; rows are kept and work again when it is turned back on.
- **Provisioning, not membership.** An instance admin creates a named team (trimmed, 1–80
  characters, names need not be unique, the opaque id is authoritative) together with an
  expiring first-owner invitation in one transaction. The team is **pending** (no members, grants
  nothing) until an owner accepts; it is **active** from then on. Admins list teams with counts
  and the pending owner invitation (never member names or emails), cancel an owner invitation (a
  pending team stays pending) and issue an owner invitation again while the team is pending or
  has no enabled owner (**recovery**). Issuing one replaces every pending owner invitation of the
  team. Admins never become members and get no artifact reads.
- **Owners and members.** Enabled owners read the roster (with emails) and pending invitations,
  invite members, revoke member invitations, promote enabled members, demote and remove members
  or owners. Members see the team name and their own role and can leave. The last enabled owner
  cannot leave, be removed or be demoted (`ErrLastTeamOwner`); `SetDisabled` is never blocked by
  team ownership, and a team without an enabled owner is recovered by an admin.
- **Team invitations** are their own table, `team_invites`: team (composite key to shared teams
  only), target role, normalized email, creator, SHA-256 of the token, created/expires (48h, the
  signup invite TTL)/used/revoked. Signup invites, set-password links and team invitations never
  resolve each other's tokens. At most one live invitation per team and email (partial unique
  index); issuing again revokes the old one. Owner invitations come only from admins, member
  invitations only from owners.
- **Delegated recipient check.** The issuer copies the link and sends it privately. Accepting
  requires the token, an enabled signed-in account and that account's normalized email equal to
  the invitation's. Holding the token is the issuer's check of the recipient, not mailbox proof:
  `email_verified_at` is never set. Looking an invitation up changes nothing; accepting inserts
  the membership (or promotes a member through an owner invitation) and uses the invitation in
  one transaction.
- **Issuer authority is live.** An invitation is usable only while its issuer still holds the
  authority to issue it (an enabled admin for owner invitations, an enabled owner of the team for
  member invitations). Disabling, demoting or removing the issuer makes their pending
  invitations unusable without revoking them; restoring the authority restores them.
- Memberships end in one helper (`deleteMembership`), the place a later artifact-share cleanup
  joins in the same transaction.

## Consequences

- `team_invites` exists on both engines (`0008_team_invites.sql` in each sequence).
- Postgres SERIALIZABLE retries and the SQLite single writer make racing redemptions use a token
  once and racing owners keep one enabled owner; both are tested on both engines.
- No routes yet: joining, admin provisioning and team settings screens build on these operations.

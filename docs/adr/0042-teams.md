# 0042 Teams: team-owned artifacts on one deployment

Status: accepted. Date: 2026-12-13. Supersedes [0036](0036-personal-and-shared-teams.md),
[0039](0039-artifact-team-audiences.md), [0040](0040-team-audiences-in-agent-contracts.md) and
[0041](0041-team-library-and-sharing.md). Amends [0005](0005-identity-and-access.md),
[0006](0006-public-posts-by-link.md), [0007](0007-mcp-oauth.md),
[0010](0010-google-sign-in-invite-only.md), [0012](0012-web-push.md),
[0014](0014-admin-signup-settings.md), [0018](0018-link-previews.md),
[0021](0021-admin-in-web-app.md), [0022](0022-app-navigation.md), [0023](0023-instance-mode.md),
[0025](0025-storage-backends.md), [0026](0026-no-public-profiles.md),
[0027](0027-unlisted-not-public.md), [0030](0030-events-on-river.md),
[0037](0037-team-membership-and-invitations.md) and [0038](0038-joining-a-team.md).
Amended 2026-12-13: signup through a team invitation uses it and adds the membership in
the signup transaction; `/admin/invites` serves installation-team invitations with `[teams]` off
and is 404 with it on; disabling a team's last enabled admin is not blocked (instance admin
recovery invitation); a teamless account following an invitation joins on sign-in.
Amended 2026-12-13: visibility follows mode; new posts default to private.
Amended 2026-12-13: drafts are author-only; media takes media.Owner; team-admin bulk delete;
teams off lists own posts only.
Amended 2026-12-13: remembered consent skips the consent screen only for a user with exactly
one active team; a user with several always picks. Removing a member leaves connections in place but
unusable; rejoining before expiry restores them.
Amended 2026-12-13: with teams on `/`, `/media` and search go to the current team (last
visited, else first by name); the team library lists what the member reads with a Mine filter
and credits the author; a team admin deletes a teammate's readable artifact from its page.
Amended 2026-12-13: team settings at `/t/{slug}/settings`; members see the roster (names
and roles; emails and pending invitations only to team admins); team admins invite either role
and revoke any pending invitation of their team; removing a member can delete their private
artifacts in the removal transaction; leaving one's last team signs out (teamless); accepting an
invitation lands on `/t/{slug}/` (flag off: `/`), and `/join/done` redirects there.
Amended 2026-12-13: team publish notifications.
Amended 2026-12-13: the unlisted input alias is removed; agents must send link.

## Context

Teams v1 (ADRs 0036 to 0041, behind `[teams] enabled`) gave every account a personal team, added
named shared teams with `owner`/`member` roles, email-bound team invitations at `/join/{token}`,
and let an author share one published artifact read-only with one team. Content stayed owned by
its author; a team was a read grant.

That model does not fit the goal: one deployment hosts many teams that work in their own space,
and desktop/local is one team with one user and no team UI. In v1 a team has no library of its
own, agents cannot see what their team publishes, nothing is team-visible by default, and every
read path carries a second grant model next to owner scoping.

Survey of open-source multi-tenant products:

- **GitLab** creates a default group/namespace and scopes projects to it; a user belongs to many.
- **Grafana** has orgs: users are global, membership carries the role, the UI switches org, and
  a server admin manages orgs without reading their dashboards.
- **Sentry** self-hosted runs one organization; multi-org is a separate mode. Simple, but no
  room to grow.
- **Penpot** gives every user a personal team next to shared teams. Personal spaces fragment
  content and need a move step to share; this is what v1 did.
- **Plane** has an instance "god-mode" admin separate from workspace admins.
- **Docmost** creates one implicit workspace on setup and scopes everything to it.
- **Team-scoped tokens** (Slack, Linear, GitHub fine-grained tokens) bind an integration to one
  workspace chosen at consent.

We take global users with team membership and roles (Grafana), a default team on setup and
upgrade (GitLab, Docmost), a content-blind instance admin (Plane), and tokens bound to one team
(Slack, Linear). We drop personal teams (Penpot).

## Decision

### Model and roles

- **Tables.** `users` stays global. `teams(id, slug unique, name, default_visibility, created_at,
  updated_at)` with `default_visibility` in `private|team`. `team_members(team_id, user_id, role,
  created_at, updated_at)`, primary key `(team_id, user_id)`, role in `admin|member`. A user may
  belong to many teams and switches between them. There are no personal teams and no team kinds.
- **Instance admin.** `users.role = 'admin'` is the operator only: manages users, creates teams,
  password and sign-in settings, recovers teams. Content-blind: counts only (instance and per
  team), never titles, members' content or rosters beyond what recovery needs, unless the admin is
  also a member of that team, and then only as that member.
- **Team roles.** `admin` (team settings, members, invitations, delete any team artifact) and
  `member`. Each team keeps at least one enabled team admin: the last enabled team admin cannot
  leave, be removed or be demoted (promote another member first). Like the last enabled instance
  admin, this is a concurrency invariant tested on Postgres and SQLite. Disabling an account is
  never blocked by team roles; a team left without an enabled admin is recovered by an instance
  admin issuing a new admin invitation.
- **Team creation** is instance-admin only and goes through one policy point,
  `identity.canCreateTeam(actor)`, the only place that decides who may create a team. A later
  instance setting may open creation to any user by changing only that function. Creating a team
  also creates an email-locked invitation for its first team admin, or adds an existing user as
  its admin, in the same transaction.
- **Personas** stay per user and are usable in every team the user belongs to. Team personas are
  not planned.

### Slugs

- A slug matches `^[a-z][a-z0-9]*(-[a-z0-9]+)*$`, 2 to 40 characters, unique across the instance.
  Lowercase-only input makes uniqueness case-insensitive.
- Reserved (refused): `admin`, `api`, `app`, `auth`, `join`, `login`, `logout`, `media`, `new`,
  `og`, `p`, `settings`, `setup`, `signup`, `static`, `t`, `team`, `teams`.
- Renamable by the team's admins and by instance admins, with the same validation. The old slug
  is not kept and does not redirect; another team may take it. Only `/t/{slug}/` app pages
  change; artifact links (`/p/…`) carry no team and keep working.
- The team creation form and `/setup` take a name (trimmed, 1 to 80 characters, not unique) and
  a slug suggested from the name and editable.

### Content and visibility

- `posts.user_id` stays the author; posts gain `team_id NOT NULL`. A post belongs to exactly one
  team for its whole life; there is no move between teams.
- **Visibility is one ordered field**: `private` (the author) < `team` (every current member of
  the post's team) < `link` (anyone with the link while published; also listed in the team
  library). `link` replaces `unlisted`.
- The author edits. The author or a team admin deletes. A team admin never reads another
  member's private artifact: team settings show such artifacts only as counts per member, with an
  action that deletes them.
- **Default visibility** for new posts: the team's `default_visibility`, overridden per user per
  team (`private|team|link`). This replaces `post_preferences.new_posts_unlisted`.
- **Local mode** offers `private` only; `team` and `link` are rejected (validation error) and
  hidden.
- **Media**: `image_owners` gains `team_id` (key `(image_id, team_id, user_id)`). The media
  library is per (team, user). `/media/` still serves bytes to anyone with the URL.
- **Removal**: a removed member's artifacts stay in the team with their byline. Team-visible ones
  stay readable by members; private ones stay hidden (a team admin may delete them). Rejoining
  restores the author's access. A disabled author's team-visible artifacts also stay readable by
  members; link pages still stop for disabled owners (`GetPublic`). `DeletePrivateByAuthor` lets a
  team admin delete a member's posts the team cannot read (private or draft).

### Actor and the membership join

- Every team-scoped `posts` and `media` operation takes

  ```go
  // posts.Actor (media has the same shape).
  type Actor struct {
      UserID string // the session user or the token's user
      TeamID string // the team the request acts in
  }
  ```

  Both fields are required; an empty one is a validation error. Team-scoped operations: list,
  search, create, update, set status or visibility, delete, revisions, the media library and
  uploads. `media.Owner{TeamID, UserID}` mirrors `posts.Actor` (media may not import posts) with
  the same membership join.
- **Domain verifies membership itself.** The same SQL statement that reads or writes the row
  joins `team_members` (and `users` for the actor's status); the domain never trusts a membership
  the adapter resolved. This is a sanctioned cross-package read of identity's tables, like
  `GetPublic` reading `users.disabled_at`. For a read:

  ```sql
  FROM posts p
  JOIN team_members tm ON tm.team_id = p.team_id AND tm.user_id = $actor_user
  JOIN users u ON u.id = tm.user_id AND u.disabled_at IS NULL
  WHERE p.team_id = $actor_team
    AND (p.user_id = $actor_user OR p.status = 'published' AND p.visibility IN ('team', 'link'))
  ```

  Writes use the same join with `p.user_id = $actor_user` (update) or
  `(p.user_id = $actor_user OR tm.role = 'admin')` (delete). Inserts check membership in the
  same transaction.
- **Read rule.** An actor reads a post when the actor is a current, enabled member of the post's
  team and is its author or the post is published and `team` or `link`. Separately, `posts.GetPublic` serves a
  published `link` post to anyone (deployed only, owner not disabled). Another team's row or
  another member's private row is `ErrNotFound`. Authors also need current membership: removal
  ends access to their own artifacts in that team.
- **Global artifact URLs.** `/p/{slug}--{id}` has no team in it. The web adapter calls
  `posts.GetReadable(ctx, userID, id)`, which joins membership on the post's own team and returns
  the post with its `TeamID`; follow-up operations on that page use
  `Actor{UserID, post.TeamID}`. Then `GetPublic` for anyone else.
- Removal, leaving and disabling take effect on the next request, including OAuth/MCP tokens,
  because every statement checks membership.

### Membership lifecycle and teamless users

- Members can leave a team. Team admins can remove members and change roles. The last enabled
  team admin cannot leave, be removed or be demoted. Every member sees the roster (display names
  and roles); emails and pending invitations show only to the team's admins (amends 0037). A
  team admin removing a member may also delete that member's private artifacts and drafts in the
  team, in the removal transaction (identity calls posts through a consumer-side hook); either
  both happen or neither does. Leaving one's last team ends the session at once (a teamless
  instance admin goes to `/admin`).
- **Teamless users are blocked.** A user with no membership cannot sign in (login says the
  account has no team access), and their sessions and OAuth tokens stop working. Exception: an
  instance admin with no team may sign in and reach `/admin` only.

### Signup, invitations and first boot

- **Open signup is removed** (the `signup_open` setting goes; password sign-in and Google stay
  under the remaining settings). Accounts come only from `/setup` (the first instance admin) and
  team invitations.
- **Team invitations** keep ADR 0037/0038: `team_invites` (team, role `admin|member`, normalized
  email, token hash, 48h, single use, one live per team and email, live issuer authority: an
  enabled admin of the team or an enabled instance admin) and `/join/{token}` with Google or
  password signup for the invited email. **Signup through an invitation uses it**: the account,
  the used invitation and the membership with its role are one transaction (amends 0038, where
  the new account accepted afterwards). Inviting an existing user adds the membership when they
  accept while signed in. A teamless account (blocked from signing in) that signs in with
  `next` set to its invitation joins on sign-in: credentials are verified first and acceptance
  rechecks the email and enabled account. `/signup` only says an invitation is required and sends
  old `/signup?invite=` links to `/join/{token}`.
- **Disabling a team's last enabled admin is not blocked.** The team keeps working for its
  members; an instance admin recovers it with an admin invitation.
- **First boot (deployed)**: `/setup` creates the first instance admin and the default team in
  one transaction; that user is its team admin. `installation.team_id` records the default team.

### `[teams] enabled`

- The flag stays, deployed only, default off. Local configuration with it on still fails.
- **Off**: one default team (`installation.team_id`); every account is a member. No team
  switcher, no `/t/` prefix in the UI, no team settings or team invitations, no `/admin/teams`.
  Visibility is `private|link`; `team` is rejected and hidden. `/admin/invites` issues member
  invitations to the installation team, which `/join/{token}` serves; other teams' invitations
  are 404. Lists, search and agent lists show the actor's own posts; teammates' `link` posts are
  reachable by URL only.
- **On**: everything in this ADR. `/admin/invites` is 404 (team admins invite; instance admins
  create teams and recover them). `/` and `/media` redirect into the current team:
  the last team visited (cookie `team`, a team id re-checked by membership on every read), else
  the first membership by name; a teamless instance admin goes to `/admin`. The team library
  lists every artifact the member reads (own in any status, members' published `team`/`link`),
  with a Mine filter; teammates' rows credit the author's display name and their artifact pages
  the author and persona (replacing ADR 0039's persona-only team byline). A team admin deletes a
  teammate's readable artifact from its page.
- **On, then off**: other teams go dormant. Rows stay; only the default team operates; users with
  no default-team membership are teamless (blocked, instance admins `/admin` only); `team` posts
  in the default team read as private to everyone but their author; `link` pages keep working.
  Turning the flag back on restores everything. Every replica runs the same value.

### URLs and adapters

- Team-scoped pages live under `/t/{team-slug}/`: library, search, media, team settings. Desktop
  and teams-off hide the prefix and the switcher. `/p/{slug}--{id}` stays global.
- **`account` owns team settings, members and invitations** (registered under
  `/t/{slug}/settings`) and `/join/{token}`, which it already owns: joining ties into signup, login
  and the Google flow. Every join lands on the team's library, `/t/{slug}/` (flag off: `/`;
  amends 0038's joined page). **`web` owns** the `/t/{slug}/` library, search and media pages. No new
  `team` adapter. Adapters still never import each other.
- **Team resolution** from a slug is shared HTTP in `authn` (which already imports `identity`):
  `authn.Team(ctx)` returns the team the request acts in, resolved through an identity call that
  checks the session user's membership (a non-member gets the 404). The domain still verifies
  membership in its own SQL.

### Agents (OAuth, MCP, CLI)

- The OAuth consent screen picks one team; `oauth_connections.team_id` records it and a token
  acts as `(user, team)`. Deployed with teams off, consent uses the default team without asking.
- Remembered consent (per user, team, client and scopes) skips the consent screen only for a user
  with exactly one active team; a user with several always picks, so reconnecting is how an agent
  switches team. Removing a member leaves connections in place but unusable (verification checks
  current active membership); rejoining before expiry restores them. Disabling still revokes.
- MCP reads include other members' `team` and `link` artifacts in the token's team, with their
  author. Writes and updates touch only the token user's own posts. Visibility values are
  `private|team|link` (teams on), `private|link` (teams off), `private` (local).
- **`unlisted` becomes `link` with a temporary input alias.** Agent inputs (create, update, the
  list filter, the hosted CLI) accepted `unlisted` and normalized it to `link`; outputs always say
  `link`. The alias lived only in agentops and was removed after the `flexdinesh/arto-plugins`
  release; `unlisted` is now a validation error. Local agents accept `private` only.
- The allowed set is one rule: `private` always, `link` with public reads (deployed), `team` with
  `[teams] enabled`; messages are built from it. With no override, new posts are `private`.

### Notifications

- The first publish of a team-visible (`team` or `link`) artifact, by any credential including
  the browser, pushes (Web Push) to the post team's other current, enabled members (deployed,
  `[teams] enabled` only; flag off notifies only the author, ADR 0012), with a per-user, per-team
  opt-out (`team_notification_preferences.publish_push`, no row = on) on team settings.
  Deliveries are queued in the publish transaction (ADR 0030) and recheck membership, enabled
  state and opt-out when sent, so removal, disable or opting out drops queued ones. A visibility
  raise after the first publish never notifies. Known gap: a queued delivery keeps its title if
  the post later goes private or is deleted (up to `JobTTL` when a push service is failing).
  Native local notices are unchanged.

### Local mode

- `store.BootstrapLocal` creates one team and the credential-free owner (its team admin)
  atomically and records the team in `installation`. `authn.WithLocalOwner` carries the team.
  There is no team UI. Desktop sync or moving a local library to a server is out of scope.

### Migration

One new migration in each sequence (`internal/store/migrations` and
`internal/store/sqlite_migrations`, next number), in one transaction:

1. **Fresh database** (no users): create nothing. `/setup` or `BootstrapLocal` creates the team.
2. **Default team**: if any user exists, create team `id = 'default'`, `slug = 'default'`, name
   `Default team`, `default_visibility = 'private'`, and set `installation.team_id` to it (both
   modes; local's one team is this one).
3. **Personal teams** are deleted; `teams.kind` and `teams.personal_owner_id` are dropped.
4. **Shared teams** are kept with `slug = 'team-' || id` (ids are 12 lowercase base32
   characters, so the slug is valid and unique) and `default_visibility = 'private'`. Roles:
   `owner` becomes `admin`; pending `team_invites` roles change the same way.
5. **Default-team membership**: every user joins the default team, instance admins (and the local
   owner) as `admin`, everyone else, disabled accounts included, as `member`.
6. **Posts**: a post shared with a team (`visibility = 'team'`, `audience_team_id` set) moves to
   that team with visibility `team`; dormant shares included. Every other post goes to the
   default team: `private` stays `private`; `unlisted` becomes `link` on deployed databases and
   `private` on local ones (links never served locally). The audience columns are dropped.
   Revision visibility values are renamed the same way; the revision audience snapshots
   (`audience_team_id`, `audience_team_name`) are kept as history.
7. **Media**: every `image_owners` row gets the default team.
8. **OAuth**: every `oauth_connections` row gets the default team. Tokens keep working; to act in
   another team, the user connects again.
9. **Preferences**: `post_preferences` becomes `team_post_preferences` in the default team:
   `new_posts_unlisted = true` is an override of `link` (local: `private`), `false` an override of
   `private`, so users who chose private keep it while v1 code still defaults to unlisted.
   `team_notification_preferences` starts empty (no row means on).
10. **Signup invitations**: `invites` gains `team_id` and `role`, required exactly for kind
    `signup`; every signup invitation gets the default team and `member`, and new ones are issued
    the same way. The signup-removal step folds them into `team_invites` (same token hash and
    expiry) and sends old `/signup` invitation links to `/join/{token}`; `invites` then keeps
    set-password links only. Done by `0011_invite_only` (both sequences): only unused, unrevoked
    signup invitations with an email move (expired ones too, so their links say expired), the
    newest per email, none where the team already has a live invitation for it; then every signup
    row, `invites.team_id`/`role` and `instance_settings.signup_open` are dropped and
    `invites.kind` allows only `set_password`.

New teams also default to `private`. SQLite rebuilds the affected tables with foreign keys
checked before commit. `post_search` stays in sync on Postgres.

Implemented as `0010_team_ownership` in both sequences. Until the domain steps replace v1 code,
`posts` speaks `link`. `posts`, `media` and search act in a team
(`posts.Actor`, `media.Owner`); web, settings and agents act in the installation team until
team pages and team-bound tokens. `identity` uses `admin`/`member` throughout (no `owner` translation), `/setup`
names the installation team (`store.CreateInstallationTeam`; id stays `default`), and accounts
join only their invitation's team, plus the installation team as `member` until team pages.

## Consequences

- Owner scoping becomes team scoping in `posts`, `media` and search: every read path needs an
  isolation row for another team's row and another member's private row, plus empty-owner and
  empty-team validation cases.
- The v1 surfaces (`posts.SetTeamAudience`, `GetTeamReadable`, `ListTeamArtifacts`,
  `TeamMembershipEndedTx`, `/teams`, `/teams/{id}/artifacts`, `/p/{id}/audience`, personal
  teams, `store.InsertPersonalTeam`) are replaced; until each is removed the 0036 to 0041 code
  keeps working as shipped.
- Agent contracts change (`link`, `team`, team-bound tokens): the arto-plugins skills need a
  matching release before the alias goes away.
- A post shared with a team in v1 leaves its author's default-team library for that team; MCP
  tokens bound to the default team no longer see it.
- Images migrate to the default team only, so a moved post's images are not in the other team's
  media library; their URLs keep working.
- Operators keep the coordinated restart for flag changes ([docs/teams.md](../teams.md)).

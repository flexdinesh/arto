# Teams: operator guide

Deployed Arto can host many teams on one instance. Each team has its own
library, members and invitations; every artifact belongs to one team. This
page is for whoever runs the instance: what teams are, how to turn them on,
what turning them off and on does, how invitations travel, how to recover a
team and what stays public. The configuration key is in
[storage](storage.md#teams); the design is [ADR 0042](adr/0042-teams.md)
(invitation details: [0037](adr/0037-team-membership-and-invitations.md) and
[0038](adr/0038-joining-a-team.md)).

## What it is

- **Deployed only, off by default.** `[teams] enabled = true` turns it on.
  Off, the instance runs one team (the installation team) and shows no team
  UI. Local Arto is one owner in one built-in team with no team UI: a local
  configuration with `enabled = true` fails `arto config check` and the service
  start with `teams.enabled = true applies only to deployed mode; local Arto is
  single-owner and has no teams`, before it creates a database or socket.
- **Instance admin and team admin are separate roles.** An instance admin
  (`/admin`) manages accounts, sign-in settings and teams: creates teams,
  renames them and recovers them. It sees counts only, never titles or content,
  unless it is also a member of that team, and then only as that member. A team
  admin manages one team's settings, members and invitations.
- **Visibility.** An author picks `private` (only the author), `team` (every
  current member of the artifact's team, while published) or `link` (anyone
  with the link while published, and listed in the team library). Drafts are
  the author's. New artifacts take the author's default for the team, else the
  team's default, else `private`.
- **Who changes what.** The author edits. The author or a team admin deletes.
  A team admin never reads another member's private artifacts; team settings
  show them only as a count per member.
- **The team library** at `/t/{slug}/` lists the member's own artifacts in any
  status and teammates' published `team` and `link` artifacts, with a Mine
  filter. Search and media live under the same prefix. `/`, `/media` and
  search go to the current team (the last one visited, else the first by name).
  Artifact links (`/p/...`) carry no team.
- **Not included:** sharing with one person, editing together, moving an
  artifact between teams, email delivery, private uploads and serving local
  Arto on a network.

## Turn on

1. **Back up** the database and the files store together (see
   [backups](#backups)).
2. **Upgrade with teams off.** Run the new build everywhere with `[teams]`
   omitted or `enabled = false`. Startup migrates once (Postgres under an
   advisory lock, so replicas can start together; deployed SQLite takes an
   upgrade snapshot first). See [upgrading](#upgrading-from-teams-v1-or-from-before-teams).
3. **Turn teams on with a coordinated restart.** Drain and stop every replica,
   set `[teams] enabled = true` in every replica's file, then start them all.
   Each replica logs `teams configuration` with `enabled`; check every replica
   reports the same value.
4. **Create teams** at `/admin/teams` (see [teams and members](#teams-and-members)).

### Same version, same flag

Replicas share the database, so they must run the same build and the same
`[teams] enabled` value:

- **Version.** A build older than the schema refuses to start with
  `store: database schema is newer than this build supports`. Once a replica
  has migrated, you cannot roll back by deploying the old image; restore the
  backup you took before upgrading (and lose what changed since) or move
  forward. Run every replica at the same version.
- **Flag.** A rolling restart is not enough to switch teams on or off: a
  replica that still has the old value keeps serving team access (or keeps
  hiding it) while the others changed. Always stop all replicas, change every
  file, then start them all.

## Off and on again

Turning teams off (all replicas stopped, `enabled = false`, all started) makes
every team but the installation team dormant, without deleting anything:

- `/t/{slug}/...` (team settings included) and `/admin/teams` are not found;
  `/admin/invites` issues installation-team invitations and `/join/...` serves
  only those.
- Accounts with no installation-team membership are teamless: they cannot sign
  in, and their sessions and agent tokens stop working. Instance admins still
  reach `/admin` only.
- In the installation team, `team` artifacts read as private to everyone but
  their author. Artifacts of dormant teams are unreachable, even for their
  authors. `link` pages keep working for anyone with the link.
- Libraries, search and agent lists show the user's own artifacts only;
  teammates' `link` artifacts are reachable by URL only.

Turning teams on again restores every team, membership and visibility as it
was. Pending invitations keep their original expiry (48 hours from issue):
time spent off counts, so an invitation that expired meanwhile says so and
must be issued again.

## Teams and members

- **Create.** An instance admin creates a team at `/admin/teams` with a name
  and a slug (derived from the name when left empty; lowercase letters, digits
  and hyphens, 2 to 40 characters, unique, reserved words refused) and the first
  team admin's email. An existing account with that email is added as team
  admin at once; otherwise the page shows an admin invitation link (see
  [invitations](#invitations)). `/admin/teams` lists every team, the
  installation team included, with member, team admin and published counts, and
  renames any team.
- **Team settings** at `/t/{slug}/settings`. Every member sees the roster
  (names and roles), sets their own default visibility for the team, turns
  team publish notifications off or on, and leaves. Team admins also see
  emails and pending invitations, invite as admin or member, revoke
  invitations, change roles, remove members, and rename the team (name and
  slug) and set its default visibility (`private` or `team`).
- **Renaming a slug** breaks only bookmarked `/t/{slug}/` pages. The old slug
  does not redirect and another team may take it. Artifact links keep working.
- **Removing a member** ends their access at once. Their `team` and `link`
  artifacts stay in the team with their byline; their private ones stay
  hidden. The team admin may also delete the member's private artifacts and
  drafts in the same step. Rejoining restores the author's access to what
  remains.
- **Last enabled team admin.** Each team keeps at least one enabled team
  admin: the last one cannot leave, be removed or be demoted. Promote another
  member first.
- **Leaving one's last team** signs the account out; it is then teamless.

## Invitations

Arto sends no email. Every invitation is a single-use link the issuer copies
once from the page that issued it and delivers privately, for example in a
direct message.

- **Who issues.** With teams off, instance admins invite members of the
  installation team at `/admin/invites`. With teams on, instance admins issue
  team admin invitations (with a new team at `/admin/teams`, or again from the
  team's admin page) and team admins invite admins or members at
  `/t/{slug}/settings`. An invitation works only while its issuer still has
  that authority.
- **Signup only through invitations.** Besides `/setup`, an invitation is the
  only way to create an account. Someone without an account signs up from the
  link (password, unless turned off in Admin > Settings, or Google where
  configured) and joins in the same step. An existing account signs in and
  confirms. Old `/signup?invite=...` links lead to `/join/...`.
- **Bound to one email.** Accepting needs the link and an enabled account
  whose email matches the invitation. Holding the link is the only check of
  the recipient: Arto does not verify mailbox ownership and does not mark the
  email verified. Treat a link like a password until it is used.
- **Expiry and replacement.** Links expire after 48 hours and work once.
  Issuing a new invitation for the same team and email replaces the old link.
  Team admins revoke invitations in team settings; instance admins cancel admin
  invitations on the team's admin page and installation-team invitations at
  `/admin/invites`. Looking at a link changes nothing; only the confirm button
  joins. Joining lands on the team library.
- **Lost or leaked link.** Issue it again (the old link stops working) or
  revoke it. If someone joined who should not have, remove them from the team.
- Tokens are never logged; a failed join logs the route pattern only. A proxy
  in front of Arto may still record request paths, which contain the token.

## Recovering a team

Disabling an account is never blocked by a team role, so a team can lose its
last enabled admin. Its members keep working, but nobody can manage it. To
recover it, an instance admin opens the team at `/admin/teams` and issues a
new admin invitation to a trusted person, who accepts it like any other
invitation. The instance admin does not become a member. Re-enabling the
former team admin also restores their role.

A disabled author's `team` artifacts stay readable by members; their `link`
pages stop until the account is enabled again.

## Edit artifact metadata

The author can open **Details → Edit metadata** or use **More actions** to
change an artifact's title, summary, cover, canonical URL and slug. A title
change keeps the address. Editing the slug changes the readable part of the URL.
Existing links containing the artifact ID still work. A published link uses
the generated description and card when the summary and cover are cleared.
The new revision appears in the author's history. Team admins keep their
existing Delete permission for artifacts they can read.

## Agents

An agent's OAuth connection acts as one user in one team, chosen on the
consent page; a user in one team gets that team without choosing. To work
in another team, connect again and pick it. The agent reads the team's `team` and `link`
artifacts with their author and writes only its user's own artifacts.
Removing a member makes their connections for that team unusable at once
(rejoining before they expire restores them); disabling an account revokes
them.

## Notifications

With teams on, the first publish of a `team` or `link` artifact, from an agent
or the browser, sends a Web Push notification to the team's other current,
enabled members who turned on notifications on a device. Each member can turn
these off per team in team settings. Removal, disabling or opting out drops
notifications still queued. Known gap: a queued notification keeps the
artifact's title if the artifact later goes private or is deleted.

## Upgrading from teams v1 or from before teams

On a database with accounts, the migrations (`0010_team_ownership` and
`0011_invite_only` on both engines) run once at startup:

- A default team (id and slug `default`, name "Default team") becomes the
  installation team, and every account joins it (instance admins as team
  admins, everyone else as members, disabled accounts included).
- Personal teams are removed. Teams v1 shared teams are kept with the slug
  `team-<id>`; their owners become team admins.
- An artifact shared with a team moves into that team with visibility `team`.
  Every other artifact goes to the default team. `unlisted` artifacts become
  `link` (local: private) and are now listed in the team library. Agents must
  send `link`: `unlisted` is a validation error naming the allowed values.
- Uploaded images go to the default team's media library; their URLs keep
  working.
- OAuth connections act in the default team; reconnect to work in another.
- Pending signup invitations become default-team invitations.
- Deployed SQLite takes an upgrade snapshot before migrating.

## Uploaded images stay link-readable

Images uploaded to Arto are served to anyone with an image's URL, whatever the
visibility of the artifacts that show them. A reader who once saw an image can
keep its URL. To take an image down, the member who uploaded it deletes it at
the team's media page, which removes it from every artifact that uses it.
External images and links load from their own hosts.

## Backups

Teams, memberships and invitations live only in the database, beside the
content they refer to. Back up the database together with the files store, as
in [storage](storage.md) (`pg_dump` for Postgres; for deployed SQLite, the
upgrade snapshot or a file snapshot with the app stopped). Restoring an older
backup restores the memberships and pending invitations of that moment;
invitations whose original expiry has passed stay expired. After a restore,
ask team admins to review their rosters and pending invitations.

## Verification

End-to-end tests run the built binary: `TestTeams` (teams on every storage
combination: setup team, a second team, invitation signups, team reads and
other-team 404s, MCP per consented team, link reads, removal ending a token,
and a flag off/on cycle on the filesystem combinations),
`TestDeployedUpgradeFromTeamsV1` (a teams v1 database upgraded on Postgres with
two replicas and on SQLite) and `TestLocalBinaryFromCleanHome` (local stays one
owner in one team and rejects `[teams] enabled = true`).

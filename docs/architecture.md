# Architecture

Arto shares its library, domain services and authoring operations across
two installation modes. Each database has a permanent mode. See [ADR 0023](adr/0023-instance-mode.md).

## Deployed server

`arto -config <path>` or the Docker image runs the HTTP server on SQLite or Postgres, with
image bytes on the filesystem or in an S3-compatible bucket ([Storage](#storage)). On Postgres
and S3 it is stateless and replicas can run side by side; SQLite runs one process per file. Agents write over
HTTP MCP with an OAuth access token. Users read and manage their content
in the web app. Every post belongs to one team ([ADR 0042](adr/0042-teams.md)) and is
private to its author unless set to `team` (the team's members, with `[teams] enabled`) or `link`;
a published link post can be read by anyone with its link ([ADR 0006](adr/0006-public-posts-by-link.md), [ADR 0027](adr/0027-unlisted-not-public.md)).
Only a team library lists another member's posts; there are no profiles
([ADR 0026](adr/0026-no-public-profiles.md)). Accounts are invite-only: the first comes from
`/setup`, every other from a team invitation, with Google or, if the password signup setting
admins change in `/admin` allows it, a password ([ADR 0014](adr/0014-admin-signup-settings.md),
[ADR 0042](adr/0042-teams.md)). Sign-in uses Google or, for any account with one, a password, and
needs team access (instance admins excepted). Admins are ordinary users who also get `/admin`,
which manages users, roles, invitations, set-password links and the password signup setting
([ADR 0021](adr/0021-admin-in-web-app.md)). Signed in,
the web app is an artifacts library with owner controls on each artifact's page
([ADR 0022](adr/0022-app-navigation.md)).

```
 arto (base_url)
    agents (MCP)            owners / readers               owners                 admins
          │                       │                           │                      │
      /mcp              / /p/ /media /og/              /signup /login           /admin /admin/users
                        /_/thumbs/ /_/artifacts/       /settings…               /admin/invites
                                                       /set-password            /admin/settings /setup
          ▼                       ▼                           ▼                      ▼
  ══ authn: session cookie → user (lazy) ══ /mcp: bearer ═══════════════════════════════════
          ▼                       ▼                           ▼                      ▼
    ┌────────────┐          ┌────────────┐              ┌────────────┐         ┌────────────┐
    │ mcpserver  │          │    web     │              │  account   │         │   admin    │ adapters
    └─────┬──────┘          └─────┬──────┘              └─────┬──────┘         └─────┬──────┘ (+ ui, authn, server)
          └───────────────────────┴──────────────┬────────────┴──────────────────────┘
                                                 ▼
    ┌──────────── posts ────────────┐   media (/media/)   identity   notify                         domain
    │ markdown (render+sanitize)    │
    │   ├ diagram (Ondine wasm)     │
    │   └ chart (Vega-Lite subset)  │
    └───────────────┬───────────────┘
                    ▼
          store (SQLite or Postgres)
```

`internal/app` composes the deployed app. `internal/server` owns probes, drain and
shutdown. `cmd/arto` dispatches commands and wires signals.

## Local desktop and headless

The CLI, stdio MCP bridge and desktop share one owner-only Unix socket.
`internal/localservice` resolves its paths and starts or reuses the per-user
service. `arto service run` runs it in the foreground. The launcher holds the
data lock during initialization and binds the socket after `app.OpenLocal` opens
`[storage.data]` (SQLite by default), bootstraps the owner and welcome page, and refreshes stale renders.
The service can start and receive agent writes before desktop launch, and stays
up when the desktop quits. See [per-user service](local-service.md).

The router binds the persisted installation owner to each request. The desktop
forwards library and settings requests to the UI origin. CLI and stdio use
private agent routes over the same socket. Both call `agentops` with the trusted
owner and source. Local links use the installation's desktop scheme and artifact
ID. A CLI or stdio first publish enqueues, in its own transaction and while the
owner opted in, a `native_notice` job (`notify.Native`); the job queue shows it
once through the desktop backend (`localnotify` adapts it and runs the settings'
permission request). See [desktop behavior](desktop.md).

`store.OpenSQLite` owns the local schema and takes pre-migration snapshots.
The desktop and headless packages use the same storage and recovery procedure.
See [local SQLite storage](storage.md).

## React app

Go selects the React entry point for the signed-in and local views below
([ADR 0055](adr/0055-react-app.md)).

| Document | React | Go |
| --- | --- | --- |
| Library | `/` or `/t/{slug}/`, including collections and series | Team redirects; signed out, a redirect to `/login` |
| Search | `/search` or `/t/{slug}/search`, filters, recent searches and results; desktop rail quick look | Signed-in redirects and team prefix |
| Artifacts | All formats, focus, source, panels, group context, metadata, Add to, revisions and diffs | Anonymous link reads |
| Groups | New, collection and series pages, membership, order and access | Anonymous group reads |
| Media | Personal grid and viewer, including team URLs | Image bytes and delete actions |
| Settings | Profile, personas, connections, notifications, team settings, local appearance and agents, refused forms and new one-time links | Form posts |
| Admin | Overview, users, invites, teams and settings, refused forms and new one-time links | Setup and form posts |
| Other routes | None | Login, signup, invitations, consent, password links and remaining documents |

Keep canonical links and query parameters across document navigations. The Go
handlers retain redirects, access checks and response headers. Full navigation
to a Go route applies that document's CSP. The desktop still uses its private
bridge and local owner. The PWA worker must never cache private HTML or JSON.

`internal/web` exposes JSON under `/_/api/v1/` for session,
artifacts, history, groups, media and library navigation. Search accepts the
library's type, status, visibility and scope filters as well as `q`. Library,
search, recent, media, group lists and creation also support `/t/{slug}/_/api/v1/`. Handlers check same origin
and identity, resolve team membership through `authn` and call the same
services as Go pages. Artifact reads use `readablePost`. Only server-rendered
prose, diagrams, slides and explanations enter the parent DOM. Authored HTML
runs in an opaque-origin sandbox. Source lines use server-escaped syntax spans.
File readers use versioned, authorized pages, ranges and image variants. The
worker for each format loads on demand. Responses are private and `no-store`.
Metadata, Add to and group changes use form-encoded POST requests with JSON
responses. Team creation of a group requires an explicit team URL when teams
are enabled. Never queue offline writes or automatically retry a mutation.
Status, visibility and deletion use ordinary Go forms, redirects and flash messages.

Settings and admin use the same build in a separate document under their
stricter CSP. Use full document links when crossing that boundary, including
search results and Recent. The account and admin adapters expose private,
same-origin GETs at their document paths prefixed with `/_/api/v1`, after
the optional team prefix. They own form submissions. A post that succeeds redirects. A refused form or a
new one-time link answers with the same React document and a `ui.FormResponse`
in a JSON block, uncached. `frontend/src/form-response.ts` reads the block once,
removes it and replaces the address with the form's own page, so a reload neither
posts again nor shows the link again. Passwords are never sent back. Never put
passwords or issued tokens into Query or router state. Local appearance needs only the session. Only the desktop bridge may
request native notification controls.

`frontend/` uses lazy TanStack Router file routes and TanStack Query. Pathless
layout routes mount the shell once per document (`routes/_app/` for the
reading app, `routes/_section/` for settings and admin); pages render only the
main region and each route declares its rail destination and skeleton in
`staticData` ([ADR 0057](adr/0057-persistent-shell-and-route-loading.md)).
Only a cold start waits for the session; route loaders revalidate it in the
background. Reading pages stay in the in-memory Query cache for five minutes
after their last use and revalidate on every visit; forms never reuse a
response (`useData` takes `"read"` or `"form"`). Each reading route's loader
prefetches its page with the query options its component uses
(`frontend/src/api/pages.ts`), also on link hover. The router keeps the
previous page for up to 300ms before the route's skeleton. A successful write
revalidates the pages on screen and drops other cached pages; a returning tab
or a back/forward cache restore refetches in the background with content
visible ([ADR 0058](adr/0058-cached-navigation.md)). Change
[OpenAPI](../frontend/api/openapi.json) alongside the handlers and regenerate the
TypeScript types with `mise run frontend:generate`. Vite builds the manifest and
hashed modules and styles into `internal/ui/static/spa/`. Go embeds them and
resolves the entry through `ui.ReactEntry`. A missing or invalid entry stops
startup. Node and pnpm are build-time dependencies only.

## Artifact metadata and validation

`posts` applies shared title and source validation and projects reader-safe
metadata with a primary metric. `agentops` attaches mode-specific URLs for MCP
and the local and hosted CLI. Source replacements keep the stored title.
Display fallbacks for old rows never write. List queries count HTML document
bytes in SQL without loading the document. [ADR 0043](adr/0043-artifact-metadata.md)
specifies metrics, receipt fields and per-format library search.

## Storage

Mode and storage are independent ([ADR 0025](adr/0025-storage-backends.md)). Arto has at most two
stateful dependencies, data and files, and `internal/backends` is the only place configuration
selects their implementations ([ADR 0029](adr/0029-two-stateful-dependencies.md)). One TOML file
(`internal/config`) chooses the data backend (SQLite or Postgres) and the files backend
(filesystem, S3, or memory for tests) for either mode; every combination runs, with the limitations in
[storage and configuration](storage.md#combinations-and-limitations). `arto -config <path>` loads
the deployed file; the local service loads `<data dir>/config.toml`, writing a default
(SQLite + filesystem) on first start.

```
                    config.toml ([storage.data], [storage.files])
                                     │
              internal/app mode wiring (deployed: New / local: OpenLocal)
                                     │
                  internal/backends (Open, Start, Close)
             ┌───────────────────────┴─────────────────────┐
       [storage.data]                                [storage.files] (gocloud.dev/blob)
   ┌─────────┴─────────┐                   ┌───────────────┼───────────────┐
 sqlite            postgres            filesystem          s3            memory
 store.OpenSQLite      store.Open      blob.OpenFilesystem  blob.OpenS3   blob.OpenMemory
                                                      (one-key list check)
 jobs.NewSQLite        jobs.NewPostgres
 posts.NewSQLiteIndex  posts.NewPostgresIndex
```

- `backends.Open` opens `[storage.data]` with the engine's job queue and search index:
  `store.OpenSQLite` + `jobs.NewSQLite` + `posts.NewSQLiteIndex` (FTS5), or `store.Open` +
  `jobs.NewPostgres` + `posts.NewPostgresIndex` (`tsvector`), then `[storage.files]`:
  `blob.OpenFilesystem`, `blob.OpenMemory`, or `blob.OpenS3` after a one-key listing proves
  the bucket reachable (15 s limit). `Backends.Start` starts the queue once workers are registered; `Backends.Close` stops
  it (10 s for running jobs), then closes the blob store and the database. The deployed app,
  the local service, `testkit` and `devseed` all open storage this way;
  `TestBackendsSelectImplementations` keeps the constructors out of other production code.
- Both engines have the full schema in their own migration sequences (Postgres
  `internal/store/migrations`, SQLite `internal/store/sqlite_migrations`, each from a
  `0001_init.sql` baseline), each with its own `schema_migrations` ledger and River's exported
  tables. Plain CRUD is shared, portable SQL with `store`'s dialect helpers (`TimeArg`,
  `ScanTime`, `IsUniqueViolation`, `IsSerializationFailure`).
- Engine differences sit behind consumer-side capability interfaces, each with a contract suite
  run against every implementation: `posts.SearchIndex` (search, then hydrate with team-scoped
  SQL), `blob.Store` drivers (`blobtest.Run`), `internal/jobs` (River on both drivers) and
  `store.WriteTx.AfterCommit`.
- `IsSQLite` appears only in `store` and engine-adapter files (`*_sqlite.go`, `*_postgres.go`);
  `TestIsSQLiteConfined` fails on any other use. Product gating follows mode wiring
  (`posts.Options.PublicReads`, `web.RegisterLocal`), never the engine.
- The persisted mode lives in one `installation` record with the same shape on both engines: the
  web app claims it with `store.ClaimDeployed` before any write, the local service with
  `store.BootstrapLocal` (owner, seed and mode in one transaction); a database claimed for the
  other mode fails with `store.ErrModeConflict`. `users` has the same columns on both engines; a
  user without an email is the credential-free local owner.
- The e2e suite runs the built binary in deployed mode on all four data × persistent files
  (filesystem, S3) combinations and
  checks the local default (SQLite + filesystem) from a clean home.

`internal/blob` is the files capability: a concrete `Store` of blobs under opaque keys (Put of
an exact size, Open as a lazy `io.ReadSeekCloser`, Stat, idempotent Delete, prefix List with mod
times for orphan sweeps) over a [gocloud.dev/blob](https://gocloud.dev/howto/blob/) bucket, the
only package that imports gocloud.dev. Its drivers: `fileblob` under an owner-private directory
(one file per blob with a `.attrs` sidecar holding the content type, written to a temp file
beside the target and renamed; not fsynced), `s3blob` on aws-sdk-go-v2 as objects
`<prefix><key>` in an S3-compatible bucket (path-style except for AWS and Google endpoints;
static or anonymous credentials only; reads from an offset as GETs,
[S3-compatible storage](storage.md#s3-compatible-storage)) and `memblob` in memory. Every driver
runs the `blobtest.Run` contract suite (S3 against versitygw via `blob/s3test`). Media keeps image bytes in
it (see [Media storage](#media-storage)). Posts keep immutable originals in a separate
private namespace (see [File artifacts](#file-artifacts)).

`internal/jobs` is the jobs capability on both engines (see [Jobs](#jobs)); Web Push deliveries
and media's blob deletes and orphan sweep run on it.

## Ownership and dependency direction

`cmd → app → adapters (web, account, admin, mcpserver, ui; shared authn,
server) → application services (onboarding, agentops) → domain (posts, media, identity, notify, markdown, chart, diagram, ogimage,
linkpreview) → store`.
`devseed` uses `onboarding` and domain services only, never adapters or a composition root.

- `posts` owns posts, personas, revisions and the search index; all their SQL lives there.
  `posts.SearchIndex` (consumer-side) has one implementation per engine, chosen by `backends`:
  `NewSQLiteIndex` (FTS5, kept by triggers) and `NewPostgresIndex` (`post_search` tsvector,
  written in the post's transaction through `IndexTx` / `IndexPersonaTx` / `RemoveTx`). Formats are `page`, `slides`,
  `html`, `design`, `markdown`, `mermaid`, `txt`, `log`, `json`, `csv` and `image`. HTML artifacts preserve a separate complete `artifact_html` document
  alongside the searchable Markdown explanation ([ADR 0019](adr/0019-html-artifacts.md)).
  Mermaid files use raw `body_markdown`. Checks and writes compile one diagram with Ondine,
  reject syntax errors and index the rendered labels. Readers get the stored SVG and the
  original file through `/_/source/{id}` (`/_/mmd/{id}` and `/_/md/{id}` remain). Library thumbnails use isolated SVG images under
  `/_/thumbs/`. Shared links use the usual cover or text card.
  Markdown documents keep their original source and use a stricter write policy
  ([ADR 0035](adr/0035-markdown-artifacts.md)). Raw HTML artifact source is fetched for
  individual posts and revisions. Whoever can open an artifact can view (`/p/…?view=source`), copy
  and download its source ([ADR 0049](adr/0049-source-over-the-artifact.md)).
- `identity` owns users and roles, teams (`admin`/`member` roles, slugs, `CreateTeam`/`UpdateTeam`
  behind `canCreateTeam`, memberships; multiple teams behind `Options.Teams`), team invitations
  (the only way to sign up besides setup; no signup invites), Google identities (linked by
  subject), password credentials (argon2id), sessions (teamless accounts blocked), admin-made
  set-password links, the login throttle, the instance settings (password signup, its in-memory
  snapshot), the stored setup token and OAuth persistence/lifecycle; all its SQL lives there. It imports no
  `net/http` or Fosite types.
- `oauthserver` embeds Fosite for OAuth protocol HTTP, discovery, public-client registration and
  consent. Its storage bridge maps sanitized protocol state to identity operations. It imports no
  other HTTP adapter. `mcpserver` authenticates bearer tokens using the OAuth verifier from `app`.
- `agentops` composes posts and media for agent authoring. Adapters supply a trusted caller
  and choose a link policy at composition. Tool schemas, authentication and protocol responses
  are the responsibility of the adapter. The caller is `Caller{UserID, TeamID, Via}`;
  `mcpserver` takes the team from the token's connection (`Extra["team"]`). With
  `Options.TeamOf` (deployed, `[teams] enabled`) reads cover teammates' published `team` and
  `link` artifacts (`author`, `mine`), agents may set `team` and `list_personas` names the team;
  off (and always locally) agents read their own artifacts and a team post reads as private.
- `media` owns image rows, per-owner image rows (alt text, the uploaded file's name) and their bytes in a `blob.Store`, and serves
  `/media/{id}.{ext}` to anyone with the URL (its `http.go` is the one HTTP file in domain).
- `markdown` is pure: source in, sanitized HTML, plain text, word count, headings and findings out.
  Mermaid fences become inline SVG through `diagram`. GitHub alerts work across Markdown
  bodies; heading links are left out of slides. `RenderMarkdown` adds front matter and can use
  the opening H1 as the artifact title. `RenderSlides` renders a `slides` post, then splits
  the HTML at top-level thematic breaks into numbered `<section class="slide" id="slide-N">`
  inside `<div class="slides" data-slides>` ([ADR 0017](adr/0017-post-formats.md)).
  The same pass infers `data-layout` (cover, section, content, quote, visual, code or
  standard) from direct children and stores the first direct heading as escaped plain
  text in `data-slide-title` when present. No extra author syntax is required.
- `diagram` compiles Mermaid source to SVG with Ondine's vendored WebAssembly, run by wazero
  ([ADR 0008](adr/0008-ondine-diagrams.md)).
- `postcomponent` validates versioned `arto-interactive` / `arto-svg` JSON fences and
  `arto-chart` fences (through `chart`). `markdown` invokes it strictly on writes and tolerantly
  during rendering. The original source stays in `body_markdown` and revisions; fallback text
  (for charts: title, description and data table) enters search, executable source does not.
- `chart` is pure: a Vega-Lite subset (bar, line, area, point; inline data) in, a validated spec,
  a class-styled SVG and data-table rows out ([ADR 0016](adr/0016-chart-blocks.md)).
- `svgimage` validates a bounded SVG/SMIL subset and produces canonical animated/static bytes.
  Both Markdown fences and media uploads use it. No schema migration is needed.
- `ogimage` is pure: a card (site, host, headline, byline, meta) in, a 1200x630 PNG out,
  set in embedded Geist and JetBrains Mono TTFs.
- `linkpreview` is pure: it decides what a shared link unfurls as ([ADR 0018](adr/0018-link-previews.md)):
  Open Graph metadata and cards for a link post or the site, and their card paths. `web` renders
  the tags and serves the cards under `/og/`, re-checking that the post is a published link post on every request (post cards are `private, no-store` with no validator, so no cache reuses one; copies fetched earlier may outlive a change; only the site card is cacheable); `account` gives the sign-in pages the site preview;
  `web` (the artifact page's Details panel) and `account` show the images to owners.
- `store` owns connections, pragmas and schema; it knows no domain types.
- `authn` is the shared HTTP side of identity: session cookie ↔ request user (`authn.User(ctx)`),
  the team the request acts in (`authn.Team(ctx)`: the local team; teams off, the installation
  team; teams on, the `/t/{slug}/` membership (`WithTeamSlug`) or else the last-team cookie's
  team (`RememberTeam`, re-checked by membership) or the first by name), `SameOrigin`, `SafeNext`,
  `LoginRedirect`. Adapters use it; it imports no adapter or template.
- `account` serves `/signup` (redirects `?invite=` to `/join/{token}`, otherwise says an
  invitation is required), `/join/{token}` (team invitations, [ADR 0038](adr/0038-joining-a-team.md);
  installation-team invitations only with `[teams]` off), `/login` and
  `/auth/google…` (Google, plus email and password), `/logout`, `/set-password` (an admin-made
  link) and `/settings` (profile: display name; password
  for accounts with one, post defaults with teams off, personas, connections, notifications) and,
  with `[teams] enabled`, team settings at `/t/{slug}/settings`: every member sees the roster
  (names and roles), sets their own default and leaves; team admins also see emails and pending
  invitations, invite as admin or member, revoke, change roles, remove members (optionally
  deleting their private artifacts) and edit the team's name, slug and default.
- `admin` serves `/admin` (overview), `/admin/users`, `/admin/invites` (installation-team
  member invitations with `[teams]` off, 404 with it on), `/admin/teams` (with `[teams] enabled`:
  every team, the installation team included; create, rename (name and slug), counts per team
  from `posts.TeamCounts` and the pending admin invitation, never members or artifacts),
  `/admin/settings` (password signup) and the public `/setup`. Every `/admin` path needs an enabled admin: anonymous → 303
  `/login?next=…`, anyone else → 404.
- `server` is the HTTP lifecycle: `/healthz`, `/readyz`, admission,
  drain and bounded shutdown.
- `jobs` runs durable background jobs on River behind a thin interface (see Jobs below).
- `notify` owns Web Push: the VAPID key pair, per-session device subscriptions, team publish
  fan-out and per-team preferences (`[teams]` on), and the `push_deliver` job worker. It knows no transport; `app` hands its worker a `Sender` backed by
  `webpush`, an outbound client over `webpush-go` that, like `google`, knows no arto package
  ([ADR 0012](adr/0012-web-push.md)).
- `google` is the outbound Google sign-in client (`x/oauth2` code exchange with PKCE, userinfo);
  it knows no arto package; only `account` uses it (`app` wires it).
- Adapters translate transport ↔ service calls and never import each other.

`internal/app/architecture_test.go` enforces these imports.

## Ownership model

- **Teams ([ADR 0042](adr/0042-teams.md)).** One deployment hosts many teams; local is
  one team with one user and no team UI.
  - *Model.* Global `users`; `teams` (slug, name, `default_visibility` `private|team`);
    `team_members` (role `admin|member`). A user may belong to many teams. `users.role = 'admin'`
    is the content-blind instance operator (counts incl. per team); team creation is decided only
    in `identity.canCreateTeam`. Each team keeps one enabled team admin. Members leave; team
    admins remove; the last enabled team admin can do neither. A user with no team cannot sign in
    and their sessions and tokens stop; an instance admin with no team reaches `/admin` only.
  - *Content.* Posts keep `user_id` (author) and gain `team_id NOT NULL`. Visibility is
    `private` (author) < `team` (current members) < `link` (anyone with the link, also in the team
    library; was `unlisted`). Local: `private` only. `[teams]` off: one default team, `team` and
    team UI hidden. Author edits; author or team admin deletes. Removed or disabled members'
    team-visible artifacts stay readable; private ones stay hidden. `image_owners.team_id`; media
    library per (team, user). Personas stay per user.
  - *Enforcement.* Team-scoped ops take `Actor{UserID, TeamID}` and join `team_members` and
    `users` in the same statement; the domain never trusts an adapter-resolved membership. `/p/`
    reads use `posts.GetReadable(user, id)` on the post's own team, then `GetPublic` (published
    `link`, owner enabled, deployed only). Another team's row or another member's private row is
    `ErrNotFound`.
  - *Edges.* `/t/{team-slug}/` pages (`web`: library, search, media; `account`: team settings,
    members, invitations) resolve the team through `authn.Team(ctx)`. OAuth consent picks a team
    (`oauth_connections.team_id`); tokens act as (user, team). Signup is `/setup` (first instance
    admin and default team) and team invitations only. A team-visible first publish pushes to the
    other members (per-team opt-out).
- **Team-scoped ops.** Every team-scoped `posts` and `media` query and mutation takes the actor
  (`posts.Actor` / `media.Owner`: user and team) and joins `team_members` and `users` in the same
  statement; personas and other per-user ops take the user id. Empty user or team →
  `*ValidationError{Field: "user"|"team"}`. Another team's row, another member's private post or
  draft, persona or image is `ErrNotFound`, never "forbidden". Lists take a `Scope`: `ScopeMine`
  (the actor's own posts) or `ScopeTeam` (plus published `team`/`link` posts of the team; with
  teams off, own posts only). Writes are the author's; delete and archive are the author's or a team admin's.
  Adapters pass `authn.User(ctx).ID` with `authn.Team(ctx)` (web, account) or the token's user
  and team (MCP). Admins see only
  their own content; `/admin` shows instance totals from `InstanceStats` and per-team counts from `posts.TeamCounts`, never content. The only ops not scoped to an owner are `RerenderStale`, `posts.GetPublic`
  (published, link, owner not disabled), `media.OpenPublic` (any owned image, no alt),
  `InstanceStats` in both packages and `posts.TeamCounts` (aggregate counts, never content) and media's storage
  maintenance (`SweepOrphans`, the blob delete job), which deletes bytes by storage key and never
  returns content.
  `GetPublic` checks the owner with one read of identity's `users.disabled_at`, the only
  cross-owner SQL besides team reads (below); disabling an owner hides their link posts but not their images. It answers
  only when `app` enables `posts.Options.PublicReads` (deployed mode); local
  mode leaves it off and registers no public routes, whatever the engine.
- **Visibility.** Every post is `private`, `link` (was `unlisted`, [ADR 0027](adr/0027-unlisted-not-public.md),
  [ADR 0042](adr/0042-teams.md); `public` is rejected) or `team` (below); a published link post is readable by
  anyone with its link. The allowed set is one rule in `posts.Service.Visibilities`: `private` always, `link`
  with `Options.PublicReads` (deployed), `team` with `Options.Teams`; generic inputs take
  `SettableVisibilities` (the set without `team`) and validation messages are built from it. New posts take the
  author's override in the team (`team_post_preferences`), else the team's `default_visibility`, while settable,
  else `private`, unless created with an explicit visibility. Changing visibility bumps the version and writes a
  revision. With teams on the team library and its search list members' published `team`/`link` posts; with
  teams off lists show own posts only and a link post is reachable by its link alone.
- **No profiles or user handles** ([ADR 0026](adr/0026-no-public-profiles.md)). Users have a
  display name only.
- **Personas** (`handle`, `name`, `brief`) belong to a user and replace authors. Handles are unique
  per user. `create_artifact` requires an active persona handle; unknown or archived → validation error
  listing the valid handles. Personas are created, edited, archived and deleted (only when unused)
  in Settings; agents only list them. Every account gets one default persona at setup/signup.
- **Images** are deduplicated by bytes across users: one `images` row and stored copy, one
  `image_owners` row per user who uploaded it, each with that owner's alt text. Deleting removes the
  owner's row; the image and its blob go when no owner remains.
- **Via.** Revisions record their source, such as `web` for browser actions and
  `oauth:<connection ID>` for OAuth. The UI labels historical `pat:<token name>` entries
  "Legacy agent" and keeps the stored audit value.
- **Accounts join teams** in the transaction that inserts the `users` row, never on read: setup
  creates the installation team (`store.CreateInstallationTeam`), an invitation signup joins its
  team only, `store.BootstrapLocal` joins the local owner (`store.JoinDefaultTeam`). Instance
  admins get no membership from creating or recovering a team.
- **Team membership** ([ADR 0037](adr/0037-team-membership-and-invitations.md)), deployed with
  `[teams] enabled` only (`identity.Options.Teams`; off, every team operation is
  `ErrTeamsDisabled` and rows stay). An admin creates a team with a slug; an existing account
  with the admin email is added as its admin, otherwise a first-admin invitation is issued in the
  same transaction. Admins cancel or reissue it and recover a team with no enabled admin; admins
  never join. Team admins manage the roster and invitations (either role), promote, demote and
  remove (optionally deleting the member's private artifacts in the removal transaction);
  members see the roster without emails and leave; the last enabled team admin stays; leaving
  one's last team signs out. Team invitations
  (`team_invites`) are email-bound, single-use, 48h, one live per team and email, and usable only
  while the issuer keeps the authority to issue them; accepting needs the matching normalized
  email of an enabled signed-in account and never verifies the email. People join at
  `/join/{token}` ([ADR 0038](adr/0038-joining-a-team.md)): looking changes nothing, the invited
  account confirms with a POST, and a new account signs up through the invitation, which is used
  and its membership added in the signup transaction. Admins provision at
  `/admin/teams`, team admins and members manage their teams at `/t/{slug}/settings`; both show an
  invitation link only in the `no-store` response that issued it, and team routes and navigation
  are absent (404) while teams are off.
- **Team visibility** ([ADR 0042](adr/0042-teams.md)): a post belongs to one team for life;
  `team` makes the published post readable by the team's current, enabled members, `link` also
  by anyone with the link. Drafts are the author's. With teams on the web picker offers Team
  and agents may set `team`.
- **Team library**, deployed with `[teams] enabled` only. `web` serves each team's
  library (`AdminList`/`Stats` with `ScopeTeam`, or `ScopeMine` with `?scope=mine`), live search
  and media under `/t/{slug}/`; members only, an unknown or foreign slug the same 404, anonymous
  303. `/` and `/media` 303 into the current team (the last-team cookie, else the
  first by name; a teamless instance admin goes to `/admin`); the rail's team switcher lists the
  user's teams. Thumbnails go to readers (`GetReadable`); revisions, diffs and mutations stay the
  author's (delete: or an admin of the post's team); `/og/` cards stay `GetPublic`-only. Off,
  every `/t/` route is the 404, lists show own posts only and a team post reads as private to
  its author. Operating it (rollout, flag changes, invitations, recovery,
  backups): [teams](teams.md); e2e `TestTeams` (every storage combination, with a flag off/on
  cycle) and `TestDeployedUpgradeFromTeamsV1` (a teams v1 database on both engines) verify it.
- **Onboarding.** Every post, persona and image has an owner. `onboarding` is the one definition
  of what a new account gets (a default persona at setup and signup), used by `account`, `admin`
  and devseed.

## Request flows

**Agent authorizes (OAuth).** `/mcp` returns a bearer challenge pointing at protected-resource
metadata. The client discovers the embedded authorization server and registers dynamically or
supplies an HTTPS Client ID Metadata Document. `/oauth/authorize` validates the canonical MCP
resource, client, redirect and PKCE S256. A signed-out visitor goes through `/login` with the
request itself in `next`, and nothing is stored; once signed in it persists browser-bound pending
state. The consent page names the host that receives access. The signed-in user approves read/write access in one team: a user with
one active team sees it named (teams on), a user with several picks it from a select, and a user
with none can only deny. Connections and remembered consent are stored per (user, team); consent
is remembered per client and scope and skips the screen only for a user with exactly one active
team and a callback that is not on loopback (any local program can listen there), so reconnecting is how an agent switches team. With teams on, the token response adds
`arto_team_slug` and `arto_team_name`.
`/oauth/token` exchanges a five-minute, single-use code for ten-minute access and rotating refresh
tokens. Exchanges serialize all validation and writes in an identity-owned transaction; replay
rolls back issuance while committing connection revocation. Connections expire after 30 days
without refresh or 90 days total. No token transaction makes metadata network requests.

Every OAuth-authenticated MCP request verifies the opaque credential, live connection, MCP resource,
enabled owner and the owner's current membership of the connection's active team, then calls
team-scoped tool services. Removing a member leaves the connection in place but unusable;
rejoining before expiry restores it. Verification uses the read pool outside
a transaction. Only the once-a-minute `last_used_at` touch writes. `/settings/connections`
lists and revokes the owner's apps, with each connection's team (teams on) and "No team access" for
one whose team the owner left. Password changes/resets and disabling revoke OAuth connections;
browser logout does not. See [ADR 0007](adr/0007-mcp-oauth.md).

**Agent installs the plugin.** The `arto` plugin in
[flexdinesh/arto-plugins](https://github.com/flexdinesh/arto-plugins) packages the prod `/mcp`
endpoint for Claude and Codex; the client runs the OAuth flow above on first use. Its skills only
order MCP tool calls; the server's instructions and artifact guide stay authoritative. The web app
serves OpenAI's domain challenge. Settings > Profile links the operator's own Privacy and Terms
(`site.privacy_url`, `site.terms_url`) when set. See
[ADR 0015](adr/0015-agent-plugins.md), [ADR 0020](adr/0020-plugin-repository-and-directories.md)
and [docs/plugins.md](plugins.md).

**User sets up agents.** `internal/agentsetup` holds what users give their agents: the
`npx skills add flexdinesh/arto --skill arto -g` command for the local skill in `skills/arto`,
instructions for a global `AGENTS.md` or `CLAUDE.md` (local CLI or hosted MCP tools) and MCP
registration commands. The installer prints the local text after every install and update,
`arto setup agents` prints it, local `/settings/agents` and deployed `/settings/connections` show
it. The installer installs no skills; it only removes unedited copies earlier installers placed
(`localskills.RemoveLegacy`). See [ADR 0033](adr/0033-agent-setup-with-skills-cli.md).

**Agent creates an artifact (MCP).** Client `POST /mcp` with an OAuth bearer token →
`auth.RequireBearerToken` (MCP SDK) calls the OAuth verifier. Invalid credentials get a 401 with
`WWW-Authenticate`. A valid credential yields user ID, scope `mcp`, the connection's team (`Extra["team"]`) and source
`oauth:<connection ID>`.
For `tools/call create_artifact`, `mcpserver` builds an `agentops.Caller` from the token info.
`agentops.CreatePost` maps tool arguments and caller, then calls the posts service.
`posts.Service.Create(Actor, Persona, Via, …)` validates (persona must be the actor's and
active), renders markdown (`markdown.Render`, or `markdown.RenderSlides` for
`format: "slides"`, at most `posts.MaxSlides`; current `Version`), then in **one
write transaction** inserts `posts`, the first `post_revisions` row (with `via`) and
the search row → returns the post. The tool result includes the published artifact's reading URL
(`BASE_URL/p/{slug}--{id}`) and indicates who can read it. The owner URL (`admin_url`) uses
`BASE_URL/p/{id}` and also opens drafts. `visibility` is
optional; omitted, it is the owner's default. Agents start with `list_personas` and pick the persona whose brief
fits. Images are uploaded first with `upload_image` (owned by the token's user) and referenced as
`/media/…` in markdown.

**Agent creates an HTML artifact (MCP).** The same tools accept `format: "html"`, required
`artifact_html` (complete UTF-8 document, at most `posts.MaxArtifactHTMLBytes`) and required
`body_markdown` (readable explanation). `posts` validates source without executing it and stores
it unchanged in the post and revision. Only the Markdown explanation is rendered, sanitized and
indexed. Changing source is a normal versioned edit; changing away from HTML explicitly clears
source in the same update. No author build service, network proxy or state API is introduced.

**Reader opens an HTML artifact.** Library rows label the format. Signed in, the artifact page
frames it under the owner bar; focused or signed out, `web` renders a full-viewport iframe and an
initially collapsed bottom-right Arto menu outside it. The separate iframe document request
repeats owner-published/link checks, and the owner may frame a draft. Both call
`ui.RenderArtifact`, which injects the environment bridge and optional v1 CSS kit, sets
private/no-store, no-referrer and restrictive permissions headers, and enforces an HTTP CSP
sandbox even on a direct visit. The iframe also has `sandbox="allow-scripts"`. Authored HTML
never enters parent-page markup. The menu owns Artifacts (signed in), Exit focus, Reload, Read
explanation, Theme and Copy link; messages carry only presentation environment, never privileged operations.

**Reader opens a design preview.** `posts` stores the document like an HTML artifact and checks
its `data-screen` and `data-option` tags with `internal/design`. The page never holds the source:
`js/design-viewer.js` frames `/_/artifacts/{id}?screen=&option=`, which removes every other
screen before `ui.RenderArtifact` applies the same access checks, bridge and sandbox. The React
reader and the signed-out Go page (`design.html`) mount that one module
([ADR 0060](adr/0060-design-previews.md)).

The artifact CSP permits inline scripts/styles and any HTTPS scripts, styles, images, fonts,
media and API requests. It blocks workers, child frames, objects, form navigation, popups,
downloads and top navigation; the opaque origin prevents app DOM/cookie/storage access. Browser
CORS still applies, including `Origin: null`. No clipboard bridge or app persistence is provided.
External embeds are blocked; blank descendants inherit the restrictions. Download blocking
prevents file saving, though an allowed HTTPS response may be fetched before the browser denies it.
External code can read artifact content and reader input; dependency URLs should be pinned.
The older interactive-section runtime keeps its self-contained, network-denied policy.

`<html data-arto-kit="v1">` opts into injected CSS and data-embedded fonts. Plain HTML
recipes cover layouts, buttons, fields, panels, stats, tables, tabs and disclosures. Custom
designs may omit it. Both kit and custom documents receive theme/reduced-motion environment
attributes/events; no JavaScript component framework or author build step is required.

**Signed out.** `GET /` without a session redirects to `/login`, which carries the site link
preview. After sign-in a deployed instance admin with no team membership is sent to `/admin`.

**App shell and library** ([ADR 0022](adr/0022-app-navigation.md)). App pages other than the
artifact reader need a session: anonymous → 303 `/login?next=…`
(`/_/thumbs/` answers 404 instead: an image cannot follow a redirect).
The React shell renders navigation and search; the document carries a skeleton of it
(`ui-react-root`) until the app has loaded.
Sign-in, setup, invitations, consent and offline pages use `ui-auth-shell`.

With a session and teams off, `GET /` is the library (teams
on: `GET /t/{slug}/`, with `scope=mine` added to the query):
`?q&type&status&visibility&sort&offset&view` → `posts.Stats(actor, scope)` (counts by status,
visibility and format) and `posts.AdminList{Actor, Scope}` (`ScopeMine` with teams off, `ScopeTeam`
on; any status, format filter, full-text query, sort allowlist, 25 per page), read as metadata without bodies. React shows one artifact per row, compact or with a
picture ([ADR 0062](adr/0062-library-rows.md), [ADR 0063](adr/0063-two-line-rows.md)): an explicit cover, a protected image or Mermaid
thumbnail under `/_/thumbs/`, or a sketch drawn in the browser. The layout is kept in
`localStorage`; `view=grid` from an old link opens previews. Native thumbnails
recheck `posts.GetReadable` on every request and send `private, no-store`. Invalid filter values are ignored. `/media` (teams
on: `/t/{slug}/media`) lists the user's images in the team (`media.List`); `POST …/media/{id}/delete`
removes one. HTML is `Cache-Control: private, no-store`, pages are `noindex`,
`/robots.txt` disallows all but what link previews need.

**Media.** `GET /media/{id}.{ext}` → `media.OpenPublic(id)` → streams the bytes from the blob store with `http.ServeContent` to anyone if at least one user owns the image and the
extension matches, else 404; `nosniff`, `Content-Security-Policy: default-src 'none'; sandbox`, ETag
(304), HEAD and Range;
`Cache-Control: public, max-age=31536000, immutable`. Anyone with the URL can fetch any image, so
link posts show their images; listing, alt text and deletion stay scoped to the uploader in a team.

**Collections and series.** `internal/posts` owns `artifact_groups` and
`artifact_group_items` (migration 0023 on both engines). Composite foreign keys
keep references in one team. Collection positions are null; positive positions
order series and a partial unique index limits each artifact to one series.
Deleting a group removes only references. Deleting a post removes its references.
`ChangeGroup` checks membership and the expected group version in `store.Tx`.
Creators manage private groups and control access. Current members curate shared
groups with teams enabled; team admins can also delete shared groups.

Access is independent. Adding or sharing requires published Team or Unlisted
(`link`) artifacts for Team, published Unlisted artifacts for Unlisted.
Optional bulk changes run the author's visibility and revision writes in the same
transaction. A failure rolls back the whole operation. Changes to an artifact
apply everywhere. `/c/{id}` and `/s/{id}` recheck each item. Public readers can
follow `?group=` between items only while both links work; an individual artifact
URL alone never discloses group membership to them. CLI `arto group` and MCP
`list_groups`, `get_group`, `change_group` use `agentops` in the caller's team.
`posts.GroupsFor` names the groups of a page of artifacts in one member-scoped query.
It numbers the parts the actor can read, since stored positions keep gaps. The
library's facts lines, the artifact bar's menu and Details use it.

`/p/{id}/add-to` lists the groups the member can read and toggles the artifact in
one at its latest version, trying once more on a conflict. `ChangeGroup` with `create` and a `PostID` makes the group
and adds the artifact in one transaction; the web uses it, the CLI and MCP create
empty groups. `GroupQuery.Q` filters by title for this page and the global search.

**Search.** Search then hydrate ([ADR 0025](adr/0025-storage-backends.md)). The library's `q` →
`posts.AdminList` with a query → `SearchIndex.Search` returns every matching post seq the
actor reads in the scope (with the status and format filters) → one team-scoped posts query applies the
remaining filters, the chosen sort, the exact total and the page to that set (the seqs travel
as one JSON parameter, `store.Int64Set`). Text without a letter or digit filters nothing.
`posts.Search` asks the index for one ranked page of published hits with snippets and hydrates
them the same way, keeping the index's order. Hydration re-checks team, membership and
visibility (and status), so a buggy index cannot leak another team's or member's posts. Terms become quoted prefix terms (raw FTS5 or
tsquery syntax never reaches the engine; accents folded, hyphens split words; Postgres
`arto_search`: English stemming, no stop words; SQLite: porter `unicode61`). Rank order is
engine-specific.

**Post page.** The canonical reading path is `/p/{slug}--{id}`, or `/p/{id}` when the slug is
empty. The handler resolves by ID and checks access before redirecting legacy `/p/{id}/{slug}`
paths, bare IDs for artifacts with a slug, and stale slugs to the canonical path. Redirects preserve
the query string. Signed in → `posts.GetReadable(user, id)` (own posts of any status, published
`team`/`link` posts of the user's teams) → the author gets the owner view in the app shell: a bar with Preview / Markdown (/ HTML) views, status and
visibility pickers (`POST /p/{id}/status|visibility`), copy link, focus, the Details / Revisions
panel (`?panel=`) and a menu with archive (`POST /p/{id}/archive`) and delete (`POST /p/{id}/delete`); mutations check same-origin, pass
`via: "web"` and redirect back keeping view and panel (PRG). Revisions and diffs are
`/p/{id}/revisions/{v}[/diff]`. `?focus=1` renders only the artifact and a dock. A teammate gets
the reader view (author byline, no owner controls, revisions, description or preview tags; the
page acts in the post's team for a member, a back arrow to its library; an admin of that team also gets
Archive and Delete); `web.readablePost` makes the same checks for the
page, focus, `/_/artifacts/{id}` and `/_/md/{id}`. On a miss (deployed) → `posts.GetPublic(id)` (published, link, owner not disabled) → non-owner view; anonymous
visitors get the clean reader (site bar with "Sign in", no trail). Still not found → anonymous 303 `/login?next=…`
(for every id, so existence never leaks), signed in 404. Both views serve the stored HTML plus a
table of contents built from its h2/h3 ids and a top byline, "Written by {display name}’s agent
using {persona} persona", in plain text; both stay `noindex` and `Cache-Control: private, no-store`.
No Atom feed, canonical or og/twitter meta. A `slides` post shows its slide count instead of
reading time (also on cards). `web.slideOutline` reads the stored slide titles, falling back to
“Slide N”, for the numbered rail and compact outline. The stacked sections and `#slide-N`
anchors work without JS. `js/slides.js` tracks the current section and appends its fragment
to the author's existing web share URL where available. Present uses the same DOM nodes
fullscreen or in a fixed overlay, keeping embedded components alive. On exit the reader
scrolls to the last presented slide.

Interactive sections render a title, readable fallback and escaped inert JSON in a template.
The shared UI enhancement creates an opaque-origin `sandbox="allow-scripts"` frame containing
only the embedded `/static/interactive.html` runtime. A private MessageChannel transfers the
component source and theme/motion environment; bounded resize/ready/error messages return.
The runtime has its own CSP: hashed bootstrap, blob author scripts, inline CSS, embedded fonts,
no network resource loads or connections. Parent pages never execute post-authored scripts.
The initial view appears automatically; successful startup keeps the fallback under “Read
explanation”, and errors restore it. Owner draft previews use the same boundary. See
[ADR 0011](adr/0011-interactive-post-sections.md).

SVG sections render as image data, not inline author markup. SVG uploads use the existing media
ownership/deduplication model and are public by URL like other images. `?motion=reduce` returns
an animation-free variant with a distinct ETag. Native picture sources select that variant in
body images, covers and media previews; zoom uses the selected source. Original downloaded SVG
URLs remain ordinary animated images. Authors provide meaningful static base geometry.
Chart sections are drawn by `chart` at write time and inserted after sanitizing as a figure:
title, legend, SVG and a data table under “Data” as the text fallback. The SVG has no colours;
series classes take the `--chart-*` tokens, so charts follow the theme without JavaScript. See
[ADR 0016](adr/0016-chart-blocks.md).
```` ```mermaid ```` fences are stored as inline SVG compiled by Ondine at write time, themed by
`--ondine-*` CSS properties, so they need no JS; one that fails to compile stays a code block with a
note. The theme (system, light, dark) is a
blocking `theme.js` in `<head>` that sets `<html data-theme>` from localStorage before first paint;
all colours are `light-dark()` tokens. The shared stylesheet `/static/css/app.css` is built by
the Tailwind CLI from `internal/ui/css` (tokens, base, components) and embedded with the other
assets (ADR 0009). Go templates render shared controls through `internal/ui`'s component
partials; `cmd/devui` (`mise run ui`, dev only) catalogs them with the tokens.

**New-post notification.** A post's first publish (create, update or status change) calls
`posts.Options.Events` inside the publish transaction → `notify.PostPublishedTx` enqueues, in
that transaction, a `push_deliver` job (subscription id, payload, expiry 24h) per live
subscription of the author (session unexpired, author enabled; `via` not `web`); with `[teams]`
on, for a `team` or `link` post (any `via`, including `web`) also one per live subscription of
the post team's other current, enabled members with team publishes on
(`team_notification_preferences`, no row = on), carrying the team id so the worker skips a
recipient removed, disabled or opted out before delivery. Teammates' messages read "{author}
published in {team}". A visibility change after the first publish never notifies; a queued
message keeps its title if the post later goes private or is deleted. Members choose per team in
`/t/{slug}/settings`. The job queue (started by
`App.Serve`, stopped after the HTTP drain) runs the worker, at most 4 sends at a time per
process: it skips a device that no longer exists, encrypts the payload (`{type, title, body,
url}`) and POSTs it to the allowlisted push service; 404/410 forgets the device, other 4xx drop
the message, 429/5xx retry after 30s, 1m, 2m, … (capped at an hour, never before
`Retry-After`) until the message expires. A send cut short by shutdown is queued again at once. On the device, `/sw.js` shows it, or folds it into a
"N new posts" notification already showing; a tap opens the post. Devices are turned on in
Settings > Notifications: the page's script asks for permission on the button press, subscribes
with the VAPID public key and POSTs the subscription, which `notify` binds to the session
(`ON DELETE CASCADE` from `sessions`, so logout stops it). `ui` serves `/manifest.webmanifest`,
`/sw.js` (root scope), `/offline` and `/launch`; the worker caches only those two pages and their
assets ([ADR 0048](adr/0048-launch-page-and-skeletons.md)). Signed-in pages carry the build that made
them; `js/update.js` compares it with `/_/build` and offers to reload an older page
([ADR 0054](adr/0054-update-prompt.md)).

**Setup.** While no account exists, each boot calls `identity.EnsureSetupToken`: in one
serializable transaction it issues a random token, stored as a hash in the one-row `setup_token`
table with a 24-hour expiry, replacing any earlier one, unless a token was issued within
`SetupTokenReuse` (5 minutes), so replicas starting together share one link and a restart
recovers a lost one. The booting instance that issued it logs `<BASE_URL>/setup?token=…`; the
others log that another server just logged it. `/setup` is 404 without a valid token or once any
user exists. `POST /setup` (email, display name, password, team name, optional team slug) →
`onboarding.Setup`: `identity.Service.Setup` checks the token, deletes it, creates the first user
as `admin` and the installation team (id `default`, the given name and slug) with that user as
its team admin in one write transaction, then adds a default persona → session →
303 `/admin`. Before setup no one can sign up (signups need an existing admin, `ErrSetupRequired`).

**Sessions.** `StartSession` makes a random 32-byte token and stores only its SHA-256 →
`authn.SetSession` sets `__Host-arto_session` (without `__Host-` on http; HttpOnly,
SameSite=Lax). An optional `CookieNamespace` suffix isolates local session, Google-flow and OAuth
browser cookies across worktrees; production defaults retain their existing names.
`authn.Middleware` wraps the whole mux but only stores the cookie value; the session row is read
on the first `authn.User(ctx)` call, so static, media and health requests cost nothing.
`Authenticate` rejects expired sessions, disabled users and users without an active team
membership, instance admins excepted (the row is deleted, the cookie cleared) and slides expiry at most hourly (30 days idle, 90 days absolute). Gating: anonymous →
303 `/login?next=…` (plain `/login` from `/`) on every page except a link post, `/setup`
and `/set-password`; `/admin` also needs the admin role on every request (else 404), and admin
service ops load the actor and return `ErrForbidden` themselves (`admin` answers 404). `POST
/logout` deletes the session row and clears the cookie. Account and admin POSTs keep the
same-origin check.

**Signup settings.** `instance_settings` holds one row: `password_signup` (default true),
`updated_at`, `updated_by`. Admins change it at `/admin/settings` → `identity.UpdateSettings` (admin only, serializable). Each instance keeps an in-memory
snapshot (`identity.CurrentSettings`), loaded at boot and re-read every 15 seconds by
`RunSettingsRefresh`, a goroutine `app` owns and stops before the database closes; changes are
logged. Pages pick forms from the snapshot; `PasswordSignup` re-reads the row in its transaction, so a stale snapshot never admits a signup the row forbids
([ADR 0014](adr/0014-admin-signup-settings.md)).

**Sign-in.** `/login` offers Google first and always takes email and password →
`Login`: any user with a password passes, admins included, whatever the settings (argon2id
verify; unknown emails, Google-only accounts and wrong passwords get the same generic error;
with `[rate_limit]` on, 10 failures per 15 min per email and 100 requests per client address in
`login_throttle`, shared by replicas; [ADR 0064](adr/0064-opt-in-rate-limits.md)). An
account other than an instance admin without an active team membership gets a
`*identity.NoTeamError` after its password verifies: with `next` set to `/join/{token}` the
invitation is accepted and the user signed in, otherwise "no team access" (403) → session. Google: `GET /auth/google?next=…` sets a ten-minute HttpOnly
SameSite=Lax cookie (`__Host-arto_google` on https) holding a random state, a PKCE verifier and
`next` → 303 to Google with the state and the S256 challenge. Google
redirects to `/auth/google/callback?state&code` → the cookie is read and cleared, the state
compared in constant time → `internal/google` exchanges the code (with the verifier) over TLS and
reads `sub`, `email`, `email_verified`, `name` from the userinfo endpoint →
`identity.GoogleSignIn` finds the account by `google_identities.subject` only (never by email;
unknown → "Accounts are by invitation only", disabled → refused, teamless → the same
join-on-sign-in or "no team access" as `/login`) → session → 303 `SafeNext(next)`
([ADR 0010](adr/0010-google-sign-in-invite-only.md)).

**Signup and invites.** Every signup needs a team invitation (`ErrInviteRequired`); there is no
open signup. `/signup` only redirects `/signup?invite=…` (links from before invite-only) to
`/join/{token}` and otherwise answers 403 "Invite required". With `[teams]` off, admins invite
members of the installation team at `/admin/invites` (`identity.InviteToTeam`): one email,
48-hour expiry, revocable; a `team_invites` row holding only a token hash, the link
(`<BASE_URL>/join/…`) shown once on a `no-store` page. `/join/{token}/signup` offers Google
(and the password form when allowed) for the invited address. `identity.Signup` (Google) checks,
in one write transaction: an admin exists, the invitation is usable and its email equals Google's
(case-insensitive) and Google verified it, the subject is not linked and the email is free; then
inserts a member (no password, email verified) and its `google_identities` row, marks the
invitation used and adds the membership with its role. `PasswordSignup` does the same with a
password and the address as typed, which must equal the invitation's; with password signup off
it gets `ErrPasswordSignupDisabled`. `onboarding` (`Signup`, `PasswordSignup`) adds a default
persona → session → the team library (`/t/{slug}/`; `/` with teams off). Every failure leaves
the invitation unused.

**Set-password links.** In `/admin/users` an admin's "Reset link" (`POST
/admin/users/{id}/password-link`) → `identity.PasswordResetLink(actor, user)`: in one serializable
transaction it checks the actor is an enabled admin (`ErrForbidden`), refuses the actor's own
account (validation error; own password changes in Settings) and disabled users (`ErrDisabled`),
revokes the user's unused set-password links and inserts a `set_password` invite (24 hours). The
link `<BASE_URL>/set-password?token=…` is shown once on a `no-store` page. Any user may get one,
including a Google-only account, which gains a password. `account` serves `/set-password`:
`SetPasswordWithLink` marks the link used, sets the hash, revokes the user's OAuth connections and
deletes all their sessions in one transaction → new session → 303 `/`. A used, expired or
replaced link → 410; a disabled user → 403.

**Users and roles.** `/admin/users` lists every account. `POST /admin/users/{id}/make-admin` /
`remove-admin` → `identity.SetRole`; `POST /admin/users/{id}/disable` / `enable` → `SetDisabled`.
Both run in one serializable transaction that loads the actor (enabled admin, else
`ErrForbidden`), refuse the actor's own account, and refuse demoting or disabling the last enabled
admin, so concurrent requests cannot leave none. A demoted user keeps their sessions and gets 404
on `/admin` from their next request. Disabling ends all sessions and revokes OAuth connections at once. The overview `/admin` shows
`identity.Stats` (accounts by role, disabled, active in 7 days, usable invites) and
`posts`/`media` `InstanceStats` (counts and bytes only); with `[teams] enabled` also a Teams panel of
per-team counts (`posts.TeamCounts`).

**Post defaults.** With teams off, `/settings` has a "Posts" section: a "Default visibility"
select of `posts.SettableVisibilities` (Private or Link; private by default). `POST
/settings/posts` (same-origin) → `posts.SetVisibilityOverride` in the installation team (a value it
rejects is 400) → 303 `/settings?notice=posts-saved`. With teams on the section moves to each
team's settings (`POST /t/{slug}/settings/defaults`: the member's own default; team admins set
the team's `default_visibility` with its name and slug) and `/settings/posts` is 404. Existing posts keep their
visibility.

## Jobs

`internal/jobs` is the jobs capability ([ADR 0025](adr/0025-storage-backends.md)): River
(riverqueue) behind a thin arto interface, and the only package that imports River.

- `jobs.NewPostgres` uses River's `database/sql` driver and `jobs.NewSQLite` its SQLite driver,
  both on the store's write pool. On Postgres River's background client shares the write
  connection budget; on SQLite it shares the single write connection, so it never contends for
  SQLite's write lock. River polls (no LISTEN/NOTIFY), every second by default.
- `EnqueueTx(ctx, *store.WriteTx, args, opts)` writes the job in the caller's transaction: it
  exists only if that commits (a rollback or discarded serialization retry drops it).
- The composition root registers one worker per kind (`jobs.Register`, its own queue and
  concurrency) and periodic jobs (`Queue.Periodic`, run by the elected leader) before `Start`.
  Workers return nil (done), `jobs.RetryIn(d)` (again after `d`, no attempt spent),
  `jobs.Cancel(err)` (never again) or another error (retry with backoff, 25 attempts by default).
  River keeps completed jobs 24 hours and cancelled or discarded ones 7 days.
- `Stop` stops fetching and waits for running jobs; when its context ends it cancels them and
  they stay queued. `Backends.Close` stops the queue before closing the blob store and the
  database; the deployed app closes after the HTTP drain. Local mode runs media's cleanup on its
  queue too.
- River's schema is exported River migrations in arto's sequences; River's migrator never runs
  (AGENTS.md, River schema upgrades).

## Telemetry

`internal/telemetry` is the telemetry capability ([ADR 0031](adr/0031-telemetry.md)):
OpenTelemetry, configured by `[telemetry]` ([config reference](storage.md#telemetry)) and off by
default. It is the only package that links the OpenTelemetry SDK, its exporters and the
Prometheus client.

- `telemetry.Setup` runs first in `app.New` and `app.OpenLocal`, before the backends open, and
  installs the global tracer and meter providers and the W3C trace-context propagator. Off, it
  installs nothing. Traces go over OTLP/HTTP (batched, parent-based ratio sampling); metrics go
  over OTLP/HTTP and/or to Prometheus at `GET /metrics` on `metrics_addr`, a listener owned by
  `Telemetry` and separate from the app's.
- Instrumentation reads the globals, so with telemetry off it records nothing:
  `telemetry.Handler` (otelhttp) wraps the root handler and `telemetry.Route` the mux, so spans
  and metrics are named by route (`GET /p/{id}`); exported spans never carry the request path or
  query (share links, media keys, setup tokens). `store` wraps both pools with otelsql (query text,
  never arguments; spans only under a traced parent, so River's polling adds metrics, not traces;
  pool statistics). `jobs` adds River's `otelriver` middleware (insert and work spans and metrics;
  the enqueuing span's context rides in job metadata). `backends.Open` is a span, so startup
  migrations are traced. gocloud.dev instruments blob calls itself.
- `Telemetry.Shutdown` runs last: after the HTTP drain, the job queue and storage close, it
  flushes within 5s and closes the metrics listener.

## Media storage

Image bytes live in the `[storage.files]` blob store ([ADR 0025](adr/0025-storage-backends.md));
the database keeps metadata, ownership and `images.storage_key`.

- The public id stays content-addressed (sha256 prefix), so uploads dedupe and URLs cache
  immutably. The storage key is `media/<32 random hex>`, fresh per stored copy and never reused,
  so deleting an image can never remove bytes a newer row names.
- `Upload` validates, computes the id and, unless a row for it exists, puts the bytes under a new
  key before its transaction. The transaction inserts the row with the key (`ON CONFLICT DO
  NOTHING`); losing that race enqueues a delete of the unused copy. If the row it meant to share
  was deleted meanwhile, it puts a copy and retries once.
- `Delete` removes the owner row and, with the last owner, the image row
  (`RETURNING storage_key`), and enqueues a `media_blob_delete` job in the same transaction.
- `RegisterCleanup` adds that worker and `media_blob_sweep`, hourly: it deletes keys under
  `media/` that no row references and that are older than the grace period (24 hours), i.e.
  copies whose upload never committed (a crash between Put and commit).
- `Options.RetainBlobs` (`store.DB.HasUpgradeSnapshots`: true while a SQLite upgrade snapshot
  exists in `backups/`) makes the delete job and the sweep keep every blob, so restoring any
  snapshot finds every blob it names. Once the snapshots are removed, the sweep reclaims them.

## File artifacts

[ADR 0044](adr/0044-file-artifacts.md) defines the private file persistence layer
and its per-format activation. Migration `0014_artifact_files` adds `txt`,
`log`, `csv`, `json` and `image` to both engines. All five are active. Files
share the post's author, team, revision history, publication and deletion rules.

- `posts` owns the actor-scoped descriptor and read operations. `post_file_sources`
  belongs to a post and holds immutable storage keys and bounded metadata.
  The current post and each revision refer to that post's exact descriptor.
  Blob reads are explicit, and normal metadata reads and status edits do no blob I/O.
- `post_file_puts` protects an in-flight key across replicas. After validation
  and a successful private put, the post transaction rechecks authorization,
  consumes the reservation and updates the post, history, index and events.
- The hourly `artifact_file_sweep` job reads only reservation expiry and
  storage-key existence from these two tables. It reclaims unreferenced
  `artifact-files/` keys after 24 hours and retains durable bytes while
  SQLite upgrade snapshots exist. Media has a different namespace and workers.
- File-format library documents contain title, summary, persona handle and
  name, and a safe filename. SQLite FTS5 and Postgres tsvector index the same
  projection. Page, Markdown and Slides index rendered text, Mermaid indexes
  visible labels, and HTML indexes its rendered explanation. Future formats
  default to no body indexing. Startup rerender covers the five body formats.
- Migration `0017_file_line_checkpoints` stores sparse UTF-8 line anchors
  with the exact source descriptor. Current web reads use `web.readablePost`
  and recheck eligibility and version when resolving the descriptor. Author
  history uses the exact revision. The original and bounded page endpoints
  under `/_/files/` use private no-store responses.
- Migration `0018_log_levels` stores counts and sparse level blocks with each
  revision's immutable source descriptor. A populated 8 KiB block encodes the levels of 16,384
  original lines. Workers load one block at a time and reuse the existing
  256 KiB version-pinned byte ranges with a small window of results.
- Migration `0019_json_index` stores root type and span, top-level count,
  maximum depth and up to 24 root child spans. Go validates JSON with exact
  lexemes and checks decoded name uniqueness per object. The server renders a
  bounded Tree preview. A dedicated worker scans protected byte ranges for
  branch paging, literal Find and structural whitespace transformations.
- Migration `0020_csv_index` stores saved header mode, CSV counts and sparse
  parser positions. Sheet pages records and columns through the authorized file
  reader. A worker handles full-file operations for the open version.
- Migration `0021_standalone_images` stores revisioned alt text, verified
  animation facts and references to canonical image derivatives. Original
  downloads and image variants remain protected by the file reader.
- Shared `agentops` publishes scoped, resumable transfers in HTTP and stdio
  MCP. The CLI stages large client inputs automatically. See
  [TXT and Log artifacts](text-files.md), [JSON artifacts](json-files.md),
  [CSV sheets](csv-files.md) and [Standalone image artifacts](image-files.md)
  for format-specific workflows.

## Deployed lifecycle

Startup: load the `-config` file (strict keys, `${VAR}` expansion, validation; secrets stay
`config.Secret`) → set up `[telemetry]` → open `[storage.data]` (`store.Open` on Postgres or `store.OpenSQLite`: connect,
apply pending migrations recorded in `schema_migrations`, on Postgres under an advisory lock so
concurrent instances apply each once; a database migrated by a newer build fails with
`store.ErrSchemaTooNew`) → `store.ClaimDeployed` → open `[storage.files]` →
`posts.RerenderStale` (rows whose `render_version` < `markdown.Version`, re-rendered in their
format) → while no users exist, `EnsureSetupToken` (log the `/setup?token=…` URL) → load the
password signup settings snapshot → build services and mux →
listen. `App.Serve` also runs the job queue and the settings refresh. Finish
each rollout at one version: the schema guard rejects an older binary on a newer database.

`internal/server` serves `/healthz` (process alive) and `/readyz` (DB reachable and startup
finished). Shutdown (SIGINT/SIGTERM): mark not-ready → keep serving for
`server.shutdown_drain` so endpoints are removed → `http.Server.Shutdown` drains in-flight
requests within 15s (force-close on timeout) → stop the job queue (running jobs get 10s, then
are cancelled and stay queued) and the settings refresh →
close DB pools → flush and stop telemetry → exit
0. A failed startup exits non-zero.

## Deployed data model

| Table | Notes |
| --- | --- |
| `posts` | `id` (12-char base32), `user_id` (owner), `persona_id`, `slug`, title, summary, `body_markdown`, `body_html`, `body_text`, `artifact_html`, status, `visibility` (`private` / `team` / `link`), `team_id` (the post's team for life), active `format` (`page` / `slides` / `html` / `design` / `markdown` / `mermaid` / `txt` / `log` / `json` / `csv` / `image`), alt text, `version`, `render_version`, word count, `screen_count` (design previews only), cover/canonical URL, created/updated/published/archived timestamps; indexes lead with `user_id` or `team_id` |
| `personas` | `user_id`, `handle` (unique per user), name, `brief`, `archived_at` |
| `post_revisions` | `(post_id, version)` snapshot of every create/update/status/visibility change (incl. `visibility`, `format` and, for a `team` post, the team's id and name at the time in `audience_team_id`/`audience_team_name`) + edit note + `via` (e.g. `web`, `oauth:<connection ID>`) |
| `team_post_preferences` | `(team_id, user_id)` → `default_visibility` (`private` / `team` / `link`), the member's override; no row, or one not settable in this mode, = the team's default |
| `team_notification_preferences` | `(team_id, user_id)` → `publish_push` (team publish notifications); no row = on |
| `post_search` | `post_seq` → weighted `tsvector` (title A, summary B, persona C, body D), GIN-indexed; written in the same tx as `posts` |
| `images` | `id` (sha256 prefix), content type, ext, dims, size, unique `storage_key` (blob store copy); shared by all owners of the same bytes |
| `image_owners` | `(image_id, team_id, user_id)` with that owner's alt text; the media library is per (team, user); only owners list or manage an image; any owned image is served by URL |
| `users` | `id`, email as entered + unique lowercased `email_normalized` (both null only for the credential-free local owner), `email_verified_at` (set for Google accounts; null for password accounts), display name, role (`member` / `admin`, default `member`, changed in `/admin/users`; the local owner is `admin`), `disabled_at`; same shape on SQLite |
| `password_credentials` | `user_id` → PHC argon2id hash; for the setup admin and password signups |
| `google_identities` | `subject` (Google's stable id, primary key) → `user_id` (unique), email at signup, created / last login; members are found by subject only |
| `sessions` | `token_hash` (SHA-256 of the cookie token), user, user agent, created / last seen / expires (30d sliding, 90d absolute) |
| `invites` | single-use set-password links (`kind` `set_password`: any user, made by an admin in `/admin/users`, 24h); token hash, creator, expiry, used / revoked. Signup invites were folded into `team_invites` by `0011_invite_only` |
| `instance_settings` | one row: `password_signup` (default true), `updated_at`, `updated_by`; changed in `/admin/settings` |
| `teams` | `id` (`default` for the installation team, else opaque), unique `slug` (2 to 40 characters), non-empty `name`, `default_visibility` (`private` / `team`), created/updated; `installation.team_id` names the installation team |
| `team_invites` | single-use team invitations: team, `role` (`admin` / `member`), normalized email, creator (a team admin or an instance admin), token hash, created / expires (48h) / used / revoked; at most one unused, unrevoked row per team and email |
| `team_members` | team roles: `(team_id, user_id)` primary key, `role` (`admin` / `member`), created/updated; indexed by `(user_id, team_id)` |
| `installation` | one row (same shape on SQLite): `mode` (null until first start claims `deployed` or `local`), local `owner_id`, `bootstrap_complete`, `team_id` (the installation team) |
| `native_publish_preferences` | local-mode desktop first-publish notices: the opt-in flag (notices are `native_notice` jobs), as on SQLite |
| `login_throttle` | empty unless `[rate_limit]` is on: attempts per key (SHA-256 hex of `login:<email>`, `password:<user id>` or `client:<action>:<address>`) in 15-minute windows: `window_start`, `fails`; cleared on success, expired rows pruned when a window starts |
| `setup_token` | at most one row while no account exists: first-admin setup token hash, created / expires (24h); replaced on boot (unless under 5 minutes old), deleted by setup |
| `oauth_clients` | bounded public-client registrations and validated CIMD snapshots; redirects, grants and retention (24h until first connected; at the cap the oldest unused row makes room) |
| `oauth_connections`, `oauth_consents` | owner/client/resource grants, idle/absolute expiry, revocation and remembered permission |
| `oauth_sessions` | hashed signatures, sanitized request snapshots, credential deadlines and consumed replay tombstones |
| `oauth_pending`, `oauth_keys` | expiring browser-bound authorization requests of signed-in users (at the cap the oldest makes room); persistent server HMAC key |
| `push_keys`, `push_subscriptions` | VAPID key pair, per-session device subscriptions |
| `river_job`, `river_leader`, `river_queue`, `river_notification` | River's job queue (`0002_river.sql`, exported River migrations) |

Times are `timestamptz` (UTC, microseconds), list columns `jsonb`, blobs `bytea`. SQLite has the
same tables with Unix-microsecond integers, 0/1 flags, JSON text and blobs (both `0001_init.sql`
baselines, [ADR 0028](adr/0028-reset-baseline.md)); domain SQL binds times with `store.DB.TimeArg` and scans them with
`store.ScanTime`. The Postgres store runs
two pools on one connection budget: reads on sessions with `default_transaction_read_only`, writes
in SERIALIZABLE transactions that `store.Tx` retries on serialization failure or deadlock (OAuth
exchanges too: their responses are written after the transaction). The callback gets a
`store.WriteTx`; effects outside the database register with `AfterCommit` and run only once the
attempt commits. Sessions default to UTC with statement and
idle-in-transaction timeouts.

See [ADRs](adr/) for the reasoning behind these choices.

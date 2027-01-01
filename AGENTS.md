# AGENTS.md

Instructions for coding agents (and humans) working on arto. `CLAUDE.md` is a symlink to this file.

Go 1.27 + Postgres (`pgx/v5`) and SQLite (`modernc.org/sqlite`) for either mode via `database/sql`, pure Go, `CGO_ENABLED=0`. Module `github.com/flexdinesh/arto`.
Read [docs/architecture.md](docs/architecture.md) for the system map and [docs/adr/](docs/adr/) for why.
Storage (mode independent of data/files backends): [ADR 0025](docs/adr/0025-storage-backends.md); at most two stateful dependencies, selected only in `internal/backends`: [ADR 0029](docs/adr/0029-two-stateful-dependencies.md); combinations, limitations and internals: [docs/storage.md](docs/storage.md); every config key: [the public docs](site/src/pages/docs/config.mdx).
Telemetry (OpenTelemetry, off by default, `[telemetry]`): [ADR 0031](docs/adr/0031-telemetry.md).

## Privacy

This repo is public. These rules cover code, tests, docs, images, commit messages, branch names and PRs.

- Never commit or post personal or sensitive details: real names, emails, account or team names,
  private hosts and URLs, IPs, local paths, tokens, or anyone's artifact content.
- When the user shares a screenshot, log, export or anything else from actual use, treat it as private.
  Anonymise it before any of it ends up in the repo or a PR, such as in tests, fixtures, demo data or docs:
  rebuild it with invented content and `example.com` addresses. Never commit the original.

## Commands

Run from the repo root. Tool versions are pinned in `mise.toml`.

| Command | Use |
| --- | --- |
| `mise run css` | Build worktree-local `internal/ui/static/css/app.css` from `internal/ui/css` (Tailwind CLI); validation builds its own CSS when needed |
| `mise run frontend` | Build the embedded React assets and manifest with the pinned Node and pnpm versions |
| `mise run frontend:generate` | Regenerate TypeScript API types from OpenAPI |
| `mise run site:dev` / `site:build` | Serve / build the public website and docs (`site/`, Vocs) |
| `mise run dev` | Run the web app (`cmd/arto`) from source on :8080 against this worktree's dev database; `--port 8090` selects port and isolated browser cookies |
| `mise run ui` | Design system catalog (`cmd/devui`) on :8081: every component partial, icon and token |
| `mise run db:up` / `db:down` | Start / stop the shared dev Postgres (`compose.dev.yml`, `127.0.0.1:55432`); each worktree gets its own database (`scripts/devdb.sh`) |
| `mise run seed` | Add 60 sample posts to this worktree's dev database |
| `mise run db:reset` / `db:psql` | Drop and recreate / open psql on this worktree's dev database (only that) |
| `mise run test` | Isolated race tests; optional package/filter arguments |
| `mise run lint` | `go vet ./...` + `go tool staticcheck ./...` inside Compose |
| `mise run format` / `format:check` | Format / verify Go files in this worktree on the host |
| `mise run check:pr` | Host source checks plus isolated workflow, frontend, lint, core, application, E2E, image and applicable installer checks against committed HEAD; `check` is an alias |
| `mise run check:extended` | Optional rendering/diff benchmarks, slow rendering checks (`ARTO_EXTENDED=1`: icons, diagrams, OG pixels), bounded SVG fuzzing and repeated concurrency checks; separate from required correctness evidence |
| `mise run check:setup` | Provision or verify Arto's bounded BuildKit builder for Compose validation |
| `mise run build` / `docker:build` | `bin/arto` / image `arto:dev` (Dockerfile target `arto`) |
| `mise run docker:run` | Run `arto:dev` on localhost:8080 on the dev database's Compose network using `.scratch/dev/docker-config-8080.toml` |

Targeted checks: use isolated mise commands; aggregate validation runs before PR publication.

| Change | Command |
| --- | --- |
| Go package | `mise run test -- ./internal/<pkg>/...` |
| Blob store or driver | `mise run test -- ./internal/blob/...` (filesystem, memory and S3 each run `blobtest.Run`) |
| Jobs, River, job workers | `mise run test -- ./internal/jobs/... ./internal/<worker pkg>/...` (contract suite on both engines) |
| React app, OpenAPI | `mise run test:frontend` plus `mise run test -- ./internal/web/...` for handler changes |
| Templates, CSS, tokens | `mise run test -- ./internal/ui/... ./internal/<adapter>/...` |
| Devui catalog, component partials | `mise run test -- ./cmd/devui/...` |
| Imports between packages | `mise run test -- ./internal/app -run TestArchitecture` |
| Migrations, store | `mise run test -- ./internal/store/... ./e2e/...` |
| Scripts, `mise.toml` | `mise run test:workflow` |
| Dockerfile, `.dockerignore`, image packaging | `mise run check:group -- images` |
| Installer, updater, release packaging | `mise run check:group -- installer` |
| Website, public docs (`site/`) | `mise run site:build` (fails on a dead link) plus `mise run test -- ./internal/agentsetup` for the agents page |
| Format, lint | `mise run format:check` / `mise run lint` |

Before PR creation and every update, commit tracked changes, run `mise run check:pr`,
then run `mise run check:status` immediately before publishing the validated HEAD.
Creation and pushing are separate operations. If HEAD changes, validate again;
unchanged relevant inputs can reuse successful results. Pushes do not run validation.
Local conventions are bypassable; Git has no standard pre-PR hook and no remote
enforcement was added. GitHub image builds are manual-only fallback; PRs and main
pushes do not trigger them. Only pull requests from forks run `check:pr` on GitHub
(`fork-pr.yml`: read-only token, no secrets).
Local releases publish only from the manual GitHub `release` workflow on main
(`mise run release:next` + `mise run release`, [docs/release.md](docs/release.md#publish)).
Use `mise run test -- <packages> [filters]` for isolated targeted checks;
`mise run check:pr -- --force` bypasses completed results. Logs and failure artifacts
live in `${XDG_STATE_HOME:-~/.local/state}/arto-validation/runs/<id>/`, outside
disposable worktrees. Retention defaults to 14 days and 10 GiB; `check:prune` and
automatic retention remove only inactive runs and their receipts. Only complete
aggregate coverage qualifies as already tested. Native Go tests remain optional
diagnostics and cannot certify validation. Chromium is required for browser checks.
Development and formatting run on the host. Docker BuildKit
and Compose run the other checks through the public mise tasks. Container tasks
must never call public validation tasks.

Provision the native Arto builder with `mise run check:setup`. Its CPU cap is three.
Use a Linux Docker engine matching the host CPU ([ADR 0056](docs/adr/0056-native-validation.md)).
One Arto-wide slot covers builds, runners, fixtures, and teardown by default.
Configure `slots` in `${XDG_STATE_HOME:-~/.local/state}/arto-validation/config.json`
while runs are idle. Check runners use a private network, with no host ports,
tunnels, external network access, or Docker socket. Cleanup targets only owned
resources. Never stop, restart, remove, or prune another task's container or volume.
The runner disables Chromium's nested sandbox only inside the isolated container.

Run pushes and aggregate validation in the background; wait for completion without
polling logs. On failure, use the reported isolated rerun command.


## Package map

Dependency direction: `cmd → app → adapters (+ shared authn, server) → onboarding → domain → store`; `app`, `testkit` and `devseed` open storage through `backends`.
One binary, `arto`, serves every user; admins also get `/admin` ([ADR 0021](docs/adr/0021-admin-in-web-app.md)).

| Package | Owns |
| --- | --- |
| `frontend/` | React app, browser routes and typed API client ([ADR 0055](docs/adr/0055-react-app.md)). `internal/web`, `internal/account` and `internal/admin` select documents and serve JSON. `internal/ui` embeds the Vite build. |
| `site/` | Public website and docs, a static Vocs build ([ADR 0061](docs/adr/0061-public-site-and-docs.md)); its own pnpm package, never in the binary or image |
| `cmd/arto` | `arto`, the web app (`arto -config <path>`, the only server flag; `config.Load`), the local service and agent commands (`config.LoadLocal` / `ReadLocal`), `arto config check`, signals, exit codes (the `cmd` mains are the only places that exit) |
| `cmd/devui` | Dev-only design system catalog: renders `internal/ui` partials and icons with sample data, tokens read from `tokens.css`; links only `ui`; not shipped in the image |
| `cmd/devseed` | Dev-only seeding through identity/posts/media services (dev admin `dev@example.com` / `devpassword123`, can open `/admin`; personas, posts, images into `-files-dir`); not shipped in the image |
| `internal/config` | The one TOML config file ([ADR 0025](docs/adr/0025-storage-backends.md)): `Load` / `Parse` (strict keys, `${VAR}` expansion in strings after parsing, `$${` escape, validation, paths relative to the file), `LoadLocal` (writes the default `<data dir>/config.toml` atomically, 0600) / `ReadLocal`, `Secret` (redacted in every print, log and encoding path), `Redacted` |
| `internal/app` | Composition root: `telemetry.Setup` first and `Shutdown` last (both modes), storage via `backends.Open` (both modes), deployed claims the mode before any write (`store.ClaimDeployed`), services, mux (incl. `admin`), startup re-render, setup link on boot while no account exists, workers registered before `Backends.Start` (deployed: in `Serve`; local: end of `OpenLocal`), `Backends.Close` after the HTTP drain (deployed) or in the local cleanup, password signup setting refresh (15s); lifecycle via `server` |
| `internal/backends` | The only place config selects implementations ([ADR 0029](docs/adr/0029-two-stateful-dependencies.md)): `Open(ctx, config.Storage, logger)` → `Backends{DB, Jobs, Search, Blobs}` (`[storage.data]`: `store.Open`/`OpenSQLite` with the engine's `jobs` queue and `posts` search index; `[storage.files]`: `blob.OpenFilesystem`, `OpenS3` (must answer a one-key listing within 15s) or `OpenMemory`), `Check`, `Start` (job queue), `Close` (stop jobs within 10s, close blobs, then the database; idempotent, joined errors) |
| `internal/server` | HTTP lifecycle: `/healthz` `/readyz`, readiness, drain, bounded shutdown |
| `internal/telemetry` | OpenTelemetry from `[telemetry]` ([ADR 0031](docs/adr/0031-telemetry.md)): `Setup` (off: no-op, globals untouched; on: resource, tracer provider with OTLP/HTTP exporter and parent-based ratio sampler, meter provider with OTLP/HTTP and/or Prometheus readers, W3C propagator, all as globals; Prometheus `/metrics` on its own listener), `Shutdown` (bounded flush, stops the listener; last); `Handler`/`Route` (otelhttp, spans named by mux pattern, path/query never exported); the only package importing the SDK, exporters, Prometheus client and otelhttp |
| `internal/onboarding` | What a new account gets: `Setup` (first admin and installation team) / `Signup` (team invitation + Google) / `PasswordSignup` (team invitation) create the account and add a default persona; used by `admin` (setup), `account` and devseed |
| `internal/store` | `Open` for Postgres, `OpenSQLite` for SQLite, write and read-only pools, `Tx`, error classification, dialect helpers (`TimeArg`, `ScanTime`, `Int64Set`), the persisted mode on both engines (`installation`: `ClaimDeployed`, `BootstrapLocal`, `ErrModeConflict`), `DefaultTeamID` (the installation team's id, recorded in `installation.team_id`), `CreateInstallationTeam` (at setup: the named installation team with the first account as its admin, in the transaction that inserts the user), `JoinDefaultTeam` (local bootstrap and store tests; [ADR 0042](docs/adr/0042-teams.md)), `BootstrapLocal` creating the local team with its owner, per-engine migrations and SQLite upgrade snapshots (`HasUpgradeSnapshots`); pools wrapped by `otelsql` (spans only under a traced parent, never query args; pool stats) |
| `e2e` | Tests only: builds the binary and runs it from a config file with secrets in the environment: deployed mode on every storage combination (SQLite or Postgres × filesystem or S3: setup, MCP post and image, search, restart, blob delete job), fresh migrate as a database-owner role, concurrent starts, startup failures, local default boot from a clean home, teams v2 on every storage combination (setup team, second team, invite signups, team reads and other-team 404s, MCP per consented team, link reads, removal ending a token, flag off/on with a dormant team), upgrade from a teams v1 database on both engines ([docs/teams.md](docs/teams.md)) |
| `internal/store/storetest` | `Open(t)` / `URL(t)` / `EmptyURL(t)`: a fresh database per test, copied from a migrated template on one testcontainers Postgres per test process |
| `internal/testkit` | Tests only: real services on a fresh test database, `Each`/`EachWith` (local SQLite), `EachDeployed`/`EachDeployedWith` (deployed SQLite), `EachEngine*`/`EachEngineDeployed*` (Postgres + SQLite, for the Postgres-required set), `Env.Reopen` (same database, new pools), fake `Clock`, `CheapHash`, `Owner` (by the env's mode)/`Admin`/`Member`/`LocalOwner`/`Session`/`Persona`/`Post`/`Image` builders, `PNG`; fresh backends per env from `backends.Open` (a test database and an in-memory `Env.Blobs`) or `Options.Backends` (an app's) |
| `internal/markdown` | Render markdown → sanitized HTML/text/word count; mermaid fences → inline SVG; output bounds (`MaxTableCells`, `MaxHTMLBytes`, then `Rendered.TooLarge` with the source as text); `Version` const |
| `internal/postcomponent` | Versioned interactive/SVG fence contracts and `arto-chart` fences (via `chart`), self-contained HTML validation; never executes authored code |
| `internal/design` | Design preview tags ([ADR 0060](docs/adr/0060-design-previews.md)): parse and validate `data-screen` / `data-option`, limits, `Document` (the source with one screen and option in it); imports no arto package |
| `internal/chart` | `arto-chart` Vega-Lite subset: strict parse, class-styled SVG (no colours), data-table rows; exported limits; imports no arto package |
| `internal/svgimage` | Strict self-contained SVG/SMIL validation, canonical animated/static variants; shared by markdown and media |
| `internal/diagram` | Mermaid → SVG via vendored Ondine WebAssembly (`ondine/`, see its `VERSION.txt`) run by wazero |
| `internal/ogimage` | Pure-Go 1200x630 Open Graph card PNGs (embedded Geist + JetBrains Mono TTFs, `fonts/VERSION.txt`); `Version` const |
| `internal/appicon` | Pure-Go app icons of the a mark ([ADR 0066](docs/adr/0066-app-icons.md)): favicon (SVG, ICO) and web app icons (via `ui`), per-identity desktop PNG/ICNS for release archives; two palettes (stable dark pine, dev yellow), a `Shape` per platform. The website's copies in `site/public` are rewritten with `go test ./internal/appicon -run Site -update-site` |
| `internal/agentsetup` | What users give their agents ([ADR 0033](docs/adr/0033-agent-setup-with-skills-cli.md)): the `npx skills` command, local (`arto`/`arto-dev`) and hosted AGENTS.md/CLAUDE.md instructions, stdio and HTTP MCP commands, the installer's notice; shown by the installer, `arto setup agents` and settings; imports no arto package |
| `internal/linkpreview` | What a shared link unfurls as ([ADR 0018](docs/adr/0018-link-previews.md)): OG metadata, cards and card paths for link posts and the site; cover rule; pure |
| `internal/textdiff` | Pure line diff (Myers O(ND), linear space, capped work) and context hunks; admin revision compare |
| `internal/jobs` | Durable jobs on River (riverqueue) behind a thin interface: `NewPostgres` (riverdatabasesql) / `NewSQLite` (riversqlite), both on the store's write pool (SQLite: the single write connection, no second writer), poll-only; `EnqueueTx(ctx, *store.WriteTx, args, opts)`, `Register` (one queue per kind), `Periodic`, `Start`/`Stop`, worker outcomes `RetryIn`/`Cancel`; `otelriver` middleware on both clients (trace context in job metadata); the only package that imports River |
| `internal/blob` | Concrete `*Store` over a `gocloud.dev/blob` bucket (Put exact size/Open lazy ranged reader/Stat/Delete missing ok/List by opaque key, `Check` one-key list, `Close`), `ErrNotFound`/`ErrSizeMismatch`/`ErrInvalidKey`, key rules (`ValidKey`: lowercase `[a-z0-9._-]` segments, no traversal, no `.attrs`/`.tmp` suffix). Drivers: `OpenFilesystem` (fileblob: root and dirs 0700, files 0600, `.attrs` sidecars, temp beside target + rename, no fsync), `OpenS3` (s3blob on aws-sdk-go-v2: static or anonymous credentials only, path-style except AWS/Google, `<prefix><key>`), `OpenMemory` (memblob); content type in metadata; the only importer of gocloud.dev; imports no arto package; media keeps image bytes in it |
| `internal/blob/blobtest` | Tests only: `Run(t, newStore)`, the contract suite every driver (filesystem, memory, S3) runs |
| `internal/blob/s3test` | Tests only: `Config(t)` (a `blob.S3Config`) / `Keys(t, cfg)`, a fresh bucket (created with aws-sdk-go-v2) on `ARTO_TEST_S3_URL` (Compose's versitygw service) or one testcontainers versitygw per test process |
| `internal/posts` | Post/persona/revision domain, (team, author)-scoped via `Actor{UserID, TeamID}`/`Scope` (`ScopeMine`, `ScopeTeam`) with the membership join ([ADR 0042](docs/adr/0042-teams.md)), visibility `private`/`team`/`link`, `GetReadable` for `/p/`, defaults per team (`DefaultVisibility`, per-user `VisibilityOverride`), author-or-team-admin `Delete` and `SetArchived`, `DeletePrivateByAuthor`/`PrivateCountByAuthor`, validation, service ops, SQL, full-text search (consumer-side `SearchIndex`: `NewSQLiteIndex` FTS5, `NewPostgresIndex` tsvector; search then hydrate with scoped SQL), `TeamCounts` (global per-team artifact counts for admins), `UsingMedia` (readable artifacts in the actor's team that embed an image, by scanning bodies) |
| `internal/media` | Owner-scoped image validation, storage (dedup by bytes, per-owner rows and alt; bytes in a `blob.Store` under a random never-reused `storage_key`, put before the tx), service ops, SQL; blob delete job + hourly orphan sweep (`RegisterCleanup`, kept while `RetainBlobs`); `media/http.go` streams `/media/` to anyone with the URL; library per (team, author) via `media.Owner{TeamID, UserID}` with the membership join; `Image.Title` (kept upload filename, else short alt), `Entry` (an image with its library neighbours) |
| `internal/identity` | Users and roles (many admins, last enabled admin kept), teams ([ADR 0042](docs/adr/0042-teams.md)): `admin`/`member` team roles, slugs (`ValidTeamSlug`, reserved words), `CreateTeam`/`UpdateTeam` behind `canCreateTeam` (the one team-creation policy point), `Memberships`/`MembershipBySlug`/`MembershipByTeam`/`InstallationTeam` (only the installation team is active with `[teams]` off; other teams dormant), last enabled team admin kept, team invitations only (`InviteToTeam`, email-bound `team_invites` with live issuer authority: a team admin or an instance admin; no signup invites), signup uses the invitation and adds its membership in the signup transaction, teamless accounts blocked in `Login`/`GoogleSignIn` (`NoTeamError`), `Authenticate` and `CheckOAuthConnection` (instance admins sign in without a team), team settings behind `Options.Teams` (`TeamRoster` for every member, emails and pending invitations only for team admins; roles, `RevokeTeamInvite` of either role, `LeaveTeam`, `RemoveTeamMember` with optional private-post deletion through `Options.MemberContent` in the removal transaction), display names, Google identities (by subject), argon2id passwords, sessions, admin-made set-password links (`PasswordResetLink`), rate limits, off unless `Options.RateLimit` (`[rate_limit]`, [ADR 0064](docs/adr/0064-opt-in-rate-limits.md): passwords per account, `AllowClient` per address; `login_throttle` table, shared across replicas), instance settings (password signup, snapshot), DB setup token (rotated each boot), OAuth persistence/lifecycle (connections and consent per user and team; verification requires current active membership), SQL |
| `internal/authn` | Shared HTTP: one app's session cookie → `User(ctx)` (lazy), set/clear cookie, `SameOrigin`, `SafeNext`, `LoginRedirect`, `ClientAddr` (reads `X-Forwarded-For` only from `Options.TrustedProxies`), `Team(ctx)` (lazy; local team via `WithLocalOwner`; teams off: installation team membership; teams on: the slug's membership on `WithTeamSlug` requests (`/t/{slug}/`), elsewhere the last-team cookie's team re-checked by membership, else the first by name), `RememberTeam` (the last-team cookie: a team id, named and secured like the session cookie) |
| `internal/mcpserver` | MCP tools/resources/instructions → posts/media services; bearer token required, acts as the token's user in its connection's team (`Extra["team"]`); team reads (teammates' published `team`/`link` artifacts with `author`/`mine`, `scope`), `team` visibility and `list_personas.team` only with `Options.Teams`; agents say `link` (`unlisted` is a validation error) |
| `internal/oauthserver` | Embedded Fosite authorization-code/PKCE/refresh HTTP, discovery, public-client registration and consent (picks one team; names the callback host; remembered consent skips it only for a user with one active team and a callback off loopback); a signed-out request stores nothing; identity owns SQL and lifecycle |
| `internal/ui` | Design tokens and stylesheet sources (`css/`, built to `static/css/app.css`), embedded shared static assets (`/static/`), fingerprinted asset URLs, template funcs; `Site`, `Pages` (layout + pages, buffered `Render`), `ui-head`/`ui-mark` partials, the PWA shell (`/manifest.webmanifest`, `/sw.js`, `/offline`, `/launch` ([ADR 0048](docs/adr/0048-launch-page-and-skeletons.md); `LocalLaunch` for the desktop shell), Go-drawn app icons, and the update prompt ([ADR 0054](docs/adr/0054-update-prompt.md): `BuildID`, `/_/build`, `ui-update`, `js/update.js`)), component partials (`ui-auth-shell`, `ui-btn`, `ui-field`, … in `templates/components.html`), icon registry (arto line icons in `icons/arto`, called by name, rounded caps and joins, [ADR 0046](docs/adr/0046-reading-room.md); brand marks in `icons/brand`), format marks (`ui-format`: one duotone pictogram per format), `FormResponse` (what the React app shows after a form post that does not redirect), `ClientGone` |
| `internal/web` | The app ([ADR 0022](docs/adr/0022-app-navigation.md)): signed-in shell ([ADR 0050](docs/adr/0050-one-bar-and-a-drawer.md): one bar per page, navigation as a sidebar or, below 64rem, tabs and sheets ([ADR 0059](docs/adr/0059-mobile-tabs-and-sheets.md)), with the team switcher, all into the current team); artifacts library (multi-select type filtering, search, filters, sort, compact or preview rows, one artifact each, with `/_/thumbs/` pictures for readers ([ADR 0062](docs/adr/0062-library-rows.md))) at `/` with teams off (own posts only) or `/t/{slug}/` with teams on (everything the member reads in the team, All / Mine scope, author on teammates' rows) and `/media` or `/t/{slug}/media` with a viewer per image (`…/{id}/view`, "Used in" from `posts.UsingMedia`); with teams on `/` and `/media` 303 into the current team (teamless instance admin: `/admin`); artifact page `/p/` (the author, a member of the post's team (team/link, published), or anyone (link, published)) with byline and, for the author, status/visibility pickers (Team with teams on), delete, Details/Revisions panel, revisions and diffs, focus view (`?focus=1`), and for every reader View source (`?view=source`, opened over the page), Copy file and Download (`/_/source/{id}`, stored originals under `/_/files/`); a team admin of the post's team gets Archive and Delete only; link preview tags and card images under `/og/` (re-checked link per request); robots.txt; OpenAI domain challenge |
| `internal/admin` | `/admin` handlers + templates (an app-shell area), admins only (anonymous → login, anyone else 404): overview, `/admin/users` (disable, roles, set-password links), `/admin/invites` (installation-team member invitations with `[teams]` off, 404 with it on), `/admin/teams` (with `[teams] enabled`: every team, the installation team included; create (slug, an existing account added as team admin or an admin invitation), rename (name and slug), counts per team (members, admins, artifacts from `posts.TeamCounts`), admin recovery; never members or content; the overview's Teams panel and the users' Teams column), `/admin/settings` (password signup); public `/setup` (first admin and the installation team's name and slug, token from the boot log) |
| `internal/account` | Web `/signup` (redirects `?invite=` to `/join/{token}`, otherwise says an invitation is required), `/join/{token}` (team invitations: look, sign in or sign up, confirm; installation-team invitations only with `[teams]` off; signup through it joins; a teamless account signing in with it as `next` joins; [ADR 0038](docs/adr/0038-joining-a-team.md)), `/login` + `/auth/google…` (Google; password always), `/logout`, `/set-password` (admin-made link), `/settings` (an app-shell area; profile: display name, password, post defaults (teams off), links to the operator's privacy policy and terms (`[site]`); personas, connections, notifications), team settings `/t/{slug}/settings` with `[teams] enabled` (roster for members, emails for team admins; invites admin or member, revoke, roles, removal with opt-in private deletion, team name/slug/default, own default, notification toggle, leave; every join lands on the team library) handlers + templates |
| `internal/google` | Google sign-in client: auth-code + PKCE via `x/oauth2`, profile from userinfo; imports no arto package; only `account` (and `app`, wiring) import it |
| `internal/notify` | First-publish notifications, enqueued in the publish transaction ([ADR 0030](docs/adr/0030-events-on-river.md)). Web Push (deployed): VAPID keys, per-session device subscriptions (push-service endpoint allowlist), `PostPublishedTx`, team publish fan-out with `[teams]` on (a `team`/`link` first publish also queues `push_deliver` jobs for the post team's other enabled members, rechecked at delivery; `TeamPublishes`/`SetTeamPublishes` on `team_notification_preferences`, no row = on), deliveries as `push_deliver` jobs (`RegisterDelivery`: outcomes, backoff, expiry). Desktop notices (local, `Native`): opt-in preference, `native_notice` jobs for CLI/stdio MCP publishes, at most once within 5 minutes, shown through a consumer-side `Desktop`. SQL |
| `internal/localnotify` | Local notification settings: turn desktop notices on/off, desktop permission request; adapts `desktopnotify.Backend` to `notify.Desktop`; no SQL, no delivery loop |
| `internal/webpush` | Web Push client over `webpush-go` (VAPID + aes128gcm), classifies push-service answers; imports no arto package; only `app` imports it |

Rules (enforced by `internal/app/architecture_test.go`):

- Domain packages (`store`, `config`, `markdown`, `chart`, `diagram`, `ogimage`, `appicon`, `linkpreview`, `textdiff`, `design`, `posts`, `media`, `identity`, `notify`, `blob`) import no `net/http`,
  MCP SDK or `html/template` (except `internal/media/http.go`). `blob`, `store` and what builds on
  `store` may link `net/http` only through libraries (S3 client, OpenTelemetry propagation).
- Adapters (`web`, `admin`, `account`, `mcpserver`) never import each other; shared behavior goes
  into a domain service, `ui`, or (request identity, same-origin, redirects) `authn`.
- `authn` is shared HTTP used by adapters; it imports no adapter, `ui`, `html/template`, MCP SDK or Fosite.
- Only `mcpserver` and `oauthserver` import the MCP SDK; browser adapters never link it.
- Only `store`, `jobs`, `posts`, `media`, `identity`, `notify` touch `database/sql`. Handlers call services, never SQL.
- Only `jobs` imports River (`github.com/riverqueue/...`), and nothing imports `rivermigrate`.
  Only `jobs` calls `store.SQLTx` (the raw transaction River enqueues into); everything else
  enqueues with `jobs.Queue.EnqueueTx` inside `store.Tx`.
- Only `telemetry` imports the OpenTelemetry SDK (`go.opentelemetry.io/otel/sdk/...`), its exporters,
  the Prometheus client and `otelhttp`; only `store` imports `otelsql` and only `jobs` imports
  `otelriver` (`github.com/riverqueue/rivercontrib/...`). Domain, storage and application packages
  never depend on `telemetry`; they record through the OpenTelemetry API's globals, which are
  no-ops while telemetry is off.
- Only `store` imports the database drivers (`storetest` registers pgx); only `storetest` and
  `s3test` import testcontainers, only `blob` imports gocloud.dev, and only `blob` and `s3test` import aws-sdk-go-v2. `e2e` drives the built binary and imports no arto package but `storetest` and `s3test`. Domain code classifies errors with `store.IsUniqueViolation` /
  `store.IsSerializationFailure`, never pgconn.
- `IsSQLite` is referenced only in `internal/store` and engine-adapter files (`*_sqlite.go`,
  `*_postgres.go`). An engine difference goes behind a consumer-side capability interface that
  `backends` picks (`posts.SearchIndex`, blobs, jobs, `store.WriteTx`); product gating follows mode
  wiring (`posts.Options.PublicReads`, `web.RegisterLocal`), never the engine. `TestIsSQLiteConfined` fails on
  any other reference; there is no allowlist.
- Only `backends` selects implementations from config: elsewhere production code never calls
  `store.Open`/`OpenSQLite` (exempt: `storetest`, `localinstall`'s pre-restart migration),
  `jobs.NewPostgres`/`NewSQLite`, `posts.NewPostgresIndex`/`NewSQLiteIndex` or
  `blob.OpenFilesystem`/`OpenS3`/`OpenMemory`
  (`TestBackendsSelectImplementations`; tests may build one engine's fixtures).
- `posts.SearchIndex` implementations return only references (seq, rank, snippet); `posts`
  hydrates them with owner-scoped SQL. Each implementation passes the contract suite
  (`internal/posts/searchindex_test.go`) on its engine; never assert rank order across engines.
- Write transactions go through `store.Tx`. Postgres retries SERIALIZABLE transactions on
  serialization failure or deadlock. SQLite acquires its single write lock before running the
  callback. A read-then-write belongs inside one and its callback must touch only the database
  and its own locals (OAuth exchanges write the HTTP response after the transaction). The
  callback gets a `*store.WriteTx` (never a raw `*sql.Tx`); side effects outside the database
  (blob deletes, notifications, caches) go in `tx.AfterCommit(func())`: hooks run once, in
  order, after the commit succeeds, never on rollback, an error return or a discarded retry
  attempt. Single Postgres statements outside `Tx` run at READ COMMITTED.
- Fosite types stay in `oauthserver`. Identity stores sanitized OAuth state without transport types;
  token exchanges use its transaction callback context for every persistence operation (access-token
  verification reads outside it; only its once-a-minute touch writes). Inside that
  callback only OAuth operations write; identity's other writes return `ErrOAuthNestedWrite` (they go
  through `Service.writer`/`exec`/`tx`, never `s.db` directly).
- Transports must not bypass domain validation; the same rules apply via MCP, web, admin and seeding.

Ownership ([ADR 0042](docs/adr/0042-teams.md), [ADR 0005](docs/adr/0005-identity-and-access.md), [ADR 0006](docs/adr/0006-public-posts-by-link.md), [ADR 0026](docs/adr/0026-no-public-profiles.md), [ADR 0027](docs/adr/0027-unlisted-not-public.md)):

Teams (ADR 0042):

- Users are global; `teams` (slug, name, `default_visibility`) and `team_members` (role
  `admin|member`) hold membership. `users.role = 'admin'` is the instance operator only:
  content-blind (counts, incl. per team), creates and recovers teams. Team creation is decided
  only in `identity.canCreateTeam`. Each team keeps one enabled team admin (tested on both
  engines). A user with no membership cannot sign in or use tokens; an instance admin with no
  team reaches `/admin` only.
- Posts keep `user_id` (author) and have `team_id NOT NULL`. Visibility is `private` < `team` <
  `link`; local mode is `private` only; `[teams]` off hides `team`. Author edits; author or team
  admin deletes; a team admin never reads another member's private artifact.
- Archiving ([ADR 0065](docs/adr/0065-archive-artifacts.md)) follows the delete rule
  (`posts.SetArchived`; agents: their user's artifacts only) and changes no version, revision or
  update time. Lists, counts and search leave archived posts out unless `posts.Archived` asks;
  the filter shows only on search and on library search results. Link readers are never told.
- Team-scoped `posts`/`media` ops take an `Actor{UserID, TeamID}` (both required) and verify
  membership in the same SQL statement by joining `team_members` and `users` (sanctioned
  cross-package read). Never trust a membership the adapter resolved. Reads admit a current,
  enabled member who is the author or reads a published `team`/`link` post (drafts are
  author-only); `/p/` uses
  `posts.GetReadable(user, id)` (membership on the post's own team). Another team's row or another
  member's private row is `ErrNotFound`; an empty user or team is a validation error. Other
  sanctioned reads of identity's tables from `posts`: `teams.default_visibility`
  (`DefaultVisibility`), `users.display_name` (`AuthorName`), `team_members.role` (`Delete`,
  `DeletePrivateByAuthor`) and the revision team-name snapshot. The one sanctioned call from
  identity into posts is `identity.Options.MemberContent` (wired by `app`):
  `RemoveTeamMember` with `deletePrivate` runs `posts.DeletePrivateByAuthorTx` in its removal
  transaction, as the acting team admin. With `[teams]` off only the
  installation team operates and lists show own posts only.
- notify's team fan-out and delivery recheck read `team_members`, `users` (enabled, display
  name) and `teams.name`: sanctioned reads of identity's tables from notify, only for members of
  the post's team.
- OAuth/MCP tokens act as (user, team) from `oauth_connections.team_id`; agents write only their
  user's posts. `authn.Team(ctx)` resolves `/t/{slug}/` for adapters; `account` owns team
  settings, members, invitations and `/join`; `web` owns the team library, search and media.
- Accounts join teams in the transaction that inserts the `users` row (setup: the installation
  team via `store.CreateInstallationTeam`; invitation signup: its team only;
  `store.BootstrapLocal`: the local owner), never on read. Instance admins get no membership or
  content access from creating or recovering a team.
- Team screens (deployed with `[teams]` on only): `web.readablePost` is the one read for `/p/`,
  focus, `/_/artifacts/`, `?view=source` and `/_/source/` (`GetReadable`, then `GetPublic`): whoever
  opens an artifact can view, copy and download its source
  ([ADR 0049](docs/adr/0049-source-over-the-artifact.md)); thumbnails go to anyone
  `GetReadable` admits. Revisions, diffs and mutations stay the author's (delete: or an admin of
  the post's team; any other reader gets 404). Team pages resolve the team only through
  `authn.Team` (slug or last-team cookie, re-checked by membership); an unknown or foreign slug
  is the same 404. Teams off: every `/t/` route is 404 and a team post reads as private to its
  author.

File artifacts ([ADR 0044](docs/adr/0044-file-artifacts.md)):

- Migration 0014 reserves TXT, log, CSV, JSON and image inside posts. The file formats
  are dormant until their individual releases. `posts` owns actor-scoped metadata and exact
  current/revision source references, and `blob` owns bytes under `artifact-files/`.
- File writes check membership and version before blob I/O and recheck in `store.Tx`.
  Attach consumes a reserved key in the same transaction as the post, revision, index
  and any first publish. Keep payloads out of DB text, indexing and startup rerender.
- File sweep uses the existing River queue and retains durable bytes while SQLite upgrade
  snapshots exist. Restore the matching database and storage before resuming cleanup.

Global rules:

- Every team-scoped `posts`/`media` op takes the `Actor` (the session user or the token's user,
  and the team) and filters on it in SQL; per-user ops (personas) take the user id. Never add an unscoped query; the only global ops are `RerenderStale`,
  `posts.GetPublic` (published + link + owner not disabled), `media.OpenPublic` (serve by URL),
  `posts`/`media` `InstanceStats` and `posts.TeamCounts` (aggregate counts, no content) and media's storage maintenance
  (`SweepOrphans`, blob delete jobs: by storage key, never returning content), and posts' file sweep
  (`SweepFileOrphans`, expiry and existence by storage key in `post_file_puts` and
  `post_file_sources` only). File maintenance never reads artifact content or media keys.
- `posts.GetPublic` reads `users.disabled_at` in its own query: the only sanctioned cross-owner SQL
  read besides the membership joins above. It answers only with `posts.Options.PublicReads`, which deployed composition sets; local
  mode leaves it off (`ErrNotFound`). Only a team library (teams on) lists another member's
  posts; otherwise a shared link is the only way in. A disabled owner's images stay served by URL (`media.OpenPublic` ignores account status).
- Link preview cards (`/og/…`, [ADR 0018](docs/adr/0018-link-previews.md)) read only through `posts.GetPublic`,
  on every request; a miss is a plain 404.
- Another team's row or another member's private row is `ErrNotFound`, never "forbidden"; an
  empty user or team is a validation error.
- OAuth connections and consents are per (user, team); verification requires current active
  membership; an MCP token reads and writes only in its team.
- Admins get no cross-user content access (`/admin` sees only `InstanceStats` and `TeamCounts` counts). Personas are
  per user (no team personas), edited only in settings; MCP only lists them.

## Testing

Tests are minimal and cover only the critical surface; required test time stays low
([ADR 0032](docs/adr/0032-minimal-tests.md)).

- Default engine is **SQLite only** (in process, no container): `testkit.Each(t, func(t, env) { … })`
  (or `EachWith`) runs one `sqlite` subtest on a local env; deployed behavior (accounts, sessions,
  OAuth, push, public reads, the deployed adapters) uses `testkit.EachDeployed` (or
  `EachDeployedWith`) on deployed SQLite. Fresh SQLite databases are copies of one migrated
  template per test process (`storetest.SQLitePath`). Create owners with `env.Owner`, branch on
  `env.Local` for mode behavior. Restart tests reopen with `env.Reopen(t)`.
- **Postgres runs only** for: capability contract suites (store `Tx` with SERIALIZABLE retry and
  `AfterCommit`, dialect helpers, `SearchIndex` contract, jobs contract, migrations), invariants
  under concurrent writers (last enabled admin, last enabled team admin, version checks and conflicts, caps, single-send
  push (including team publish fan-out), login throttle, OAuth redemption), and e2e. Those use `testkit.EachEngine` /
  `EachEngineDeployed` (Postgres + SQLite) or `testkit.New` alone for Postgres-only behavior, with
  a comment saying why.
- Keep: one table-driven cross-user isolation test per adapter and per domain read path (another
  user's data is 404 / `ErrNotFound` / empty; with teams (ADR 0042) also another team's row and
  another member's private row) plus the empty-owner and empty-team cases; auth flows (session,
  OAuth code + PKCE and expiry, MCP bearer, admin gating, setup token); sanitizers and security
  boundaries (markdown, SVG, component sandbox/CSP, media CSP/nosniff, link previews of private
  posts and drafts); capability contracts; architecture, design-token and devui example checks;
  e2e storage matrix, teams matrix, teams v1 upgrade, local clean home, concurrent starts.
- Do not add: adapter tests repeating domain validation messages or limits, markup/class/copy
  assertions that are not security relevant, per-path duplicates of an isolation table, tests of
  trivial getters or formatting, more inputs for the same behavior.
- Slow rendering checks (icons, ICNS, diagram cases, OG pixels) skip unless `ARTO_EXTENDED=1` and
  run in `mise run check:extended`; core keeps one Mermaid smoke and one OG card smoke.
- Use **real databases** (`testkit`, or `storetest.Open(t)` / `storetest.OpenSQLite(t)` for
  store-level tests); each Postgres test gets its own database copied from a migrated template,
  so Docker must run. Build users, personas, posts and images with testkit helpers. Do not mock
  the database or the services; fakes are fine only for clocks (`Options.Now`) and ID generators
  (`Options.NewID`). Use `testkit.CheapHash` unless argon2 parameters are the subject; no sleeps
  where a fake clock works.
- Test behavior at package boundaries: service ops for domain, `httptest` for handlers,
  in-memory MCP client for `mcpserver`.
- A new read path needs a row in its package's isolation table, plus an empty-owner case for
  domain ops (team-scoped ops: another team, another member's private row, removed member and
  empty team too).
- Tests must be parallel-safe (`t.Parallel()`) and race-clean (`-race`); no shared files, ports
  or globals.
- A failing test that exposes a real bug is acceptable — do not weaken it to pass.
- SQLite store tests use real, isolated files in `t.TempDir()`.

## Dependencies

- Do not run `go mod tidy` / `go get` while other agents work in the same tree — concurrent
  edits to `go.mod`/`go.sum` race. Ask the owner (or do it in one coordinated step).
- Use Go `tool` deps (`go tool staticcheck`) for Go tooling and the locked pnpm dependencies in `frontend/` for React.

## Artifact metadata

[ADR 0043](docs/adr/0043-artifact-metadata.md) defines title selection, legacy
display titles, validation receipts, metrics and search. All creates go through
`posts`. Updates keep stored titles unless given a nonempty title. Legacy
blanks and snapshots need no backfill. `agentops` shares the `posts.Metadata`
projection. Future file formats use metadata-only search and enter public
format lists when implemented.

## Database migrations

- Migrations are embedded numbered SQL files in `internal/store/migrations` (`NNNN_description.sql`);
  `schema_migrations` records applied versions and `store.Open` applies the rest under an advisory
  lock (instances may start together). `0001_init.sql` is the baseline on both engines and
  `0002_river.sql` holds River's tables ([ADR 0028](docs/adr/0028-reset-baseline.md)).
  A binary older than the schema refuses to start (`store.ErrSchemaTooNew`): run every replica
  at the same version.
- To change the schema, **add a new file with the next number**. From this baseline on, never
  edit, renumber or delete a migration that has shipped: existing databases will not re-run it.
- Each migration runs in a transaction; keep `post_search` (weighted `tsvector`, config
  `arto_search`, written by `posts.NewPostgresIndex`) in sync with `posts` changes. Times are `timestamptz`, flags `boolean`, list
  columns `jsonb`.
- Renderer changes: bump `markdown.Version`; stale rows re-render on startup (`RerenderStale`).
- SQLite (either mode) has a separate migration sequence in `internal/store/sqlite_migrations`.
  Append new numbered SQL files there. They run with foreign keys off and every foreign key is
  checked before commit, so a table rebuild's `DROP` cascades nothing.
  A schema change lands in both sequences. See [storage](docs/storage.md).
- Image bytes never go into a database column again: put them in the blob store under a new
  key before the transaction and delete via a job after the row goes ([ADR 0025](docs/adr/0025-storage-backends.md)).
- River's tables are exported River migrations in both sequences (`0002_river.sql`); `schema_migrations` is the only ledger and River's migrator never runs.
  River schema upgrades: bump `river`, `riverdriver/riverdatabasesql` and
  `riverdriver/riversqlite` together (one go.mod step); for each new River main migration `N`
  add the next numbered file in each sequence with the output of
  `go run github.com/riverqueue/river/cmd/river@<new version> migrate-get --version N --up`
  (SQLite: add `--database-url sqlite://`), with the header comment naming version and command.
  `TestRiverMigrationsExported` (`internal/jobs`) fails until every migration the pinned drivers
  embed appears verbatim. Postgres skips River's version 1 (its own ledger); SQLite includes it
  because River's SQLite 005 rebuilds that table.
- Component writes validate through `markdown.ValidateComponents`; tolerant `Render` keeps legacy invalid fences from breaking startup. Never execute authored code in the parent page or permit same-origin access in the component sandbox.

## UI

- Go pages use `html/template`, embedded CSS and optional vanilla JS. Keep them usable
  without JS. The Tailwind v4 standalone CLI builds `app.css` (`mise run css`).
- [ADR 0055](docs/adr/0055-react-app.md) uses React for the signed-in and local app; there is no
  Go version of these screens. Use separate documents for settings and admin to preserve
  their stricter CSP. Keep anonymous reads and auth in Go. A settings or admin form post that
  does not redirect (refused, or a new one-time link) answers with the React document and a
  `ui.FormResponse`; never put a password in one.
  Keep protected downloads and workers versioned. Only the sandbox runs authored HTML.
- In `frontend/`, use React 19, strict TypeScript, lazy TanStack Router file routes,
  TanStack Query and shadcn components built on Base UI. Use the shared Tailwind 4 tokens.
  Vite builds hashed assets for `/static/spa/`. Go embeds them and resolves the manifest.
- Change `frontend/api/openapi.json` with the Go handlers, regenerate
  `frontend/src/api/generated.ts` and cover access boundaries. Keep API data private,
  scoped to the current user and team. Keep authorization and sanitization in Go.
  Update the [route map](docs/architecture.md#react-app) whenever ownership changes.
- [DESIGN.md](DESIGN.md) is the design source of truth (tokens, type, components);
  [PRODUCT.md](PRODUCT.md) describes audience and intent. Follow them; update DESIGN.md with
  any intentional design change.
- Go adapters build their templates with `ui.MustParsePages` and render through `Pages.Render`; the
  common `<head>` and the logo mark are the `ui-head` and `ui-mark` partials. A cancelled request
  (`ui.ClientGone`) writes nothing.
- Tokens live in `internal/ui/css/tokens.css` in three tiers: primitives (private to the file),
  semantic `@theme` tokens (`--color-*`, `--text-*`, `--tracking-*`, `--leading-*`,
  `--spacing-1…8`, breakpoints) and component tokens. Rules use `var(--token)`; templates may use
  token utilities for layout. Never write a literal colour, font size, tracking, leading or
  duration outside `tokens.css`, an arbitrary value (`p-[13px]`), `dark:` or an opacity modifier;
  `internal/ui/design_test.go` fails with the token to use. Add a token instead.
- In Go templates, build controls and states from the partials in `internal/ui/templates/components.html`
  (`{{template "ui-btn" (props "label" "Save" "variant" "primary")}}`; icons via `{{icon "name"}}`)
  instead of hand-written markup; each partial documents its props and `mise run ui` shows every
  variant with its source. A new partial or variant gets an example in
  `cmd/devui/templates/components.html` (a test fails otherwise).
- Write class names literally in TSX and templates (`{{if .X}}card--cover{{end}}`, never `card--{{.Kind}}`)
  so Tailwind and the class check can see them.
- Stylesheet sources: `base.css` (reset, prose, syntax) in layer `base`; `components.css` (shared)
  and `site.css` / `admin.css` / `account.css` (surface components) in layer `components`.
- Shared assets live in `internal/ui`; reference them via the fingerprinted asset helper. Relative
  `url()` in CSS and relative ES module imports under `js/` are fingerprinted automatically.
- ```` ```mermaid ```` fences compile to inline SVG at write time (`internal/diagram`, Ondine,
  [ADR 0008](docs/adr/0008-ondine-diagrams.md)); `.ondine-diagram` in `components.css` themes them via
  `--ondine-*`. Upgrading Ondine: replace `ondine/all.wasm`, update `VERSION.txt`, bump `markdown.Version`.
- OG card layout or font changes: bump `ogimage.Version` so cached images and `og:image` URLs refresh.
  What unfurls (and what never does: private posts, drafts) is decided only in
  `internal/linkpreview`; card routes re-check visibility on every request.

## Conventions

- Errors: domain returns `posts.ErrNotFound`, `ErrConflict`, `*ValidationError`; adapters map
  them to HTTP status / MCP tool errors. Wrap with `%w`; don't log and return.
- Validation messages are complete (limits included) so adapters show them as is; adapters
  never copy a domain limit or rule, nor parse error text. Distinct outcomes get a sentinel.
  Limits agents are told about (MCP tool descriptions, posting guide) are exported by `posts`/`media`
  and `mcpserver` tests assert its text against them.
- The agent plugin lives in `flexdinesh/arto-plugins` ([docs/plugins.md](docs/plugins.md)); its skills
  name MCP tools and fields, so renaming one needs a matching plugin release.
- The local `arto` skill is `skills/arto/SKILL.md`, installed with `npx skills add flexdinesh/arto
  --skill arto -g` ([ADR 0033](docs/adr/0033-agent-setup-with-skills-cli.md)); e2e runs its CLI
  examples. Agent setup text (skill command, AGENTS.md/CLAUDE.md instructions, MCP commands) lives
  only in `internal/agentsetup`; the site's `docs/agents` page repeats all of it, and README
  and `docs/plugins.md` repeat parts of it. Its tests fail on drift.
- Logging: `log/slog`, structured, injected via options — no package-level loggers.
- Context first; no goroutines without an owner that stops them on shutdown.
- Identity comes from `authn.User(ctx)` (the session cookie) or the MCP token info (`/mcp`). Domain admin ops take the acting user id and enforce roles
  themselves (`identity.ErrForbidden`). Never trust identity from request params.

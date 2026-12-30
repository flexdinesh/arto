# Storage and configuration

To run a server, read [Self-host](../site/src/pages/docs/self-host.mdx). Every
setting is in [Configuration](../site/src/pages/docs/config.mdx). This page
covers what each storage choice means and how it works inside.

Arto keeps its data in a database and uploaded image bytes in a files store.
One TOML file picks both ([ADR 0025](adr/0025-storage-backends.md)):

- `[storage.data]`: `sqlite` (default) or `postgres`.
- `[storage.files]`: `filesystem` (default), `s3` (any S3-compatible service)
  or `memory` (in the process, lost when it exits: for tests and throwaway runs).

Files go through `internal/blob`, one store over
[gocloud.dev/blob](https://gocloud.dev/howto/blob/) with its `fileblob`,
`s3blob` (aws-sdk-go-v2) and `memblob` drivers.

The mode (`local` or `deployed`) is the access model, persisted in the database
when it is first claimed ([ADR 0023](adr/0023-instance-mode.md)). It is
independent of the backends: every mode × data × files combination starts.
Each combination has limitations. They are documented here and never blocked
at startup.

## Combinations and limitations

A combination keeps the limitations of each part it uses.

| Mode | Data | Files | Replicas and rollout | Back up |
| --- | --- | --- | --- | --- |
| deployed | `postgres` | `s3` | Many replicas, rolling updates | `pg_dump` or provider snapshots, plus bucket versioning or replication |
| deployed | `postgres` | `filesystem` | One node, or many with one shared ReadWriteMany volume for `path` | `pg_dump` plus the files directory |
| deployed | `sqlite` | `s3` | One process per database file, ReadWriteOnce volume, `Recreate` rollouts | File snapshot of the database, plus the bucket |
| deployed | `sqlite` | `filesystem` | One process, one volume, `Recreate` rollouts | File snapshot of the database and files directory together |
| local | `sqlite` | `filesystem` | Default. One service per OS user | [Upgrade snapshots](#upgrade-snapshots) plus `files/`; `config.toml` |
| local | `sqlite` | `s3` | One service per OS user | Upgrade snapshots plus the bucket |
| local | `postgres` | either | One service per OS user | `pg_dump` before upgrades; no upgrade snapshots ([local mode on Postgres](#local-mode-on-postgres)) |

Limitations by part:

| Part | Limitation |
| --- | --- |
| data `sqlite` | One process per file. Nothing stops a second process: SQLite's locks keep the file consistent, but rolling updates are not supported. The database directory must be owner-only (`0700`), so a Kubernetes volume root with `fsGroup` needs a subdirectory. |
| data `postgres` | The role needs `CREATE` on the database for the first migration (it creates the trusted `unaccent` extension). Run every replica at one version: an older binary refuses a newer schema (`store.ErrSchemaTooNew`). Local mode on Postgres gets no upgrade snapshots, and release `install` and `update` cannot check its schema. |
| files `filesystem` | One node unless the directory is a shared volume. The directory must be writable; it is made owner-only. Writes are not fsynced: a power loss within seconds of an upload can lose that image's file while its database row survives. |
| files `s3` | Needs get, put, delete and list. Media is still served through the app, never by presigned URL or CDN. Nothing moves an existing `filesystem` directory into a bucket. |
| files `memory` | Every image file is lost when the process exits, while its database row stays. One process. Only for tests and throwaway runs. |
| any | While a SQLite upgrade snapshot exists, deleted images keep their blobs (see [image files](#image-files)). |

## Configuration reference

**[Every key, default and rule](../site/src/pages/docs/config.mdx)**, with a full
example. `internal/config` defines them; change both together.

Details beyond that page:

- The deployed app reads the file named by `arto -config <path>`, its only flag,
  and exits with status 2 without it.
- The local service reads `<data dir>/config.toml`. When the file is missing, the
  first start writes a default one atomically, mode `0600`, under the data lock.
  It must be a regular file, not a symlink, that only its owner can write.
- `arto config check [-config <path>]` prints the resolved configuration with
  defaults applied, paths absolute and secrets redacted. It never writes a file.
- `base_url`, `log_level`, `[server]`, `[site]`, `[auth]` and `[openai]` are
  errors in a local file. It accepts `[teams]` only with `enabled = false`.
- `${VAR}` expands after parsing, in string values only, never in numbers, keys
  or table names. A variable that is set but empty expands to nothing. There are
  no `ARTO_*` setting variables and no per-setting flags.
- A database keeps the mode it was first claimed for. Another one fails with
  `store.ErrModeConflict`.
- `PG*` variables such as `PGPASSWORD` fill unset fields of `storage.data.url`.
- Password signup is not configuration. Admins set it at `/admin/settings`, and
  it is stored in the database ([ADR 0014](adr/0014-admin-signup-settings.md)).

### React app

The local owner and signed-in users need JavaScript for the library, artifacts, groups,
media, settings and admin. Go serves [anonymous and authentication pages](architecture.md#react-app). Node and pnpm are only needed to build the assets.
Startup checks the embedded entry and its dependent modules.

Earlier versions could restore server-rendered pages with `react = false` under
`[ui]`. Those pages are gone. A file that still sets `ui.react` loads, with a
warning at startup and from `arto config check`. See
[ADR 0055](adr/0055-react-app.md).

### Telemetry

`[telemetry]` is off by default ([ADR 0031](adr/0031-telemetry.md)). On, arto exports
OpenTelemetry traces (OTLP/HTTP only) and metrics (OTLP/HTTP, Prometheus or both) for HTTP
requests (span and metrics named by route, such as `GET /p/{id}`; the request path, query and
headers are never recorded; `/healthz` and `/readyz` are skipped), SQL statements (query text
without arguments; spans only inside a traced request, job or startup; pool statistics), River
jobs (`river.work/<kind>` spans linked to the request that enqueued them, insert and work
metrics), blob store calls (gocloud.dev's own instrumentation), and, with Prometheus, Go runtime
and process metrics. Standard `OTEL_*` exporter variables still apply where these keys leave a
setting open (for example `OTEL_EXPORTER_OTLP_TIMEOUT`). Shutdown flushes pending data within 5s
after the job queue and storage close.

### Teams

`[teams] enabled` turns on many teams in deployed mode
([ADR 0042](adr/0042-teams.md)). It is read at start, and every replica logs
`teams configuration` with the value. Replicas share the database, so all of them
need the same one: stop the whole fleet, change the file everywhere, then start
again. A rolling restart would leave old replicas serving team access. The
[operator guide](teams.md) covers the rest.

## Local SQLite

`arto.db` holds the local owner's library: artifacts, revisions and image
metadata. Image bytes live in `files/` beside it. Desktop and headless use the same file in the
[per-user data directory](local-service.md#locations). Uninstall retains the
database, `files/`, `config.toml`, snapshots and logs. A reinstall with the same data path
reuses the library. See [local installation and recovery](install.md#recovery).

`config.toml` in the data directory chooses the engines
([local configuration](local-service.md#configuration)). The default is
`[storage.data] backend = "sqlite"`, `path = "arto.db"`; another path moves the
database, its sidecars and its `backups/` snapshot directory together, and the
commands below then name that file. Back up `config.toml` and `files/` with
the database. `backend = "postgres"` with a `url` runs local mode on Postgres
instead (see [local mode on Postgres](#local-mode-on-postgres)). `[storage.files]`
defaults to `backend = "filesystem"`, `path = "files"`; `s3` keeps them in a
bucket instead ([S3-compatible storage](#s3-compatible-storage)).

`internal/store.OpenSQLite(ctx, path)` opens the file in a dedicated, owner-private
directory on a local filesystem. It creates missing directories with mode `0700`
and the database with mode `0600`. An existing database directory and files,
including SQLite sidecars, must grant no group or other permissions. SQLite uses
WAL so readers can continue during a write. Both pools enable foreign keys and
wait up to five seconds for database locks. The read pool opens the database
read-only. The write pool has one connection and transactions acquire the SQLite
write lock with `BEGIN IMMEDIATE` before running their callback. Hooks the callback
registers with `WriteTx.AfterCommit` run after the commit, on both engines. [SQLite WAL](https://sqlite.org/wal.html)

The job queue (`internal/jobs`, River's SQLite driver) runs on that same write
connection: its fetches, completions and maintenance queue behind app writes,
so there is no second writer and no `SQLITE_BUSY` between them. Local mode
runs media's blob cleanup on it.

Local migrations have their own `schema_migrations` ledger and live in
`internal/store/sqlite_migrations`, from the `0001_init.sql` baseline
([ADR 0028](adr/0028-reset-baseline.md)). `users` and the singleton `installation`
row (mode, owner ID, bootstrap completion, installation team) have the same columns and
constraints as on Postgres; the local owner is a user without an email, with
role `admin`. First boot (`store.BootstrapLocal`) sets the mode, owner and
initial content in one transaction, on either engine; a database another mode
claimed fails with `store.ErrModeConflict`. Timestamps are UTC Unix microseconds and booleans are
integers. The FTS5 triggers update `posts_fts` in
the same transaction as content writes, so the SQLite `posts.SearchIndex`
(`NewSQLiteIndex`) writes nothing itself. Its search joins the rowid to
`posts.seq` and scopes matches to what the actor reads in its team; `posts`
then hydrates the hits with its own team-scoped query.

`0002_river.sql` adds River's tables (`river_job`, `river_leader`,
`river_queue`, `river_notification` and an unused, empty `river_migration`),
exported verbatim from River; River's own migrator never runs.

The baseline also holds the deployed-mode tables with the same columns and
constraints as on Postgres: `password_credentials`, `google_identities`,
`sessions`, `invites`, `tokens`, `instance_settings`, `setup_token`, the
`oauth_*` tables, `push_keys` and `push_subscriptions` (JSON lists as text,
hashes and OAuth snapshots as blobs). Local mode never writes them.

Migrations run with foreign keys off: the runner sets the pragma on the single
write connection before `BEGIN` (it is a no-op inside a transaction), confirms
it inside, and fails the upgrade if `pragma_foreign_key_check` finds any
violation before commit. That lets a migration rebuild a table the
[SQLite way](https://sqlite.org/lang_altertable.html#otheralter) without its
`DROP` cascading. Foreign keys are on again afterwards, even after a failed
upgrade.

Opening a newer schema returns `store.ErrSchemaTooNew`. Databases from before
the baseline are not upgraded: reset them ([ADR 0028](adr/0028-reset-baseline.md)).

## Image files

`blob.OpenFilesystem` (gocloud `fileblob`) keeps each uploaded image in
`files/` under a random storage key that `images.storage_key` names: key
`media/<id>` is the file `files/media/<id>` (mode `0600`) beside a JSON
`media/<id>.attrs` sidecar holding its content type. The directory and every
directory under it are `0700`. An upload writes `<key>.<hex>.tmp` beside the
target and renames it into place. Nothing is fsynced: a power loss within
seconds of an upload can lose that file while its row survives. A crash
mid-upload can leave a `.tmp` file behind; it is never listed or served, and
removing it by hand is safe. An image whose last owner deletes it is removed
by a background job after the commit; an hourly sweep removes files no row
references that are older than 24 hours (an upload interrupted between
writing the file and committing the row).

While any upgrade snapshot exists in `backups/`, neither deletes files: a
restored snapshot may name images deleted since. Delete old snapshots you no
longer need to let the sweep reclaim that space.

## S3-compatible storage

`[storage.files] backend = "s3"` keeps image bytes in one bucket through
`blob.OpenS3` (gocloud `s3blob` on aws-sdk-go-v2), in either mode and with
either database.
Media is still served through the app, with its CSP and `nosniff` headers; the
bucket never needs to be public and no presigned URLs are issued.

| Service | `endpoint` | `region` |
| --- | --- | --- |
| AWS S3 | `https://s3.<region>.amazonaws.com` | the bucket's region |
| Cloudflare R2 | `https://<account id>.r2.cloudflarestorage.com` | `auto` |
| MinIO / self-hosted | `http://minio:9000` (or https) | the server's, often `us-east-1` |

- Addressing: virtual-hosted (`bucket.host`) for AWS and Google endpoints,
  path-style (`host/bucket`) for every other endpoint, so MinIO, R2 and other
  self-hosted servers work without DNS per bucket.
- An empty `region` is taken from an AWS endpoint's host name
  (`s3.<region>.amazonaws.com`), else `us-east-1`, which MinIO, R2 and most
  S3-compatible services accept.
- Requests carry checksums only where S3 requires them, since many
  S3-compatible services reject the AWS SDK's default trailing checksums.
- Keys come only through `${VAR}` expansion and are never logged. Without
  keys, requests are anonymous; environment variables, shared credential
  files and instance credentials are never read.
- The keys need get, put and delete on objects and list on the bucket (the
  orphan sweep lists `prefix`). An R2 API token with Object Read & Write on the
  bucket is enough.
- Startup lists one key under `prefix` (15 second limit) and fails, naming the
  bucket and endpoint, when the endpoint, credentials, bucket or list
  permission is wrong.
- Objects are `<prefix><storage key>`, with the content type in user metadata
  `arto-content-type` (and as the object's `Content-Type`). Objects under `prefix` whose names are not storage keys
  are ignored, never deleted.
- Reads stream from S3 with no buffering. Opening an image sends a HEAD
  (size, content type); the first read sends a GET from the current offset, so
  a whole image or a `Range` request to `/media/` costs two requests.
- Deletes and the orphan sweep work as with the filesystem; upgrade snapshots
  hold them the same way.
- Nothing moves files from a `filesystem` directory to a bucket yet.
- Back up the bucket together with the database, for example with bucket
  versioning or replication.

## Upgrading to the Page format

Schema 12 renames `article` to `page` for existing artifacts and all their revisions.
Stop older replicas before starting the new version. SQLite needs space for its
upgrade snapshot and temporary copies of the posts and revisions tables.
Update CLI scripts, MCP clients and saved library filters to use `page`.
The old format value is rejected. Artifact URLs and revision numbers stay the same.

Schema 13 adds `mermaid` to the formats accepted by posts and revisions. SQLite
rebuilds both tables, preserving post sequence numbers and the search index.

## Artifact files and backups

The private file layer ([ADR 0044](adr/0044-file-artifacts.md)) stores original
bytes under `artifact-files/original/` within `[storage.files]`.
Image derivatives use `artifact-files/preview/`. Preserve the entire
`artifact-files/` prefix, including the reserved `artifact-files/index/`
prefix, alongside `media/` and the database backups.
Treat backups as private originals, including artifacts and revisions later
deleted from the live library.

The hourly sweep checks only reservation expiry and reference existence by
storage key in `post_file_puts` and `post_file_sources`. It reclaims unattached
and deleted file bytes after a 24-hour grace period. Existing SQLite upgrade
snapshots retain permanent blobs, since a restored revision may name them.
Postgres operators need a matched database and blob backup. Quiesce writers
and workers for the backup, or retain consistent versions of both stores.
In-flight upload parts are temporary. Restart an interrupted transfer if its
staging state or parts are missing after restore.

Memory-backed bytes are temporary and local to one process. A restart loses
them, and a different replica cannot read them. A backed-up database may still
describe a file whose byte copy is unavailable. Missing bytes are reported
separately after authorization.

### Upgrade a deployment

Before opening traffic on the first release with the file formats, back up both
stores and drain and stop every old replica and its jobs. Start capable
binaries with the same configuration across the fleet. Wait for readiness
after migration, then reopen reads and writes. Verify library search, an
authorized original download and a CLI or MCP write against the new fleet.
A replica already running an earlier binary may still be accepting traffic
when another replica migrates the schema. The schema guard checks when a
process opens the database.

### Recover an unavailable original

If the reader reports a changed version, reload and retry the download.
If a current or historical original is still unavailable, check the
configured backend, path or bucket prefix, and permissions. Verify the
recovered original against its recorded size and SHA-256 in a private restore
environment before restoring service. The database stores descriptors,
hashes and references. Recovering those rows alone cannot recover original
bytes. If the author can supply a replacement, saving it creates a new
revision. Historical downloads still require the original backup bytes.

### Roll back across the file upgrade

For rollback, stop writers and jobs, preserve the current database and blob
store for recovery, then restore the compatible older database with the
matching storage before running the older build. On SQLite, retain the
published snapshot and its durable blobs until recovery is verified.
Migration 0014 and its successors are forward-only. The older binary refuses
to start against a newer schema. Restore the pre-upgrade snapshot with its
matching storage. Post-upgrade changes are present only in the newer copy.
Keep both copies until recovery is verified, and verify restored files before
reopening traffic or retiring snapshots.

## Upgrade snapshots

Before any pending migrations on an existing local schema, the store takes a
consistent snapshot with `VACUUM INTO` while holding the write lock. It includes
committed WAL content. The resulting standalone file is published as
`backups/arto-schema<N>-<UTC time>-<suffix>.db` beside the database. Snapshots
are owner-private and retained until manual cleanup. A fresh or current database
needs no snapshot. If taking or syncing a snapshot fails, startup returns an
error before applying schema changes. All pending SQL and ledger changes commit
in one transaction. [SQLite VACUUM](https://sqlite.org/lang_vacuum.html)

## Restore with the service stopped

1. Quit Arto Desktop. Use `arto service stop` for a managed service or Ctrl-C
   in the foreground service's terminal. Close any other process using the database.
   Keep desktop, CLI and MCP clients closed so they cannot start the service
   during recovery.
2. In the private data directory, copy the chosen snapshot to a temporary
   file. Check its integrity and schema version. Expect `ok`, no foreign-key
   rows, and the pre-upgrade version in the filename. The `sqlite3` CLI is
   only needed for the manual checks.

   ```sh
   umask 077
   candidate=$(mktemp ./arto-restore.XXXXXX)
   cp backups/arto-schema1-CHOSEN.db "$candidate"
   sqlite3 -readonly "$candidate" \
     'PRAGMA integrity_check; PRAGMA foreign_key_check; SELECT max(version) FROM schema_migrations;'
   ```

3. Preserve the original database and all of its sidecars together in a
   private recovery directory. Move the verified candidate into place.
   Run this in the same shell. Use the actual database filename if it differs
   from `arto.db`. If any move fails, stop and inspect the recovery directory
   before starting Arto.

   ```sh
   (
     set -e
     test -s "$candidate"
     recovery=$(mktemp -d ./arto-recovery.XXXXXX)
     for file in arto.db arto.db-wal arto.db-shm arto.db-journal; do
       if [ -e "$file" ]; then mv "$file" "$recovery/"; fi
     done
     chmod 600 "$candidate"
     mv "$candidate" arto.db
   )
   ```

4. Leave `files/` in place: while the snapshot exists no durable image or artifact file it names
   has been deleted. Files added after the snapshot are not named by the
   restored database; the sweep removes them once no snapshot remains. Do not
   move or replace `files/` with an older copy.
5. Start a build compatible with the restored version. Starting a newer
   build will retry the upgrade and take another snapshot. Keep the recovery
   directory until you verify the restored content. The restored library
   reflects the snapshot's point in time.

## Deployed mode on SQLite

`arto -config <path>` with `mode = "deployed"` and `[storage.data] backend =
"sqlite"` runs the web app on one SQLite file with River's SQLite driver and
the FTS5 search index.

The first start claims an unclaimed database for deployed mode; a database
local mode claimed refuses it with `store.ErrModeConflict`. Accounts, sessions,
OAuth, push and public links behave as on Postgres. Put the database in its
own owner-private directory (a subdirectory of the volume, created `0700`):
`OpenSQLite` refuses a directory with group or other permissions, such as a
Kubernetes volume root with `fsGroup`.

Limitations: one process and one replica per database file, on a
ReadWriteOnce volume, with `Recreate` rollouts. Nothing stops a second
process; SQLite's locks keep the file consistent, but rolling updates are not
supported. Back up the database
together with `files/` by file snapshot. Upgrades take the snapshots above;
restore them the same way with the web app stopped.

## Local mode on Postgres

With `[storage.data] backend = "postgres"` the local service opens the
Postgres database at `url` with River's Postgres driver and the `tsvector`
search index, then claims an unclaimed database for local mode exactly as on
SQLite. A database the deployed web app claimed, or one that already held
users or content before migration `0013`, is deployed and refuses local mode.
Limitations: release `install` and `update` cannot inspect or snapshot a
Postgres schema. The store refuses a schema newer than the build when the
service starts, and a failed upgrade keeps the new build instead of restoring
the previous one; back up the database with `pg_dump` before upgrading. Image
files stay in `[storage.files]`; back that directory up with the dump. No
upgrade snapshots exist, so deleted images' files are removed right away.

## Deployed mode on Postgres

With `[storage.data] backend = "postgres"` the web app is stateless: replicas
share the database and run River's Postgres driver and the `tsvector` search
index. Each start applies pending migrations under an advisory lock, so
replicas can start together. River elects one leader for periodic jobs such as
the orphan sweep. With `[storage.files] backend = "s3"`, replicas share the
bucket and rolling updates work. With `filesystem`, every replica needs the same
directory: run one replica, or mount one ReadWriteMany volume.

Back up the database while the server runs, together with the files store:

```sh
pg_dump --format=custom --file="arto-$(date +%F).dump" "$ARTO_DATABASE_URL"
```

### Multiple replicas

Replicas share everything that decides behavior through the database:
sessions, tokens, OAuth state (including the HMAC key), invites, the setup
token, instance settings, VAPID keys, push subscriptions, jobs (River leases
and leader election) and, with `[rate_limit]` on, its counts (`login_throttle`: attempts per
hashed key in 15-minute windows, counted in a write transaction before the
password check, so concurrent attempts on any replica cannot pass 10).
Per-process state is limited to what is safe to diverge:

| State | Where | Why it is safe |
| --- | --- | --- |
| Password signup setting snapshot | `identity.CurrentSettings`, re-read every 15s | Only picks which forms a page shows; signups re-read the row in their transaction |
| Readiness flag | `server` | Describes this process to its own probe |
| Card render dedup | `web` `cardRenderer` | Collapses concurrent renders of one card; keeps nothing after answering |
| Site card, fonts, Mermaid engine, templates, icons | `web`, `ogimage`, `diagram`, `ui` | Derived from the binary and config; identical on every replica of a version |
| Dummy password hash | `identity` | Random per process; only equalizes timing for unknown emails |
| OAuth replay set | `identity` `oauthTransaction` | Lives for one transaction |

Replicas must also run the same configuration where it decides behavior,
including `[teams] enabled`: switching it needs a coordinated stop and
restart ([teams](#teams)).

MCP runs stateless (`mcp.StreamableHTTPOptions.Stateless`), so any replica
answers any request. The Google flow and OAuth browser binding live in
cookies, so the callback may reach another replica.

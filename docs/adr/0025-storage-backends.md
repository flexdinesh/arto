# 0025. Storage backends independent of mode

Status: accepted; fully shipped (see [As shipped](#as-shipped)). Date: 2026-12-09. Amends [ADR 0023](0023-instance-mode.md) (mode no longer
implies an engine) and [ADR 0013](0013-postgres.md) (Postgres only for deployed, push leasing, configuration).
Amended by [ADR 0028](0028-reset-baseline.md): `arto files migrate` and the legacy read source are gone.
Amended by [ADR 0029](0029-two-stateful-dependencies.md): blobs are one `internal/blob` store on
gocloud.dev/blob (filesystem, S3 on aws-sdk-go-v2, memory), not minio-go and a hand-written
filesystem store.
Amended by [ADR 0030](0030-events-on-river.md): first-publish notifications (Web Push and the native
outbox) are River jobs enqueued in the publish transaction.
Amended by [ADR 0042](0042-teams.md): the search index and media library are scoped to a team
(membership joined in SQL), not to an owner.

## Context

Before this decision the product mode picked the storage engine:

- Deployed mode runs on Postgres with the full schema (`internal/store/migrations`). Local mode
  (desktop, headless service) runs on SQLite with a content-only schema
  (`internal/store/sqlite_migrations`).
- Domain code branches on `store.DB.IsSQLite()`: 8 branches in `internal/posts`. Some cover
  engine differences (search index writes, FTS5 vs `tsvector` match and snippet SQL, `post_search`
  sequence lookup). Others are product gating: `GetPublic` and `PublicFeed` return nothing on
  SQLite because local mode has no public links.
- Image bytes are a `bytea` (Postgres) or `BLOB` (SQLite) column in `images`, so the database
  grows with media and every image read goes through the database.
- Web Push deliveries use a hand-written leased queue: `push_jobs` rows claimed with
  `leased_until` and `FOR UPDATE SKIP LOCKED` (`internal/notify/worker.go`). Local native publish
  notifications use a separate at-most-once `native_publish_outbox` (`internal/store/native_notify.go`).
- Configuration is spread over `ARTO_*` environment variables and per-setting flags.

Operators want a small self-hosted deployment on one SQLite file, and a local install may want
Postgres or object storage. Tying the engine to the mode blocks both, and the mixed engine/product
branches make each new feature decide both questions in domain code.

## Decision

### Mode and backends are independent

- Product mode (`local` or `deployed`) is the access model only. It stays persisted per database
  ([ADR 0023](0023-instance-mode.md)); a database never changes mode.
- Configuration chooses the engines: data on `sqlite` or `postgres`, files on `filesystem` or
  `s3`. Every combination of mode, data and files backend is allowed. Limitations are documented
  (see Consequences), not blocked at startup.

### Configuration is one TOML file

- Parsed with `github.com/BurntSushi/toml`. Deployed mode requires `arto -config <path>`, the only
  remaining flag. Local mode reads `<data dir>/config.toml` and, when missing, writes a default
  one on first boot (file mode `0600`, owner-private directory).
- Strict keys: an unknown key is an error.
- `${VAR}` expansion applies only inside string values, after parsing. An unset variable is an
  error naming the key and the variable. `$${` escapes a literal `${`.
- Secrets arrive only through expansion and are never logged.
- All settings move into the file. No backward compatibility with `ARTO_*` variables or
  per-setting flags: there were no users yet.
- Defaults: data `sqlite`, files `filesystem`. Relative paths resolve against the config file's
  directory (in local mode, the data dir).

Shape:

```toml
mode = "deployed"            # local | deployed
base_url = "https://arto.example.com"
log_level = "info"

[server]
addr = ":8080"
shutdown_drain = "5s"
cookie_namespace = ""       # optional

[site]
name = "arto"
description = "..."

[storage.data]
backend = "postgres"         # sqlite | postgres
path = "arto.db"             # sqlite
url = "${ARTO_DATABASE_URL}" # postgres
max_conns = 10

[storage.files]
backend = "s3"               # filesystem | s3
path = "files"               # filesystem
bucket = "arto"
endpoint = "https://s3.example.com" # http(s) URL without path; http for local MinIO
region = "auto"
prefix = "media/"
access_key_id = "${S3_ACCESS_KEY_ID}"
secret_access_key = "${S3_SECRET_ACCESS_KEY}"

[auth.google]
client_id = "${GOOGLE_CLIENT_ID}"
client_secret = "${GOOGLE_CLIENT_SECRET}"

[openai]
apps_challenge = "${OPENAI_APPS_CHALLENGE}"
```

### Shared SQL, capability interfaces for real differences

- Plain CRUD stays shared, portable SQL with the small dialect helpers in `store` (`TimeArg`,
  `ScanTime`, error classification). No ORM and no per-table repository interfaces.
- Where engines genuinely differ, a capability interface is defined on the consumer side and app
  composition picks the implementation:
  - `posts.SearchIndex`: FTS5 on SQLite, weighted `tsvector` on Postgres.
  - Blobs: `internal/blob` with filesystem (`blob/fsblob`) and S3 (`blob/s3blob`, `minio-go`)
    implementations (since [ADR 0029](0029-two-stateful-dependencies.md): gocloud.dev/blob
    drivers). The S3 contract runs against versitygw: official MinIO images are no longer
    published.
  - Jobs: River (`riverqueue`) behind a thin arto `jobs` interface.
  - `store.WriteTx`: a wrapper around `*sql.Tx` with `AfterCommit(func())`.
- Engine checks (`IsSQLite`) live only in `store` and engine-adapter files. Product gating, such as
  unlisted links (`posts.Options.PublicReads`), belongs to mode wiring, not to an engine check.

### Search then hydrate

`posts.SearchIndex` returns matching post references with rank and snippet for one owner. `posts`
then hydrates them with its own owner-scoped SQL. The index owns only what differs (tokenizing,
matching, ranking, snippets); ownership filters, visibility and the post shape stay in one shared
query, so a new index cannot widen what a search returns and the cross-user isolation tests cover
both engines through one code path.

### Jobs on River

Postgres uses `riverdatabasesql`; SQLite uses `riversqlite` on the store's single write connection.
River's SQL is exported with `river migrate-get` into arto's own migration sequences, so arto's
`schema_migrations` ledger stays the only one and River tables migrate with everything else.

River replaces the hand-written leased queue because it already provides what arto needs on both
engines: transactional enqueue in the same transaction as the domain write, retries with backoff,
unique and periodic jobs (orphan sweep), leasing across replicas on Postgres, and graceful
shutdown. Keeping our own queue would mean re-implementing those for SQLite too.

The local native publish outbox (at-most-once) stays as is, not on River: its delivery semantics
differ and it already works inside the local transaction. (Reversed by
[ADR 0030](0030-events-on-river.md): native notices are `native_notice` jobs.)

### Blobs outside the database

- Agents upload images through MCP (base64). Accept png/jpeg/gif/webp only (sniffed, no SVG),
  at most 5 MiB. Images are served at `/media/{id}.{ext}` with immutable caching, `nosniff` and a
  sandbox CSP. Markdown may also reference external http(s) images, which the browser loads
  directly; the server never fetches remote URLs (no SSRF surface).
- The public image id stays content-addressed (sha256 prefix): uploads dedupe and URLs cache
  immutably.
- The storage key is opaque, random per stored copy and never reused. With a content-derived key,
  deleting the last owner's image while another upload of the same bytes is in flight can remove
  the object the new row points to. A fresh key per copy means a delete only ever removes an
  object no committed row references, so the delete/re-upload race cannot lose data.
- Put the blob before the transaction that inserts the row. After the row is removed, a River job
  deletes the blob. A periodic orphan sweep, with a grace period longer than any upload
  transaction, removes blobs whose row never committed.
- Media is always served through the app (CSP, `nosniff`). No presigned URLs or CDN now.
- The current database `bytea`/`BLOB` column is only a legacy read source for `arto files migrate`.

### Testing

Follow AGENTS.md. Domain tests run on both engines (`testkit.Each`; deployed behavior
`testkit.EachDeployed`). Each capability
interface gets a contract suite run against every implementation. Tests run locally through mise
(`mise run check:pr`) before a PR.

## Consequences

Each part keeps its own limitation; a mixed combination keeps every part's limitation.

| Backend | Limitation |
| --- | --- |
| data `sqlite` | One process and one replica, on a ReadWriteOnce volume, with `Recreate` rollouts; back up by file snapshot ([local storage](../storage.md)). |
| files `filesystem` | One node, or a shared volume across nodes; back it up together with the database. |
| data `postgres` + files `s3` | Multi-replica; rolling updates; ordinary database and bucket backups. |
| mixed (for example `postgres` + `filesystem`) | Allowed; the deployment is limited by its most restrictive part. |

- Domain code stops asking which engine it runs on. New features add shared SQL or extend a
  capability interface; gating by mode lives in composition.
- Every capability needs an implementation and a contract suite per engine; the test matrix grows.
- River adds a dependency and its tables to both migration sequences; River upgrades re-export its
  SQL as new numbered migrations.
- Files outside the database mean two stores to back up and keep consistent; the orphan sweep and
  post-commit deletes bound the drift.
- Configuration breaks cleanly: existing env-based deployments must move to a config file.
- Every combination is documented with its limitations and backups in
  [storage and configuration](../storage.md#combinations-and-limitations), and the e2e suite runs
  the built binary in deployed mode on all four data × files combinations.

## As shipped

Everything above shipped. Where the implementation differs from or sharpens the decision:

- **Test S3 server.** The S3 contract and e2e tests run against versitygw (`internal/blob/s3test`,
  a Compose fixture service in validation), not MinIO: official MinIO images are no longer published. No
  test runs against AWS or R2.
- **minio-go v7.1.0** first, then **gocloud.dev/blob** ([ADR 0029](0029-two-stateful-dependencies.md)):
  `internal/blob` became one concrete store over a gocloud bucket with the `fileblob`, `s3blob`
  (aws-sdk-go-v2) and `memblob` drivers; `blob/fsblob`, `blob/s3blob` and minio-go are gone.
  Addressing is unchanged: virtual-hosted for AWS and Google endpoints, path-style elsewhere.
  Without keys, requests are anonymous; environment, shared-file or instance credentials are
  never read. An empty region comes from an AWS endpoint's host name, else `us-east-1` (minio-go
  looked it up). Startup lists one key under the prefix (15 s limit) and fails when the bucket
  is unusable. The filesystem driver writes a temp file and renames it but does not fsync, and
  keeps the content type in a `.attrs` sidecar instead of a file header.
- **Storage keys** are `media/<32 random hex>`, unique in `images.storage_key`. While any SQLite
  upgrade snapshot exists, neither the delete job nor the hourly sweep (24 h grace) removes a
  blob, so a restored snapshot finds every blob it names. Local mode on Postgres has no
  snapshots and deletes right away.
- **River migrations.** The SQLite export includes River's v001 (its v005 rebuilds
  `river_migration` unconditionally), so SQLite has an unused, empty `river_migration` table; the
  Postgres export starts at v002. `TestRiverMigrationsExported` guards both.
- **Push enqueue.** A first publish enqueues its Web Push deliveries in the publish transaction
  (`posts.Options.Events`, [ADR 0030](0030-events-on-river.md)); they exist exactly when it commits.
- **Search.** `AdminList` search keeps exact totals and offsets: the index returns every matching
  reference and `posts` filters them in SQL (`store.Int64Set`). `ts_headline` and FTS5 snippets
  differ in markup handling; both are escaped.
- **Deployed on SQLite** takes no process lock. One process per file is documented, not enforced;
  SQLite's locks keep the file consistent. (The login throttle was per process here; it moved
  into the database with [ADR 0029](0029-two-stateful-dependencies.md).)
- **Local on Postgres** works, but release `install` and `update` cannot check or snapshot a
  Postgres schema; back it up with `pg_dump`.
- **Mode persistence** moved into one `installation` row with the same shape on both engines
  (`store.ClaimDeployed`, `store.BootstrapLocal`, `store.ErrModeConflict`), replacing
  `instance_mode`; populated pre-mode Postgres databases stay deployed, empty ones are unclaimed.
- **`IsSQLite` confinement** is enforced by `TestIsSQLiteConfined` with no allowlist. Only
  `internal/store` and `internal/jobs`' `driver_*.go` reference it.
- **Not built:** a tool that moves an existing `filesystem` files directory into a bucket
  (`arto files migrate` moves only legacy database bytes), presigned URLs and CDN serving.

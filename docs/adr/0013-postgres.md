# 0013. Postgres instead of SQLite

Status: accepted. The storage parts of [0007](0007-mcp-oauth.md) now mean Postgres.
[ADR 0023](0023-instance-mode.md) scopes this decision to deployed mode.
[ADR 0025](0025-storage-backends.md) amends its storage parts: configuration chooses SQLite or
Postgres for any mode, settings move to a TOML config file, and push leasing moves to River.

## Context
SQLite tied arto to one replica on one ReadWriteOnce volume with a `Recreate` rollout, backups
by file snapshot, and correctness that silently relied on its single writer: first-user-admin,
count-then-insert caps and version checks were safe only because writes never overlapped. The
operator wants a managed Postgres, given by connection string, with ordinary backups, tooling and
room for more than one instance.

## Decision
- **Postgres only**, through `pgx/v5` behind `database/sql`, so domain packages keep their
  `*sql.Tx` code and only `store` knows the driver. Pure Go: the binary stays static and CGO-free.
- **Configuration is one URL**: `ARTO_DATABASE_URL` (fallback `DATABASE_URL`), required, never
  logged; `PG*` variables fill unset fields. Sessions default to UTC, `statement_timeout` and
  `idle_in_transaction_session_timeout` unless the URL sets them.
- **Two pools** on one connection budget: reads on sessions with `default_transaction_read_only`,
  writes on the other.
- **SERIALIZABLE write transactions, retried.** `store.Tx` runs fn again on serialization failure
  or deadlock (bounded, jittered), so every read-then-write in a transaction behaves as if alone,
  across instances. Callbacks may touch only the database and their own locals; OAuth exchanges
  write the HTTP response after the transaction, and a failure that outlasts the retries answers
  503 `temporarily_unavailable`. Single
  statements outside a transaction run at READ COMMITTED.
- **Push deliveries are leased** (`leased_until`, `FOR UPDATE SKIP LOCKED`), so workers on several
  instances never send one job twice at once.
- **Migrations**: embedded files recorded in `schema_migrations`, applied at startup under a
  session advisory lock. `0001_init.sql` is a fresh baseline in idiomatic types: `timestamptz`,
  `boolean`, `jsonb` lists, `bytea`, identity columns, `lower()` indexes for case-insensitive
  order, indexes on cascading foreign keys.
- **Search** is native full-text search: config `arto_search` (unaccent, then English snowball
  stemming, no stop words, like FTS5's porter + remove_diacritics), one weighted `tsvector` per
  post in `post_search` (title A, tags and summary B, persona C, body D) with a GIN index,
  prefix `tsquery` terms built from quoted user words, `ts_rank_cd` ranking and `ts_headline`
  snippets computed only for the returned page.
- **Tests** use real Postgres: one testcontainers server per test process, a migrated template
  database, and a fresh `CREATE DATABASE … TEMPLATE` copy per test (milliseconds, parallel-safe).
  A smoke e2e runs the built binary with only a database URL.
- **Development** uses `compose.dev.yml`: one shared server on loopback, one database per worktree
  named from its path, managed by `scripts/devdb.sh` and the `db:*` tasks.
- **Existing SQLite data moves manually** (for example with `pgloader`) into a database this build
  has migrated. There is no in-app importer.

## Consequences
- The image is stateless; replicas can scale and roll. The login throttle stays per instance.
- Tests and the dev server need Docker. A full test run starts one container per test package.
- Developed and tested on Postgres 18. Production needs a role with CREATE on the database for
  the first migration (`unaccent` is a trusted extension) and, ideally, `sslmode=verify-full`.
- Ranking differs from bm25 and prefix terms are stemmed; the search tests define the contract.
- Callbacks given to `store.Tx` must stay retry-safe; that is now a review rule (AGENTS.md).

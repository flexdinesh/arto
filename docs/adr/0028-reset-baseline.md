# 0028: Reset to schema baselines

Status: accepted. Date: 2026-12-09. Keeps image bytes out of the
database; amends [0023](0023-instance-mode.md) (no pre-mode upgrade) and
[0025](0025-storage-backends.md) (no `arto files migrate`, no legacy read source).

## Context

arto had no users yet. Every schema change so far shipped as a migration plus code that upgraded or
adopted older data: image bytes in the database, content without an owner, pre-mode Postgres
databases, renamed URLs. That code and the 25 migrations across both engines only served
databases that nobody runs.

## Decision

Remove the compatibility code and squash both migration sequences into baselines.

- Postgres and SQLite each start from `0001_init.sql` (the full current schema) and
  `0002_river.sql` (River's exported migrations, unchanged).
- Removed: the `images.data` column, its read fallback, `media.MigrateLegacy`, the
  `media_legacy_migrate` job and `arto files migrate`; ownerless content and its adoption
  (`posts`/`media` `AdoptOrphans`, `onboarding.AdoptLegacy`, the startup and setup adoption);
  pre-mode Postgres handling; the 301s from `/manage/*` and `/search` and the explicit `/u/` and
  `/og/u/` 404 routes; tests of historical migrations.
- `posts.user_id`, `personas.user_id` and `images.storage_key` are `NOT NULL`.
- Kept: SQLite upgrade snapshots and `media.Options.RetainBlobs`, which protect future local
  updates.

## Consequences

- Existing dev and local databases and their file directories must be reset; the new binary does
  not upgrade a database migrated by an older sequence.
- From this baseline on, shipped migrations are never edited, renumbered or deleted.

# 0029: Two stateful dependencies

Status: accepted. Date: 2026-12-09. Builds on [0025](0025-storage-backends.md).

## Context

Configuration chose storage implementations in several places: `internal/app` switched on the
data and files backends (`openData`, `openFiles`), `internal/testkit` repeated the engine switch
for each constructor, and `cmd/devseed` opened its own store and blob store. The deployed app and
the local service each had their own start and shutdown order. Every new capability invites
another service (a cache, a broker, a rate limiter) and another switch.

## Decision

- Arto has at most two stateful dependencies: **data** (`sqlite` | `postgres`) and **files**
  (`filesystem` | `s3` | `memory`, the last for tests and throwaway runs). Jobs, events, rate
  limiting, sessions and settings ride on them. No Redis, no message broker.
- Code must be correct with several replicas on one Postgres database, even though none run
  now: no per-process state that changes behavior.
- One OSS library per capability, behind one arto package: `database/sql` in `store`, River in
  `jobs`, gocloud.dev/blob in `blob`, OpenTelemetry in a future telemetry package.
- Files: `internal/blob` is one concrete `Store` over a gocloud.dev/blob bucket and the only
  package that imports gocloud.dev. `OpenFilesystem` (`fileblob`: owner-only directories, temp
  file beside the target and rename, `.attrs` sidecars), `OpenS3` (`s3blob` on aws-sdk-go-v2:
  static or anonymous credentials, never environment or instance ones; path-style except for AWS
  and Google endpoints) and `OpenMemory` (`memblob`) replace `blob/fsblob`, `blob/s3blob` and
  minio-go. One contract suite (`blobtest`) runs on all three. `testkit` uses memory.
- `internal/backends` is the only place configuration selects implementations. `Open` turns
  `[storage]` into `Backends{DB, Jobs, Search, Blobs}`; `Start` starts the job queue after
  workers register; `Close` stops jobs, then closes the blob store, then the database.
  The deployed app, the local service, `testkit` and `devseed` all use it.
  `TestBackendsSelectImplementations` keeps engine and blob driver constructors out of other
  production code.

## Consequences

- A new engine or files backend changes `internal/backends` and its contract suites, not the
  composition root or tests.
- Both modes share one lifecycle; shutdown order is defined once.
- Anything that would need a third stateful service needs a new ADR.
- The filesystem driver does not fsync. A power loss within seconds of an upload can lose that
  image's file while its row survives; accepted for a single-node store, documented in
  [storage](../storage.md#combinations-and-limitations).
- `memory` files are lost on exit while their rows stay; it is for tests and throwaway runs.
- The login throttle moved from process memory into `login_throttle`, so replicas share one
  count. The remaining per-process state is listed in
  [storage: multiple replicas](../storage.md#multiple-replicas).

# 0023. Persist the instance mode

Status: accepted. Extends [ADR 0013](0013-postgres.md). Amended by
[ADR 0025](0025-storage-backends.md): mode no longer implies the storage engine
(configuration picks it); the persisted mode stays. Since Postgres migration
`0013_installation.sql` (SQLite `0005`), both engines persist the mode in the
same `installation` record. A database that held users or content kept
`deployed`; an empty one is unclaimed until its first start claims it
(`store.ClaimDeployed` or `store.BootstrapLocal`). Amended by
[ADR 0028](0028-reset-baseline.md): pre-mode databases are no longer upgraded.
Amended by [ADR 0042](0042-teams.md): `installation` also records the team (local's one team,
deployed's default team); `BootstrapLocal` creates it with the owner.

## Context

Arto's deployed web service uses Postgres, browser accounts, and OAuth or
personal access tokens. The desktop and headless service use SQLite, a single
credential-free owner, and a private per-user Unix socket. Changing the access
model of an existing database could bypass its authentication or change who
owns content. An empty users table can occur on deployed Postgres before the
operator finishes setup.

## Decision

`ARTO_MODE` accepts `local` or `deployed`. An unset or empty value lets the
entry point select the mode. `arto [flags]` defaults to deployed. Docker and
Kubernetes explicitly select deployed. The desktop, local agent commands and
`arto service run` use the local service. Desktop and headless are two ways
to install the same local mode.

`config.Config.Mode` records the requested mode, with the zero value preserving
an omitted choice. `Config.StartupMode` resolves the startup choice and checks
the connection settings before opening a store. A deployed start requires
Postgres. Connection precedence remains `-database-url`, `ARTO_DATABASE_URL`,
then `DATABASE_URL`. A Postgres target is always routed to Postgres or rejected
as incompatible. A connection or migration error stops startup.

The database owns the mode after initialization. Postgres migration
`0010_instance_mode.sql` records `deployed` for every Postgres database without
a mode, including fresh databases and upgrades with zero accounts or a setup
link already issued. It writes the singleton and records the migration in one
transaction under the existing advisory lock. Upgraded replicas read the
stored mode before initializing any services. Missing or incompatible persisted
mode fails startup. The same startup checks apply before readiness and before
the listener and workers start.

Local composition persists `local` in SQLite's `installation` record as
part of the same first-boot transaction as its owner and initial content.
Later starts use that database's mode and owner. The selected service rejects
a conflicting mode or engine before seeding or serving traffic. Local clients
use the OS user's socket permissions for access. See [local SQLite storage](../storage.md)
and [per-user service](../local-service.md).

## Examples

| Startup | Result |
| --- | --- |
| `arto -database-url "$pg"` with an empty Postgres database | Migrate, record deployed, and make first-admin setup available. |
| `DATABASE_URL="$pg" arto` against pre-mode Postgres | Record deployed, preserve accounts and content, and continue setup if there is no account. |
| `ARTO_MODE=deployed ARTO_DATABASE_URL="$pg" arto` with a deployed database | Read and verify deployed mode, then start normally. |
| `ARTO_MODE=deployed arto` with no connection string | Stop and report the required database setting. |
| `ARTO_MODE=local DATABASE_URL="$pg" arto` | Stop before opening the configured Postgres database. |
| `arto service run` in a fresh home | Initialize a local SQLite database and its owner atomically. Restarts reuse both. |
| `DATABASE_URL="$pg" arto service run` | Reject the conflicting Postgres setting before opening SQLite. |

## Rollout

Use the existing Postgres connection string. The additive migration allows
already-running pre-mode replicas to continue serving during rollout.
Concurrent upgraded replicas use the same migration lock and readiness checks.
If setup is pending, they continue to share the setup token under the existing
reuse rules. Finish the rollout with every replica at the new version. The
schema-version guard rejects startup of an older binary after migration, even
during rollback. Mode is permanent for a database. Configuration selects which
service starts, and the service verifies the stored mode.

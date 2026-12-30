# 0032: Minimal tests, SQLite by default

Status: accepted. Date: 2026-12-10. Sets what
[0034](0034-compose-validation.md) requires and what `check:extended` runs; amends [0025](0025-storage-backends.md) (domain tests on both engines).

## Context

Required validation had grown to about 38k lines of tests. The application group's runner took
over 280s and core about 60s, mostly spent on: every domain and adapter test running twice
(Postgres and SQLite), each fresh SQLite database running every migration under the race
detector, adapter tests repeating domain validation and asserting markup, and icon and diagram
rendering under `-race`. Slow required checks get skipped or batched, which costs more than the
coverage they add.

## Decision

- **Critical surface only.** Required tests cover: one table-driven cross-user isolation test per
  adapter (web, account, admin, mcpserver, media HTTP) and per domain read path (posts, media,
  notify, identity) with the empty-owner case; auth flows (session login and logout, OAuth
  authorization code with PKCE, code, access and refresh expiry, MCP bearer required, admin
  gating, setup token); sanitizers and security boundaries (markdown, SVG validation, component
  sandbox and CSP, media CSP and nosniff, link previews never unfurling private posts or drafts);
  capability contracts (`blobtest`, `SearchIndex`, jobs, store `Tx`); architecture, design-token
  and devui example checks; the e2e storage matrix, local clean home and concurrent starts.
- **Deleted:** adapter tests re-asserting domain validation messages or limits, HTML and template
  detail (exact markup, class names, copy) unless security relevant, per-path isolation tests a
  table covers, trivial getters and formatting, and redundant variants of one behavior.
- **SQLite by default.** `testkit.Each` and `testkit.EachDeployed` run one SQLite subtest (local
  and deployed). Fresh SQLite databases are copies of one migrated template per test process
  (`storetest.SQLitePath`), as Postgres tests copy a template database; migrating itself stays
  tested in `internal/store`, `internal/app` local bootstrap and e2e.
- **Postgres where it differs.** `testkit.EachEngine` / `EachEngineDeployed` (Postgres and
  SQLite) or `testkit.New` run only capability contracts (store `Tx` retry and `AfterCommit`,
  dialect helpers, `SearchIndex`, jobs, migrations) and invariants under concurrent writers (last
  enabled admin, version checks, caps, single-send push, login throttle, OAuth redemption), plus
  e2e.
- **Slow rendering moves to `check:extended`.** Desktop icon and ICNS rendering, Ondine diagram
  cases and OG card pixel checks skip unless `ARTO_EXTENDED=1`, which `extended.sh` sets. Core
  keeps one Mermaid fence smoke (with its sanitizer checks) and one OG card smoke.

## Consequences

- Required runs are several times faster; engine parity for ordinary queries rests on the
  contract suites, the shared SQL and e2e on every storage combination.
- A Postgres-only bug in an ordinary query can surface later (e2e) than before.
- New tests follow AGENTS.md "Testing": add a row to the isolation table rather than a new test;
  reach for Postgres only for the listed set.

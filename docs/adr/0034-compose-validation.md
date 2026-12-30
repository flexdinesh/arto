# 0034: Local validation in isolated Compose projects

Status: accepted. Date: 2026-12-10. Required coverage is set by [0032](0032-minimal-tests.md).

## Policy

Run `mise run check:pr` before PR creation and every update, then `check:status`
immediately before publishing the validated HEAD. Creation and pushing are separate
operations. Pushes do not run the suite. GitHub image builds are a manual-only
fallback, with no automatic PR or main-push runs. Local conventions are bypassable;
Git has no standard pre-PR hook.

Development, formatting and format verification stay on the host. All tests, lint,
architecture checks and prerequisite builds run in containers. Public mise tasks
invoke host orchestration; `internal:validation:*` tasks execute underlying commands
inside containers and must not invoke public validation tasks. Interactive host
formatting operates only on the current worktree; aggregate format verification
reads the immutable source snapshot using the pinned host formatter.

## Inputs and receipts

The host launcher snapshots committed HEAD from Git objects, rejecting tracked
modifications, submodules and escaping symlinks. Untracked files, ignored outputs
and the worktree's Git pointer are not inputs. Workflow fixtures create independent
repositories. Application builds disable VCS stamping; receipts record the tested
SHA separately from content identities. HEAD must remain unchanged through validation.

The workflow, lint, core, application, E2E and images groups are required, alongside
host formatting; installer acceptance runs when its inputs change. Package inputs
include production dependencies, test sources, embedded assets and fixtures.
Explicit foreign reads cover design sources, devui, plugin contracts and
repository-wide architecture checks. The inventory and extra input boundaries live
in `scripts/validation/groups.json`; new packages must remain covered.

Successful group receipts hash relevant contents, paths, modes, dependency locks,
task implementation, toolchain, images, platform, arguments and environment policy.
Commit history and worktree paths are provenance, not cache keys, so history-only
rebases can reuse success. Receipts require retained, intact success artifacts.
Targeted, failed, cancelled or incomplete validation cannot certify aggregate
success. `--force` bypasses receipts and gives actual executions fresh identities;
Go tests use `-count=1`. Only artifact evidence from the current runner can certify
a PR.

## Execution

Use Docker Compose for execution and a capped Arto BuildKit builder for
preparation (`mise run check:setup` provisions or verifies it). Share verified
receipts, immutable build layers and locked preparation caches. Lockfiles and
pinned tool images determine preparation reuse. Standard Go tests run from prepared
executables with the race detector and JSON output; private runners support other
Go test flags. No writable Go cache enters a check runner.

Every execution has a unique identity, private writable filesystem, HOME,
temporary and output directories and mutable services. Run checks in private
projects with no published ports, external network, host checkout mount or Docker
socket. Fixture services (Postgres, S3) exist only within the project that needs
them. Each test process creates a random template database and each test a fresh
database. E2E consumes binaries built in the same preparation. Native `go test`
with testcontainers remains available for diagnostics, without certification.

Chromium is required and runs beside its HTTP fixtures in the test container. The
isolated runner sets `ARTO_BROWSER_NO_SANDBOX=1` because the container denies
Chromium's nested namespace sandbox; native diagnostics retain the sandbox. This
reduces browser defense in depth while preserving the container boundary. Linux
amd64 validation does not cover other platforms or native host configuration.

The images group builds the production Dockerfile target, verifies final-image
metadata and runs the entrypoint with `-h`, without a database, published ports,
host image tags or registry publication. Dockerfile base images are pinned by
digest so an upstream tag change cannot silently change a certified image.

Run install and upgrade acceptance on installer input changes and before release
publication, using native Linux stable fixtures with complete manifest metadata.
The release workflow verifies the actual archive at every target. Uncertain
applicability requires running acceptance.

## Resources and evidence

Keep one active Arto operation by default, including its build and cleanup, and
hold input locks while producing or revoking receipts. Each repository owns its own
validation budget. Cleanup targets only owned resources; never stop, remove or prune
another task's containers or volumes.

Receipts and artifacts live outside disposable worktrees under
`${XDG_STATE_HOME:-$HOME/.local/state}/arto-validation`. Normal failures export
diagnostics and browser traces before failure is reported. Active-run leases
protect executing and exporting runs. Retention defaults to 14 days and 10 GiB,
applied automatically and by `check:prune`, evicting the oldest inactive artifacts
and their receipts; it never prunes Docker state.

`mise run check:extended` runs optional rendering and textdiff benchmarks, a bounded
SVG fuzz campaign and repeated concurrency tests. Its evidence cannot certify
required coverage. Extended runs preserve failing fuzz inputs with their artifacts.

## Consequences

Serial execution prioritizes interactive responsiveness and can increase queue
time. Cold BuildKit runs populate new caches; later worktrees reuse compiled inputs
and passed receipts when their inputs match.

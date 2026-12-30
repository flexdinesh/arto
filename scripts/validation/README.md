# Local validation

Docker Engine with Compose and buildx runs validation. Run `mise run check:setup`
once to provision or verify Arto's pinned BuildKit builder. Development and
formatting use the host. Container tasks run through the public mise commands.

Use native Python 3.9+ and a Linux Docker engine on the same CPU architecture
as the host. Compare `uname -m` with `docker info --format '{{.Architecture}}'`.
Expect x86_64 or amd64 on Linux x64, arm64 or aarch64 on Apple Silicon.
If they differ, switch Docker contexts or start a matching VM. Check
`DOCKER_HOST` for overrides. Run a native shell and Python outside Rosetta.
After upgrading, rerun `mise run check:setup` to create the architecture-specific
builder. The first validation repopulates caches. Each architecture requires its
own passing run ([ADR 0056](../../docs/adr/0056-native-validation.md)).

| Command | Purpose |
| --- | --- |
| `mise run test -- ./internal/posts -run TestName` | Run a targeted race check against committed HEAD |
| `mise run test:frontend` | Check generated OpenAPI types, build, typecheck, lint and test the React app |
| `mise run check:group -- installer` | Build native Linux fixtures and exercise install, upgrade, rollback, and uninstall |
| `mise run check:pr` | Validate committed HEAD before a PR create or update |
| `mise run check:status` | Verify that HEAD has complete, intact evidence without starting Docker |
| `mise run check:extended` | Optional rendering, fuzz, and concurrency diagnostics |
| `mise run check:prune` | Prune old retained artifacts and receipts |

Commit tracked changes before running validation. Run `check:status` immediately
before publishing the validated HEAD. Pushing and creating or updating the PR
are separate operations. `check` aliases `check:pr`. `--force` reruns applicable
checks using the same dependency and compiler preparation caches. The full
cross-platform release build and archive verification run in the manual release
workflow.

## Test selection and isolation

The aggregate includes host formatting, workflow, frontend, lint,
core, application, E2E, the production Docker image, and installer acceptance
when its inputs changed against the merge base with `origin/main`. A direct
installer group command runs acceptance explicitly. A missing merge base makes
acceptance applicable. All four E2E storage combinations remain required.

The launcher materializes committed Git objects and rejects escaping symlinks
and submodules. It scopes groups and packages using `groups.json` and Go
dependency metadata. It shares matching successful receipts across worktrees
and takes input locks before scheduling work, so an identical request can reuse
the completed result. Incomplete or failed work does not certify coverage.
Targeted tests do not supply aggregate receipts.

BuildKit reuses immutable module and tool layers and compiles the selected race
test binaries through a locked build cache. Compose runs the binaries in their
package directories. Each group and slot retains its last immutable prepared
image. Matching inputs reuse that image directly, including on a forced test
rerun. Less common Go test flags use `go test` in the private
runner. BuildKit installs frozen frontend dependencies with lifecycle scripts
disabled. The Vite and standalone Tailwind builds run offline in separate layers.
Go checks that embed the UI track their source inputs, including the frontend
lockfile. Only the frontend check runner gets Node and pnpm. Package selection
determines which groups need Chromium, Postgres, S3, or an E2E application binary.

Each execution has a private writable filesystem, home, and artifact directory.
Fixture services share only that execution's internal network. Runners have no
published ports, access to the host checkout, external network, Docker socket,
or writable shared compiler cache. Chromium is required for browser checks, and
the runner disables its nested sandbox only inside the isolated container.

## Resource limits and evidence

One Arto slot is the default across this machine's worktrees. It covers build,
runtime, artifact export, and cleanup. The dedicated builder is capped at three
CPUs and 8 GiB. A runner is capped at two CPUs and 4 GiB, with up to half a CPU
each for Postgres and S3. Set `{"slots": 1}` in
`${XDG_STATE_HOME:-$HOME/.local/state}/arto-validation/config.json` to override
the slot count while runs are idle. Other repositories use their own schedulers.

Cancellation stops the invocation and removes its labeled Compose resources.
After abrupt termination, the next operation holding the same slot sweeps
owned leftovers and obsolete images from its slot. Reusable BuildKit state
stays in the Arto builder. Validation and retention leave other Docker resources alone.

Artifacts live under `${XDG_STATE_HOME:-$HOME/.local/state}/arto-validation/runs/<id>`.
The host records slot wait separately from Compose execution. Per-group
execution artifacts record build and runtime duration. Retention defaults to
14 days and 10 GiB and protects active and leased evidence. Configure
`retention_days` and `retention_bytes` in the same machine-local config file.

The optional extended check runs rendering and diff benchmarks, slow icon,
diagram and Open Graph checks, SVG fuzzing, and repeated concurrency tests.
See [ADR 0034](../../docs/adr/0034-compose-validation.md) for the runner decision
and [ADR 0032](../../docs/adr/0032-minimal-tests.md) for required coverage.

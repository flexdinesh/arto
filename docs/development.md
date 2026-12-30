# Development

How to run Arto from source, check a change and open a pull request.
[AGENTS.md](../AGENTS.md) holds the full command list, package map and rules,
for people and coding agents alike. [Architecture](architecture.md) maps the
system, [decision records](adr/) say why, and [DESIGN.md](../DESIGN.md) covers
the interface.

## Run from source

Use Linux x86-64 or Apple silicon. Install [mise](https://mise.jdx.dev),
Python 3.9+ and Docker with Compose and Buildx. On a Mac, start an ARM64 Linux
VM such as Colima: Docker must match the host architecture.

```sh
mise install
mise run seed      # optional: dev admin, 2 personas, 60 sample posts
mise run dev       # http://localhost:8080
```

`mise run dev` runs the deployed web app against this worktree's own database on
a shared dev Postgres. It runs in the foreground without reload; Ctrl-C stops it.

The seed creates the dev admin **`dev@example.com` / `devpassword123`** in the
team "Dev team". Without it, the server logs a one-time `/setup?token=…` URL
while no account exists. Accounts are invite-only: invite more people at
`/admin/invites`. Sign in with the dev account to approve an OAuth connection
from an MCP client to `/mcp`.

| Task | What it does |
| --- | --- |
| `mise run frontend:dev` | React hot reload on [localhost:5183](http://localhost:5183), with `mise run dev` on 8080 in another terminal. Port 8080 keeps serving the embedded build |
| `mise run ui` | Design system catalog on :8081 |
| `mise run site:dev` | The public website and docs in `site/` |
| `mise run build` / `start` | Build `bin/arto` / build, then run it against the dev database |
| `mise run db:reset` / `db:psql` | Recreate / open this worktree's dev database |
| `mise run docker:build` / `docker:run` | Build `arto:dev` / run it on :8080 |

### Several worktrees

Pass a port: `mise run dev --port 8090`. Each task writes
`.scratch/dev/config-<port>.toml` with matching URLs, a cookie namespace derived
from the worktree path and port, and the worktree's own database
(`arto_dev_<hash of the path>`). A busy port fails; nothing picks another.
Cookie namespaces prevent login collisions between ports. They are not a security
boundary. Google sign-in needs the exact callback URL registered with Google.

## Check a change

Development and formatting run on the host. Tests, lint and builds run against
committed HEAD in isolated Docker Compose projects, so commit first.

```sh
mise run check:setup                    # once: provision or verify the builder
mise run test -- ./internal/posts/...   # targeted race tests
mise run format:check
```

Before you open or update a pull request:

```sh
mise run check:pr       # every group; add -- --force to run again
mise run check:status   # immediately before publishing the same HEAD
```

Successful groups are reused while their inputs stay the same, including after a
history-only rebase. Targeted results don't count as full validation, and a new
HEAD needs `check:pr` again. Pushes don't run the suite.

[Local validation](../scripts/validation/README.md) covers requirements, logs,
slots, retention and troubleshooting. [ADR 0034](adr/0034-compose-validation.md)
and [ADR 0056](adr/0056-native-validation.md) explain the tradeoffs.

## Install Arto Dev from a commit

Arto Dev is a persistent local installation for testing a commit. It runs
alongside stable Arto with a fresh SQLite library.

### Install or update

Use Git, [Worktrunk](https://worktrunk.dev/), and [mise](https://mise.jdx.dev/)
as your regular OS user. mise installs the selected commit's pinned tools.
See the [Quick start](../site/src/pages/docs/quick-start.mdx) for desktop runtime requirements.

From a checkout, the script uses the checkout's `origin`.

```sh
scripts/install-dev.sh                 # latest fetched origin/main
scripts/install-dev.sh <full-sha>      # commit available from origin
scripts/install-dev.sh --headless      # fresh CLI and service install
```

Without a checkout, download the script. Set `ARTO_DEV_REPO` for a trusted fork
or fixture origin.

```sh
script=$(curl -fsSL https://raw.githubusercontent.com/flexdinesh/arto/main/scripts/install-dev.sh) &&
  printf '%s\n' "$script" | sh -s --
```

Add `--headless` or a full commit SHA after `sh -s --` as needed.

The script fetches origin into a temporary repository, resolves the exact
commit, then creates a Worktrunk worktree with hooks disabled. Your checkout,
index, refs and dirty changes stay in place. A failed fetch or unavailable
commit stops the script before building. Revisions must be full 40-character
commit hashes.

The build runs the selected commit's `mise run dist` in the worktree and
verifies the binaries and archives. It delegates activation to the same
installer used for stable releases. The script removes its worktree and build
files on exit. An unsupported revision or build failure leaves the previous
installation usable. For activation failures, see
[installer recovery](install.md#recovery).

The script prints the requested and installed full commits. Run
`arto-dev version --json` to read the installed version and commit again.
Rerunning rebuilds the selected revision. With matching verified release
bytes, the installer reports that it is already installed, refreshes owned
registration, and keeps a running service in place. Quit the
desktop before replacing it. Installations keep their current mode. To
change between desktop and headless, uninstall first and reinstall.

Arto Dev installs no skill. The installer prints agent instructions that use
`arto-dev`; `arto-dev setup agents` prints them again. `--no-skills` has no
effect. Refresh the installed commit by rerunning the script. `arto-dev update`
requires a verified Dev release directory passed with `--from`.

### Stable and Dev paths

| | Stable | Dev |
| --- | --- | --- |
| CLI | `~/.local/bin/arto` | `~/.local/bin/arto-dev` |
| Desktop | Arto | Arto Dev |
| [App icon](desktop.md#app-icon) | lime and paper a on dark pine | ink a on yellow |
| App ID | `io.github.flexdinesh.arto.desktop` | `io.github.flexdinesh.arto-dev.desktop` |
| Artifact links | `arto://artifact/…` | `arto-dev://artifact/…` |
| Service | `arto.service` / `io.github.flexdinesh.arto` | `arto-dev.service` / `io.github.flexdinesh.arto-dev` |
| Data directory | `arto` | `arto-dev` |
| Runtime socket | `arto/arto.sock` | `arto-dev/arto.sock` |
| Skill | `arto` (`npx skills`) | none |
| Stdio MCP server name | `arto-local` | `arto-dev-local` |
| Installer record | `~/.local/lib/arto/install.json` | `~/.local/lib/arto-dev/install.json` |

See [per-user service paths](local-service.md#locations) for the data and
socket directory roots. The desktop option registers that installation's
artifact links with the OS. On macOS it installs an ad-hoc signed
`~/Applications/Arto Dev.app`; on Linux it installs the Dev desktop entry.
On a headless host without a user service manager, run `arto-dev service run`
in a terminal.

### Uninstall

Quit Arto Dev or stop its foreground service first. Use the original XDG
environment.

```sh
scripts/uninstall-dev.sh
# Equivalent
arto-dev uninstall
```

The script also works piped to `sh`. It calls the installed Dev CLI at its
per-user path. The installer removes Dev's owned app and launcher, URL
registration, CLI link, service definition and unedited skill copies left by
earlier installers. It keeps the Dev data, backups, logs and preferences. The stable
installation continues using its own files and service.

### Verify the commit flow

```sh
bash scripts/install_dev_test.sh
```

The script uses real Git and Worktrunk with an isolated origin, a fixture
build and a temporary home. For native checks use a disposable profile and
the [installer verification setup](install.md#installer-verification).

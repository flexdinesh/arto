# Local Arto releases

A distribution builds the local CLI/server and desktop shell with one version,
commit and channel. Both installation types use the same CLI/server with the
web UI embedded. The headless binary has no GTK, WebKit or display dependency.
The CLI starts the private SQLite service described in [Local service](local-service.md).
See the [Quick start](../site/src/pages/docs/quick-start.mdx) for installation and
updates and [Local install](install.md) for recovery.

## Build and verify

Run from a checkout with the toolchain in [mise.toml](../mise.toml).

```sh
mise run dist
ARTO_DIST_TARGETS=all ARTO_DIST_OUT=.scratch/dev-all mise run dist
mise run release:next
ARTO_RELEASE_OUT=.scratch/fixture mise run release -- 0.0.0
mise run release:verify -- -all -smoke .scratch/fixture
(cd .scratch/fixture && shasum -a 256 -c checksums.txt)
```

- `dist` builds Arto Dev from the working tree. The version is
  `0.0.0-dev.g<commit12>`. The commit has a `-dirty` suffix if Git reports
  working-tree changes. The default destination is `.scratch/dist/<version>`.
  On Linux the host inventory includes a desktop and a CLI archive. On macOS
  it includes one universal desktop archive and both thin CLI archives.
- `release` assembles all seven stable archives from `git archive HEAD` for
  the next version ([Versions](#versions)). `release -- X.Y.Z` builds an
  explicit version, for fixtures such as `0.0.0` and `0.0.1`.
  It requires a clean tracked tree and excludes untracked and ignored files.
  The default destination is `.scratch/release/v<X.Y.Z>`. A local version tag
  pointing to another commit is rejected.
- Use a new output directory for each build. Assembly makes the final directory
  visible only after verification succeeds. It neither tags nor uploads.
- Rebuild a clean commit with the same version and pinned toolchain to reproduce
  the archive bytes and checksums. Tar member order, permissions, ownership and
  timestamps are fixed, and the manifest date comes from the source commit.
  Record the toolchain alongside any release evidence.

## Versions

`mise run release:next` prints the next stable version and `mise run release`
builds it.

- `MAJOR.MINOR` comes from the `VERSION` file at the root (`0.1`). Bumping
  major or minor is a commit to that file.
- The patch is `X.Y.0` when no `vX.Y.*` tag exists. Otherwise
  [svu](https://github.com/caarlos0/svu) (pinned in `mise.toml`) runs
  `svu patch --tag.pattern 'vX.Y.*'`: the highest such tag plus one.
- It refuses a `VERSION` below the latest `vX.Y.Z` tag and a HEAD that
  already has one, so a commit is released once.

## Publish

Run the **release** workflow (`.github/workflows/release.yml`) from the
Actions tab on `main`. It is manual only: no push, tag or pull request
triggers and no secrets beyond the job's own token. It computes the
version, refuses an existing tag or release, runs `mise run release` on the
exact commit (full inventory, verification, Linux amd64 smoke), checks
`checksums.txt`, then runs `gh release create vX.Y.Z --latest --target <sha>`
with generated notes and every asset. Creating the release creates the tag.
The build job has a read-only token; a separate job that runs no repo code
publishes.

The publish job runs in the `release` environment and waits for approval
before it starts. The gate is a repository setting: the environment needs a
required reviewer and only `main` as a deployment branch. Without it, GitHub
creates the environment unprotected and publishes with no approval. Leave
"Prevent self-review" off while there is one maintainer. Approve within 7 days,
before the built files expire. A waiting run holds back the next one; reject it
to drop the release.

While the repository is public, that job also signs where each file was built,
which anyone can check:

```sh
gh attestation verify arto-<v>-linux-amd64.tar.gz --repo flexdinesh/arto
```

The run covers only what Linux can check; record the
[native checks](#verification-scope) separately.

To publish by hand instead, use the release tag, exact commit and files from
a verified stable directory. The hashes detect corrupted or mismatched files.
Download the manifest and archives from a trusted source.

## Installer contract

Each output directory contains `arto-release.json` (schema 1), `checksums.txt`
and the archives in the manifest. Use the manifest to select the artifact by
`kind` (`cli` or `desktop`), `os` and `arch`. The only format is `tar.gz`.
Paths in `cli.path` and `shell.path` are exact archive member names. For
example, the stable release uses these names:

| Target | Archive | CLI member |
| --- | --- | --- |
| Headless Linux / macOS | `arto-<v>-<os>-<arch>.tar.gz` | `arto-<v>-<os>-<arch>/arto` |
| Desktop Linux | `arto-desktop-<v>-linux-<arch>.tar.gz` | `arto-desktop-<v>-linux-<arch>/bin/arto` |
| Desktop macOS | `arto-desktop-<v>-darwin-universal.tar.gz` | `Arto.app/Contents/Resources/bin/arto` |

Linux and macOS headless use `amd64` (Intel or x64) and `arm64` (Apple Silicon
or AArch64). macOS desktop has `amd64` and `arm64` slices in both executables.
The desktop's CLI bytes match the headless executable on Linux and match
both headless slices on macOS. Every archive includes
`THIRD-PARTY-NOTICES.txt` alongside its resources. This covers linked Go
dependencies, the Go runtime and the vendored UI and rendering assets.

Desktop archives also carry the identity's icon ([desktop app icon](desktop.md#app-icon)):
`<app ID without .desktop>.png` beside the Linux shell and
`Contents/Resources/AppIcon.icns` in the macOS bundle. Verification
re-renders it from the manifest identity and requires the exact bytes.

Arto Dev substitutes `arto-dev` and `Arto Dev.app`. The `desktop` object
names the display name, app ID, URL scheme, systemd unit, launchd label and
platform requirements. The app IDs are `io.github.flexdinesh.arto.desktop`
and `io.github.flexdinesh.arto-dev.desktop`. On Linux the desktop entry
uses its app ID as the filename and declares `x-scheme-handler/<scheme>`,
`Icon` and `StartupWMClass=<desktop executable>`.
Installers replace the launcher executable and icon with installed paths,
keep the `%u` placeholder, and register the entry and corresponding scheme.
On macOS the bundle plist declares the app ID, URL handler and
`CFBundleIconFile` up front.
The outer bundle ships unsigned for the installer to sign ad hoc after
verification. Preserve the Go linker signatures on the bundled CLI.
macOS 13.0 is the minimum for the pinned Go toolchain. Linux desktop requires
glibc, GTK 3 and WebKitGTK 4.1.

Check the artifact's `size` and `sha256` before extracting. Then check
`cli.sha256` and `shell.sha256` (desktop only) against the unpacked
executables. After staging a desktop, run the shell with `--self-check`
to confirm it resolves the expected CLI and both report the manifest's
identity, version, commit and local `protocol`. The service names in the
manifest are for the selected identity. Activating the service and
registering the launcher are installer operations.

The build and verify commands above create real local fixture directories.
Use two distinct output paths and explicit versions, such as `0.0.0` and
`0.0.1`, for upgrade fixtures. Use a `dist` directory alongside them for
stable/dev coexistence.

## Verification scope

`release:verify` checks the exact asset and checksum inventory, archive
structure, executable SHA-256 hashes and build IDs, ELF and Mach-O
architectures, app registration, notices and matching bundled CLI bytes.
`-all` requires the complete cross-platform inventory. `-smoke` executes the
host's CLI and shell only, with a temporary profile and no display. It
checks readiness, SQLite creation, the library HTML and fingerprinted CSS
over a Unix socket. Linux smoke uses a kernel filter to deny all non-Unix
sockets and probes both IPv4 and IPv6 before starting a binary. For offline
macOS smoke, run on a Mac with network access disabled externally.

The installer check builds two native Linux fixtures (amd64 or arm64) and exercises the
stable installer and updater, including the desktop path. It runs in applicable
PR validation and before the manual release workflow publishes. The release
build verifies the full cross-platform inventory. Record the commit, archive
checksums, OS, architecture and result for each native run before publishing.

| Target | Verify archives | Run in a clean native test account |
| --- | --- | --- |
| macOS universal desktop, Intel and Apple Silicon headless | Both Mach-O slices and matching thin CLIs | Check strict signing, Launch Services, launchd, WKWebView and notification permission and activation after Quit. Exercise each architecture. |
| Linux x64 desktop and headless | amd64 ELF and matching bundled CLI | Check the systemd user service, launcher registration, WebKitGTK, and D-Bus notification activation after Quit. |
| Linux ARM64 desktop and headless | arm64 ELF and matching bundled CLI | Repeat the installed Linux checks on ARM64, including WebKitGTK and the no-display headless service. |

Use [native installer verification](install.md#installer-verification)
and the [desktop checks](desktop.md#verification). Start with the printed
agent setup (`npx skills add`, then the skill) and authoring commands before
opening Desktop. Create, update and reopen
a page with an image, slides and a self-contained HTML artifact. Check
search, version conflicts, revision history and copied draft links. Run the
reading and authoring flow with network access disabled, including an
interaction inside the HTML document. On a separate clean profile, start
the desktop and an agent together and confirm that they share one owner,
one Personal persona and one welcome page. Delete the welcome page,
restart, and check that it stays deleted.

Use the previous release's actual files and database for an update rehearsal.
For a schema-changing upgrade, the Linux managed headless check exercises the
installed update, verifies the automatic pre-migration snapshot, then restores
and opens it with the previous release. It requires Python 3, `sqlite3` and
an available systemd user manager without an existing Arto unit.

```sh
bash scripts/install_migration_test.sh ./previous-release ./current-release
```

[Install Arto Dev alongside stable](development.md#install-arto-dev-from-a-commit) and verify that their
data, links and services are independently usable. Uninstall Dev
first and verify that stable stays usable and Dev's database is retained.

Before a deployed rollout, rehearse with a disposable copy of a populated
database. Check authentication, account isolation, admin and public routes,
OAuth and readiness. For the upgrade that drops personal access tokens,
switch clients to OAuth before the cutover. Back up the database and stop
every old replica before starting the new version. Old replicas still query
the token table, and the schema-version guard blocks their restart after
migration. Validate OAuth access and refresh with a connection established
before the upgrade.

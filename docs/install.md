# Local install

To install, update or uninstall Arto, read the
[Quick start](../site/src/pages/docs/quick-start.mdx). To set up agents, read
[Connect your agent](../site/src/pages/docs/agents.mdx). This page covers
recovery and how the installer works. To run a commit beside stable Arto, see
[Install Arto Dev](development.md#install-arto-dev-from-a-commit).

## Recovery

A build refuses to open a database with a newer schema. The installer reports
the release version, database path, schema and snapshot location. A failed
migration or start can restore compatible binaries. If migration has already
committed beyond the previous build's schema support, the installer keeps a
compatible build on disk. It does not overwrite user data to make a downgrade
work.

1. Note the release and schema in the error. Check `arto service status`
   and `service.log` in the data directory. Use a release that supports
   the installed schema if you want to keep the current database.
2. To restore a snapshot, quit the desktop and stop the service. Follow
   [the SQLite snapshot and restore procedure](storage.md#restore-with-the-service-stopped)
   to verify the backup, set aside the current database and sidecars, and
   restore the verified snapshot. Restoring a snapshot omits changes made
   after it was taken.
3. Install the corresponding release with `arto update --version X.Y.Z` or
   `arto update --from DIR`. Start the service and verify your library.

## How the installer works

`scripts/install.sh` needs `tar`, `sha256sum` or `shasum`, and `curl` for online
installs. It takes GitHub's latest stable release unless given `--version X.Y.Z`
or `--from DIR`. The directory needs the manifest, the checksum list, the
platform's thin CLI archive and, for desktop, its desktop archive. See
[releases](release.md) for asset names. Hashes catch corruption, not a hostile
source.

- **Activation.** The installer stages the payload on the same volume, takes a
  per-user lock, verifies ownership and activates files by atomic rename. After
  an interruption, rerun install, update or uninstall to reconcile the
  activation journal.
- **Collisions.** It refuses PATH entries, applications, launchers and service
  definitions it doesn't own. Their owner must move them first.
- **Updates.** A repeated install or update keeps the install type. A running
  installer-owned service restarts on the new version; a stopped one stays
  stopped. Quit the desktop and stop a foreground service first, and use the XDG
  paths used at registration.
- **macOS.** The script verifies the payload, signs the unsigned outer bundle ad
  hoc and verifies the result strictly. It keeps a valid Developer ID signature
  and the bundled CLI's original bytes. Opening an unsigned bundle from a browser
  download is unsupported.
- **Agents.** It installs no skills and registers no MCP server, and prints the
  setup text instead. Upgrading removes unedited `arto-local` skill copies left
  by earlier installers. `--no-skills` is accepted and has no effect.
- **Uninstall.** It removes owned binaries, the PATH link, the service
  definition and the desktop registration. The database, `files/`, backups, logs,
  preferences and lock files stay.

| Location | Installed files |
| --- | --- |
| `~/.local/lib/arto/` | Install record, locks, and executable payload on Linux or headless macOS |
| `~/.local/bin/arto` | Symlink to the installed CLI |
| `~/Applications/Arto.app` | macOS desktop bundle registered with Launch Services |
| `${XDG_DATA_HOME:-$HOME/.local/share}/applications/io.github.flexdinesh.arto.desktop` | Linux launcher and `arto://` scheme association |
| [Service paths](local-service.md#locations) | Per-user systemd unit or launchd definition, data and startup log |

## Installer verification

Build two complete release directories from the same clean source using
`0.0.0` and `0.0.1`.

```sh
mise run release -- 0.0.0
mise run release -- 0.0.1
bash scripts/install_test.sh .scratch/release/v0.0.0 .scratch/release/v0.0.1
```

The Linux fixtures cover headless operation, repeat installs, upgrades,
same-version updates, printed agent setup, altered artifacts, collisions,
newer schema refusal and data retention. Set `ARTO_TEST_REQUIRE_DESKTOP=1`
to require desktop coverage on a machine with the Linux desktop libraries.

Run `scripts/install_native_test.sh` with the same two directories in an
isolated desktop test account to exercise the actual launcher, link handler,
and managed service. On Linux use an available systemd user manager and
display, including Xvfb. On macOS run from a disposable GUI login with
`ARTO_NATIVE_DISPOSABLE_MACOS_USER=1` for strict signature checks, Launch
Services and launchd. Cross-builds do not replace these checks.

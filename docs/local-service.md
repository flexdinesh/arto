# Per-user local service

The desktop, CLI and stdio MCP share a private HTTP Unix socket. The first
client starts the service on demand. Closing or explicitly quitting the desktop
leaves the service running. Use `arto service stop` to stop it deliberately.
Managers may stop their user services when the user session ends.

## Commands

| Command | Behavior |
| --- | --- |
| `arto version [--json]` | Show the binary's identity, version and local protocol. JSON also includes the commit when available. |
| `arto service start` | Reuse a compatible running instance, including a foreground instance, or start the managed service. |
| `arto service status` | Show resolved paths, state and the running instance's identity, version, PID and protocol when reachable. |
| `arto service stop` | Stop only the managed service. |
| `arto service restart` | Replace the managed process and refresh its definition for this executable. A foreground process should be stopped from its own terminal. |
| `arto service uninstall` | Stop and remove the managed definition. Keep data and diagnostics. |
| `arto service run` | Run in the foreground and print startup diagnostics to stderr. Stop it with Ctrl-C. |

Except for `run`, the service commands accept `--json` and `--wait` (up to
20 seconds). On failure, stderr contains diagnostics and JSON still contains
one status object. Failed or unavailable operations exit nonzero. A successful
status query can report a stopped service. A cancelled client start cleans up
the managed start it requested. A healthy reused process stays up.

`arto -config <path>` runs the deployed server. `arto service run` starts the
local product on the private Unix socket.

## Configuration

The service reads `<data dir>/config.toml` (shape and rules in the
[configuration reference](storage.md#configuration-reference)). When it is missing, the first start
writes this default under the data lock, atomically and with mode `0600`:

```toml
mode = "local"

[storage.data]
backend = "sqlite"
path = "arto.db"

[storage.files]
backend = "filesystem"
path = "files"
```

Relative paths resolve against the data directory. Later starts reuse the file,
including your edits, which apply on the next start. The file must be a regular
file (not a symlink) that only its owner can write. A local file accepts only
`mode` and `[storage]`; `[server]`, `[site]`, `[auth]`, `[openai]`, `base_url`
and `log_level` belong to deployed mode and are errors here. `mode = "deployed"`
fails before the service opens a database or publishes its socket.
`[storage.data] backend = "postgres"` runs the local service on Postgres
([limitations](storage.md#local-mode-on-postgres)). `arto service start`,
`restart` and the agent commands check the file before starting the service.
`[storage.files]` holds uploaded image bytes: `filesystem` (default `files` in
the data directory, created owner-private) or `s3`
([S3-compatible storage](storage.md#s3-compatible-storage)). Images from before file storage move there in the background on the next
start; see [local storage](storage.md#image-files).

`arto config check` prints the resolved file with secrets redacted, or the
default it would write, and never writes it. Release `install` and `update`
read the same file to find the SQLite database they check and snapshot; a
Postgres backend skips those checks.

## Locations

| | Linux | macOS |
| --- | --- | --- |
| Data | `$XDG_DATA_HOME/<id>` or `~/.local/share/<id>` | `~/Library/Application Support/<id>` |
| Runtime | `$XDG_RUNTIME_DIR/<id>`, or `/run/user/<uid>/<id>` when available | `/private/tmp/arto-runtime-<uid>/<id>` |
| Runtime fallback | `/tmp/arto-runtime-<uid>/<id>` | |
| Manager definition | `$XDG_CONFIG_HOME/systemd/user/<id>.service` or `~/.config/systemd/user/<id>.service` | `<data dir>/io.github.flexdinesh.<id>.plist` |
| Startup diagnostics | `<data dir>/service.log`; manager execution errors in `journalctl --user -u <id>.service` | `<data dir>/service.log`; manager state via `launchctl print user/<uid>/io.github.flexdinesh.<id>` |

`<id>` is `arto` for stable and `arto-dev` for dev. XDG overrides must be
absolute. The registered manager definition pins the data and runtime paths.
Run management commands with the same path environment used for registration.
The installed CLI symlink and the desktop's bundled path can share a
definition when both point to the same executable.
On Linux, the XDG config path must be in the user manager's unit search path.
Arto refuses foreign definitions, systemd overrides, unsafe sockets and unsafe
directories. The socket is `arto.sock` with mode `0600` in an owner-checked
directory with mode `0700`. The SQLite database is `arto.db` in the data
directory unless `config.toml` names another path.

Linux uses the systemd user manager. macOS targets launchd's background
`user/<uid>` domain. Neither registration enables login startup. If the user
manager is unavailable, `arto service run` provides foreground operation
without a display or manager. Run the service as your regular OS user.

## Integration

- Build dev executables with `-ldflags '-X main.identity=arto-dev'`. Both
  channels can set `main.version` and `main.commit`.
- Desktop and agent adapters resolve paths with `localservice.Resolve`, then
  call `NewController(paths, build, absoluteArtoExecutable).Ensure(ctx)`.
  Send requests through `localservice.HTTPClient(paths)` at
  `localservice.Origin`. A build version difference is visible in the
  handshake. The installation identity and protocol must match.
  Protocol 2 requires the private agent routes. If a protocol 1 service is
  still running after an upgrade, use the new binary's `arto service restart`
  or restart the foreground process.
- The executable's `dispatch` function in `cmd/arto/main.go` is the top-level
  command registration point. The local product composition callback is
  `openLocalProduct` in `cmd/arto/local.go`, which calls `app.OpenLocal`.
  The launcher holds the data lock during initialization, binds the socket
  after initialization succeeds and closes the database during shutdown.
- `web.RegisterLocal` registers library, reader, revisions and owner actions.
  The local router binds SQLite's persisted installation owner to each
  request via `authn.User`. The request carries no session credentials.
- `app.LocalOptions.RegisterAgent` receives a separate mux and the shared
  `agentops.Service`. The CLI and stdio bridge connect to
  `http://agent.arto.local/_/agent/cli` and `http://agent.arto.local/_/agent/mcp`
  over the Unix socket only. The service resolves the caller with `authn.User`
  and records the revision source from the selected route. Use the fixed
  `localservice.Origin` for webview forwarding. Requests on that origin to
  `/_/agent/` return 404, as do browser requests to the agent host.
- See [local agent commands](local-agents.md) for the CLI and stdio contract.

## First boot

The installation record, owner, Personal persona, private new-post default,
and published welcome page commit together. The regular post write path
renders and indexes the welcome page and records revision 1 with
`via = 'local-bootstrap'`. The first write has no publish notification.
Restarts preserve edits and deletions.

Use `installation.owner_id` in the local database to inspect the owner ID.
List personas by owner and artifacts through the library or `agentops` to
discover seed content. The owner and the content IDs are generated and
persisted by the installation. The welcome revision source identifies the
seed while it exists.

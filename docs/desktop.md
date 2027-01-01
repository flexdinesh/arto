# Arto desktop

The MyGo shell in `desktop/app` opens the shared Arto library over the
[private per-user service](local-service.md). It waits for a compatible
service, reuses a ready instance, or starts it through the user manager.
Until then the window shows the library's frame with skeletons, served from
the shell's own binary, so it never opens blank.
The native recovery dialog shows the problem, a terminal command or
reinstall instruction, and **Retry**. A failed form is never submitted again
by Retry. Closing the window or choosing Quit leaves the service available to
the CLI and stdio MCP. On Linux, choose **File > Quit** or press Ctrl+Q.

A local artifact link uses only the installation scheme and artifact ID.
The first instance opens it after service readiness. A later launch passes
it to the existing window. The UI resolves the ID for the local owner,
including drafts, and shows its normal 404 when the artifact is absent.
Malformed links show a native message. Explicit HTTP and HTTPS link clicks
in the shared UI open the default browser.

The bridge checks the scheme, authority, route, method and browser origin
before forwarding to the fixed UI authority over the Unix socket. It
preserves the shared UI and frame CSPs and denies popups and native bindings.
Authored code runs in the existing opaque-origin frames. Browser handoff
requires a trusted click in the top-level shared UI and a private,
window-scoped value. The bridge consumes and strips its single-use redirect
ticket before forwarding the destination GET and optional flash cookie.

## Edit artifact metadata

Open **Details → Edit metadata** on an artifact to change its title, summary,
cover, canonical URL or slug. Clear an optional field to remove its value.
Clearing the slug generates a new address. Desktop links keep their stable
artifact ID. Save creates one revision for the changed fields. Cancel returns
to Details. Agents continue to edit the artifact's source.

## Publish notifications

Settings → Notifications turns on alerts for this installation. A CLI or
stdio MCP first publish can show the artifact's title even after Quit.
The notice is a job queued in the publish transaction; the service shows it
once. Turning notifications off drops pending notices. Unshown notices can
survive a service restart for up to five minutes. A notice gets one attempt,
so a restart cannot replay it; a crash while showing it can lose it.

On macOS the installed bundle supplies the notification identity and receives
the click. Permission follows its bundle ID in System Settings. On Linux the
user service listens for clicks on the session bus and starts the exact
installed launcher with `gio`. The daemon must support actions. Desktop policy can
suppress alerts without reporting a permission change to Arto. A Linux
notification whose issuing service process has crashed can lose its action.

For installed acceptance on each platform, start with a fresh profile and
check off, enable, denial or suppression where exposed, and revocation. Quit
the desktop and publish from both CLI and stdio. Click each native notice to
open its exact artifact and verify the other installation stays closed. Edit,
unpublish and republish those artifacts, then restart the service and check
that no notice repeats. A headless install should publish without contacting
the graphical session. Record which OS or notification daemon you tested.

## Release builder contract

See [Local Arto releases](release.md) for the build commands, asset
inventory and installer contract.

| Input | Stable | Dev |
| --- | --- | --- |
| Go `main.identity` and URL scheme | `arto` | `arto-dev` |
| Display name | Arto | Arto Dev |
| Desktop app ID | `io.github.flexdinesh.arto.desktop` | `io.github.flexdinesh.arto-dev.desktop` |
| Linux desktop executable | `arto-desktop` | `arto-dev-desktop` |
| Bundled CLI relative to resources | `bin/arto` | `bin/arto-dev` |

Build the CLI from `./cmd/arto` at the repository root after `mise run css`
and `mise run frontend`. Both asset sets are embedded in the binary.
Build the shell from its own `desktop/app` module, which pins MyGo v0.9.0.
Use `CGO_ENABLED=0` and stamp both binaries with the same
`-X main.identity=<scheme> -X main.version=<version> -X main.commit=<commit>`.
The CLI contains the embedded UI. The shell resolves resources with MyGo.
On macOS use `Contents/Resources/bin/<scheme>` and declare the app ID and
scheme in the bundle's `CFBundleIdentifier` and `CFBundleURLTypes`.
On Linux the directory containing the desktop executable is the resources
directory. Its launcher uses `Exec=<installed shell> %u`,
`Icon=<installed icon>`, `StartupWMClass=<desktop executable>` and
`MimeType=x-scheme-handler/<scheme>;`. Register the corresponding scheme
with the installed desktop entry. Keep the service executable at a
persistent installation path.

Run `<desktop executable> --self-check` directly in the unpacked layout.
It resolves the CLI, runs `version --json` and rejects an incompatible
identity, protocol, version or stamped commit. Its JSON includes
`appId`, `name`, `scheme`, `resources`, `cli`, `desktop` and `cliBuild`.
The command exits before acquiring the single-instance lock, opening a
window or contacting the service. Review the platform registration metadata
alongside its output. Linux desktop execution uses GTK 3 and WebKitGTK 4.1.
The headless CLI and server are built from the root module without MyGo.

## App icon

Stable Arto and Arto Dev have different icons so both installations can sit
side by side in a launcher or Dock. Arto uses the web app icon's lime-400 stem and
pine-25 bowl on pine-950. Arto Dev uses an ink-950 a on yellow-400, and its
window shows the same yellow mark. macOS gets a full-bleed square, which macOS
26 and later round. Linux gets a rounded tile with a margin, because launchers
draw the file as it is ([ADR 0066](adr/0066-app-icons.md)).

`internal/appicon` renders them in Go from the identity at build time,
with no checked-in image files, so they cannot drift from
`tokens.css` (`internal/ui` tests check the colours). `tools/release` adds a
1024px PNG beside the Linux shell (`<app ID without .desktop>.png`) and an
`AppIcon.icns` (PNG entries from 32 to 1024px) to the macOS bundle's
`Contents/Resources`, named by `CFBundleIconFile`. The Linux installer
points the launcher's `Icon` at the installed PNG. MyGo names the GTK
window class after the executable (`arto-desktop` or `arto-dev-desktop`),
and `StartupWMClass` ties the window to its launcher and icon. Installing
over a release that predates icons replaces that release's own launcher.
An edited launcher is left alone.

## Verification

The committed-HEAD workflow runs the desktop module's race tests. The
[compatibility fixture](../desktop/fixture/README.md) covers the two authored
frame types, document CSP, form body, redirect and native clipboard behavior
on the actual WebKit engine.

On Linux, install GTK 3, WebKitGTK 4.1, Xvfb, D-Bus and `xdotool`. Build the
Arto Dev CLI and shell as above into `<scratch>/bin/arto-dev` and
`<scratch>/arto-dev-desktop`. Build the test driver next to the shell:

```sh
cd desktop/app
CGO_ENABLED=0 go test -c -o <scratch>/native-desktop \
  -ldflags '-X github.com/flexdinesh/arto/desktop/app.identity=arto-dev'
dbus-run-session -- xvfb-run -a bash check-linux.sh <scratch>
```

The driver runs the production entry point against the real CLI in isolated
XDG directories. It replaces the default HTTPS handler only within that
profile with a recorder. It checks welcome and empty states, relative media,
artifact views and revisions, status redirect and one-shot notice, interactive
HTML, copied links in each status, external browser handoff, cold and warm deep
links, malformed and missing targets, saved Appearance across launches, service
availability after Quit and window close, and service failure followed by
Retry against a foreground service. The desktop uses an immediate theme
switch because WebKitGTK can crash while capturing a view transition.

On macOS, run the fixture and use the installed Arto Dev bundle for the same
journey in WKWebView, including opening a copied link with `open` while the
app is closed and while its window is already open. Record native toolkit and
OS versions. A Darwin cross-build does not exercise Launch Services or
WKWebView. Stage tracks that installed check with the Arto Dev installer.

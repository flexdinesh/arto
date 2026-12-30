# Arto desktop compatibility fixture

This standalone Go module pins MyGo v0.9.0. It serves a small Go template over
`mygo://localhost` and a temporary Unix socket. It uses Arto's asset handler,
template partials, Markdown renderer, HTML artifact renderer, and browser
runtimes. The form handler models the status change and flash-cookie contract.
The fixture needs neither an Arto installation nor a database.

## Run

From the repository root, then in the fixture module:

```sh
mise run css
cd desktop/fixture
go test -race -count=1 ./...
go vet ./...
CGO_ENABLED=0 go build -o /tmp/arto-mygo-fixture .
/tmp/arto-mygo-fixture -check
```

Native checks write `arto://artifact/fixture` to the system clipboard. Run on a
logged-in macOS desktop for WKWebView. Record `sw_vers`, `uname -m`, and the
suite output. On Linux install WebKitGTK 4.1 (for example Ubuntu's
`libwebkit2gtk-4.1-0` or Arch's `webkit2gtk-4.1`) and run in a desktop session.
For Linux without a display, run the same binary with
`dbus-run-session -- xvfb-run -a /tmp/arto-mygo-fixture -check` as a non-root
user. Xvfb supplies only the display. MyGo still uses the system WebKitGTK.
Record the distro, architecture, WebKitGTK package version, and suite output.

Run again with `-check -raw-redirect` to probe whether the engine follows a
scheme 303 and carries the flash cookie. If the engine stays on the POST URL,
the diagnostic explicitly loads the target to check cookie handling
independently. A failing raw run is expected on the Linux setup below.
Without `-check`, open the preview, click **Publish**, reload, and try
**Artifact → Copy Link**.

Compile for the other target architectures independently:

```sh
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o /tmp/arto-fixture-darwin-arm64 .
CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -o /tmp/arto-fixture-darwin-amd64 .
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o /tmp/arto-fixture-linux-arm64 .
```

## Results

| Environment | Result |
| --- | --- |
| Ubuntu 24.04.4 LTS amd64, WebKitGTK 4.1 package `2.52.6-0ubuntu0.24.04.2`, real WebKitGTK under Xvfb, MyGo v0.9.0, Go 1.27.3 | Passed server-rendered navigation, stylesheet, module imports, image, form body, host-handled 303 and one-shot notice, both artifact scenarios, agent and IPC isolation, popup and external navigation denial, and native clipboard readback. Container used no network and ran as UID 1000 with WebKit's sandbox enabled. |
| Same Linux environment, raw scheme response | The service received one same-origin POST and sent 303, but WebKitGTK stayed on the POST URL. An explicit native GET also arrived without the flash cookie. |
| Darwin arm64 and amd64, Linux arm64, Go 1.27.3 and MyGo v0.9.0 | CGO-free cross-builds passed. |
| macOS WKWebView | Open. No native macOS desktop or runner was available. Run both fixture modes there before relying on this result. |

Go tests exercise the Unix transport, permissions, method and route policy,
origin checks, headers, redirect validation, and concurrent attempts to
consume the same notice. Cross-builds verify compilation. The engine results
come from the native suite, which uses MyGo evaluation to drive and observe
the actual WebKit documents.

## Production host handoff

**Transport and routes.** Reuse the fixed-origin scheme handler and a Unix
transport which ignores proxy environment, request authority, and arbitrary
redirects. The fixture socket lives under a mode-0700 directory with mode
0600 on the socket. The service routes UI and agent traffic separately.
Mount the webview over the local UI route set only:

| Fixture methods | Paths |
| --- | --- |
| GET, HEAD | `/`, `/p/fixture`, `/_/artifacts/fixture`, `/media/preview.png`, `/static/<clean asset path>`, `/probe.js` |
| POST | `/p/fixture/status` |

Replace fixture identifiers with the real local route patterns and typed
IDs, and enumerate the management actions actually shipped. `/probe.js` is
test-only. Use the UI mux as the destination where possible, and keep the
shell's method and route allowlist. Exclude `/mcp`, agent RPC, hosted account
and admin bootstrapping, OAuth, and any unregistered paths. The fixture mounts
a counting `/mcp` sentinel on the service side to prove it stays unreachable
from the view. No fetch plugin or TCP listener is required.

**Origins and request headers.** Validate the literal scheme and authority
`mygo://localhost`. For a POST require exactly that `Origin`. For reads allow
it or absence, and reject explicit `null`, foreign or repeated origins. If
present, `Sec-Fetch-Site` must be `same-origin` or `none`. GTK 2.52 sent the
expected origin on the plain form, with no fetch metadata. Use
`Host: arto.invalid` on the Unix hop and rewrite the validated `Origin` to
`http://arto.invalid` so Arto's existing `authn.SameOrigin` host check applies.
Preserve `Content-Type`, `Accept`, `If-None-Match`, `If-Modified-Since`,
`Range`, `If-Range`, and validated `Sec-Fetch-Site`. Preserve the body when
the engine omits `Content-Length`. Drop browser authorization, other cookies,
referer, forwarding headers, and CORS grants. Do not trust `CallerPage` as
proof of which frame made a scheme request.

**Response headers.** Preserve status, body, `Content-Type`, `Content-Length`,
`Content-Range`, `Accept-Ranges`, `Cache-Control`, `ETag`, `Last-Modified`,
`Vary`, `Allow`, `Content-Security-Policy`, `Permissions-Policy`,
`Referrer-Policy`, `X-Content-Type-Options`, `X-Frame-Options`, and
`X-Robots-Tag`. The fixture uses the existing web page policy and forwards
document-specific policies unchanged, including the CSP hash of the Markdown
runtime and the opaque-origin sandbox on both documents. The parent retains
the existing `sandbox="allow-scripts"` and permission restrictions. Tests check
that authored code runs and gets environment data while parent DOM, storage,
cookie persistence, native calls, and the agent fetch stay blocked.

**Redirects and notice.** Use one Unix round trip per request. Accept only a
validated 303 from the declared POST to its declared UI GET. The fixture
requires an exact root-relative path; adapt this to the production redirect
targets and legitimate view query parameters. For raw testing, forward the
app-local `Location` plus only host-only, HttpOnly, SameSite=Lax
`arto_flash`. The Linux engine needs the host adapter: retain the short-lived
notice in per-window memory, finish the form navigation with an empty,
sandboxed no-store response, then issue the validated GET from native code.
Bind that GET to a single-use, random query ticket. Strip the ticket before the
Unix hop. The service's normal GET consumes the cookie and server-renders the
notice. The bridge neither exposes cookie contents to WebKit nor accepts
browser-supplied flash cookies in this mode. A reload has nothing left to
consume. Invalid or unexpected redirects fail closed. For multiple production
windows, index redirect state by native page identity.

**Navigation and native API.** Use `PageOptions.Untrusted` for this window and
add no trusted origins, permission handlers, IPC services, or fetch plugin.
The fixture's inert binding is available only under `-check`; the test
requires it to be rejected even when navigating directly to an artifact's
document. Admit the two known sandboxed document routes in the navigation
policy. MyGo v0.9.0 on WebKitGTK before 2.56 can report an iframe navigation
as top-level. Direct visits to these routes are covered by the document CSP
and window-wide IPC denial. Keep navigation on the app scheme. Reject popups
by default. Any future OS-browser open action needs a trusted user action
and its own URL policy, independent of iframe navigation callbacks.

**Links.** The native Copy Link action derives a deep link from the validated
post route and writes it via MyGo's clipboard API. It includes no window
origin, redirect ticket, or browser URL. Production still needs OS deep-link
registration, owned-artifact resolution, and separate stable and dev schemes.

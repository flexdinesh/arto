# 0012. Installable app and Web Push for new posts

Status: accepted. Delivery amended by [ADR 0025](0025-storage-backends.md): deliveries are
River jobs (`push_deliver`), not `push_jobs` rows. Trigger amended by
[ADR 0030](0030-events-on-river.md): deliveries are enqueued in the publish transaction.
Audience amended by [ADR 0042](0042-teams.md): a team-visible first publish notifies the
team's other members, with a per-user per-team opt-out.

## Context
Owners read on their phones, and agents publish whenever they finish. Without a notification an
owner only learns about a new post by opening the feed. PRODUCT.md promised no third-party
requests at runtime; Web Push cannot work without one, because the server must hand each message
to the browser vendor's push service (Google, Mozilla, Apple, Microsoft), which delivers it to
the device. iOS shows web notifications only for a site added to the Home Screen.

## Decision
- **Installable shell.** A web app manifest (`/manifest.webmanifest`, standalone, scope `/`),
  icons drawn in pure Go from the wordmark's b at startup (graphite ground, lime stem, paper
  bowl; a maskable variant, an apple-touch icon and a monochrome badge), a root service worker
  (`/sw.js`) and a static `/offline` page. The worker caches only the offline page and its
  styles (and, since [ADR 0048](0048-launch-page-and-skeletons.md), the launch page); it never
  caches posts or any other response (pages are private and `no-store`).
- **Trigger.** A post's first publish (`published_at` goes from unset to set, by create, update
  or status change) notifies its owner's devices, unless the owner published it in the browser
  (`via` `web`). Edits, unpublish and republish never notify. `posts` reports the first publish
  to `posts.Options.Events` inside the publish transaction; `app` wires it to `notify`, which
  enqueues the deliveries in that transaction (ADR 0030).
- **Per session, per device, opt-in.** A subscription is turned on from Settings > Notifications
  only (no unprompted permission request) and belongs to the session that turned it on
  (`push_subscriptions.session_hash` references `sessions` with `ON DELETE CASCADE`): signing
  out, a password change, disabling or session expiry stops that device. Only live sessions of
  enabled owners receive anything. An endpoint subscribed by another user moves to them and loses
  anything queued for the previous owner.
- **Endpoint allowlist.** The server POSTs to whatever endpoint a browser supplies, so `notify`
  accepts only https endpoints on the default port of the known push services
  (`fcm.googleapis.com`, `android.googleapis.com`, `updates.push.services.mozilla.com`,
  `*.push.apple.com`, `*.notify.windows.com`). The client never follows redirects.
- **Content.** The payload is encrypted for the device (RFC 8291) and carries the post title (or
  its excerpt when untitled, 80 characters) and a 120-character excerpt, plus the post path. The
  service worker coalesces: while a "new posts" notification is showing, the next one replaces it
  silently with "N new posts" opening the feed; opening the feed clears it.
- **Delivery.** `notify` owns the VAPID key pair (generated once, stored in `push_keys`, never
  rotated), subscriptions and durable deliveries (originally `push_jobs`; now `push_deliver`
  jobs on `internal/jobs`, ADR 0025). The worker sends with bounded concurrency, retries 429/5xx/network failures with exponential backoff from
  30 s to an hour (honouring `Retry-After`) for up to 24 hours, forgets a subscription on 404/410
  and drops a message on any other 4xx. The queue stops after the HTTP server drains, before the
  database closes; queued messages survive restarts.
- **Library.** `internal/webpush` wraps `github.com/SherClockHolmes/webpush-go` (VAPID, aes128gcm)
  and, like `internal/google`, knows no arto package; only `app` imports it.

## Consequences
- The server makes outbound requests to the browser vendors' push services; they learn when a
  device is notified, not what the notification says. PRODUCT.md's constraint now covers what
  pages load, with push delivery as the stated exception.
- Deliveries commit with the publish: no notification is lost between them, and a failure to
  enqueue fails (rolls back) the publish.
- Notifications stop silently when a session expires (30 days idle, 90 at most); signing in again
  and turning them on restores them.
- iPhone and iPad users must add arto to the Home Screen and sign in inside it (the installed
  app has its own cookies) before notifications can be turned on.
- A browser whose push service is not on the allowlist cannot turn notifications on; extending
  the list is a code change.
- Rotating the VAPID key would invalidate every subscription; there is no rotation path.

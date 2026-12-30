# 0064. Rate limits are opt-in, and bounds that need no counting

Status: accepted. Date: 2026-12-30. Amends [ADR 0005](0005-identity-and-access.md) (the login
throttle was always on) and [ADR 0007](0007-mcp-oauth.md) (pending requests, client retention and
remembered consent).

## Context

arto is becoming public, so instances run on the open internet and strangers can read every limit.

- The password throttle was always on. Its key is the email, so anyone could lock a known account
  out for 15 minutes at a time, and operators who limit at their proxy could not turn it off.
- Anyone could register an app and open `/oauth/authorize` without signing in. Both wrote rows
  under a fixed cap, so a visitor could fill it and stop every new connection.
- The consent page showed only a name the app chose for itself.
- A small Markdown document could take seconds of CPU and hundreds of megabytes to render, and
  a deck with two equal headings never finished.
- The profile page showed one operator's privacy policy and terms on every instance.

## Decision

- **`[rate_limit] enabled`, default false.** On, it counts in `login_throttle`, shared by replicas:
  10 password attempts per account, 100 password sign-ins and 60 app registrations or signed-out
  authorization requests per client address, each per 15 minutes. Off, nothing is counted. Local
  mode refuses the table.
- **`rate_limit.trusted_proxies`** lists the peers whose `X-Forwarded-For` is read, from the right.
  Otherwise the address is the connection's. IPv6 counts by /64.
- **Storage bounds need no counter.** A signed-out authorization request stores nothing: the
  request itself goes through `/login`. An app that never connected is dropped after 24 hours. At a
  cap, the oldest unused row makes room; a connected app is never evicted.
- **Consent names where access goes** (the callback's host, or this computer), and says that a
  self-registered app chose its own name. A loopback callback always shows the page, since any
  local program can listen there.
- **Rendering is bounded always**: 50,000 table cells and 8 MiB of HTML. A new document over
  that is a validation error; a stored one shows its source.
- **Legal text belongs to the operator**: `site.privacy_url` and `site.terms_url` are linked in
  Settings when set.
- A set-password link works only while the admin who made it is an enabled admin.

## Consequences

- A default server does not limit password guessing. The docs say so, and point to `[rate_limit]`
  or the reverse proxy.
- With limits on behind an unlisted proxy, every visitor shares one address.
- With limits on, knowing an email is still enough to lock that account's password sign-in for a
  while. Google sign-in is unaffected.
- With limits off, enough registrations can still push out apps that have registered but not yet
  connected. They register again on the next try.

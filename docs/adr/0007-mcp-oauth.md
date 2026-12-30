# 0007. Embedded OAuth for local MCP clients

Status: accepted (implements the MCP OAuth portion of ADR 0005). Amended by
[0042](0042-teams.md): consent picks one team, `oauth_connections.team_id` records it and a
token acts as (user, team).

## Context

Local coding agents should connect by adding the MCP URL, signing in through the browser and
approving access. Deployment remains LAN-only. Personal access tokens must keep working, and
agent access must retain the same ownership rules as browser access.

## Decision

- Embed Fosite for authorization-code, PKCE S256 and refresh flows. Public clients only, using
  `token_endpoint_auth_method=none`. The one content permission is `mcp`; `offline_access` is
  protocol metadata only. Do not enable implicit, password, device, client-credentials or OIDC flows.
- `oauthserver` owns protocol HTTP, discovery, registration, Fosite conversion and consent pages.
  It imports no other adapter. `identity` owns transport-free state, SQL and credential lifecycle;
  `account` owns connected-app settings. `app` composes PAT/OAuth verification.
- Advertise RFC 9728 protected-resource and RFC 8414 authorization-server metadata. Support Client
  ID Metadata Documents and dynamic registration fallback. Fetch metadata anew on browser
  authorization using bounded public-only HTTPS, pinned validated IPs, no redirects or environment
  proxy, TLS verification and size/time limits. Client names are unverified metadata.
- Persist validated client snapshots for token exchange/restart. Extend registration retention
  through active connection lifetime so cache expiry cannot interrupt refresh.
- Bind browser authorization to an HttpOnly cookie and expiring server-side state. Validate
  redirects before redirecting responses. Support HTTPS and native HTTP loopback callbacks with
  port variation only. Remember explicit consent per user/client/scope.
- Bind credentials to user, client, connection and canonical MCP resource. Codes are single-use,
  five minutes; access tokens ten minutes. Refresh tokens rotate every exchange. Connections have
  a 30-day idle and 90-day absolute lifetime.
- Store only credential hashes/signatures and sanitized protocol snapshots. Persist the random
  HMAC key in SQLite for restart and backup/restore. Backups contain that key and remain sensitive.
  Keep consumed code/refresh tombstones through family expiry.
- Serialize whole exchanges in identity-owned SQLite transactions. Replay rolls back issuance
  but commits family revocation even when returning `invalid_grant`. Storage errors cannot leave
  partially issued credentials. No metadata network request runs inside a token transaction.
- Revoke removes remembered consent and invalidates all connection credentials. Refresh replay
  revokes the affected connection. Password changes/resets and disabling revoke OAuth access;
  re-enabling does not restore it. Logout affects browser sessions only; PAT policies stay intact.
- Every MCP request checks the credential, live connection and enabled owner. OAuth revisions
  record `oauth:<connection ID>`; PAT revisions retain `pat:<name>`.
- Bound registrations, pending requests, sessions and per-user active connections. Clean expired
  state without discarding replay evidence early; fail closed at capacity.

## Consequences

- One binary and one SQLite file remain sufficient. Migration 0006 adds OAuth state without
  changing PAT storage. Rolling back to an older binary requires a pre-migration database backup.
- Fosite adds dependencies and storage/conversion code requiring vulnerability review. OAuth
  does not add Google sign-in or public ingress.
- Strict refresh replay handling can require reconnecting after a lost refresh response.
- Agents and browsers need LAN access and trusted HTTPS. CIMD needs outbound public HTTPS;
  dynamic registration avoids that metadata fetch for local clients.

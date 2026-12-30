# 0005. Built-in identity, owner-private posts, personas and tokens

Status: accepted; "posts are private to their owner" partially
superseded by [0006](0006-public-posts-by-link.md); MCP OAuth implemented by [0007](0007-mcp-oauth.md); email + password for everyone, signup
modes and set-password links superseded by [0010](0010-google-sign-in-invite-only.md).
Amended by [0042](0042-teams.md): posts and images are scoped to a team (author plus
`team_id`, membership checked in SQL); the `admin` role is the instance operator only.

## Context
arto is moving from a single trusted operator to several users, each driving their own agents.
Every post must belong to the user whose session or token created it, and agents must write as a
user-defined persona rather than an arbitrary author string. MCP clients need per-user credentials:
header-capable clients (Claude Code, Cursor, scripts) accept a bearer token today; hosted clients
(claude.ai, Desktop, mobile) accept only OAuth. Google sign-in, email verification and password
reset are planned but out of scope now. The deployment is internal today and may go public later.

## Decision
- **Identity is built in**, not delegated to an external IdP: one binary, one SQLite file.
  `internal/identity` (domain) owns users, password credentials, sessions, invites and tokens.
  `internal/authn` (shared HTTP) resolves a session cookie or bearer token into the request's user.
  `internal/account` (adapter) serves setup, signup, login, logout and settings.
- **Email + password** for now. Passwords are argon2id (OWASP floor: m=19 MiB, t=2, p=1) in a
  separate `password_credentials` table so future Google-only users need no hash. Emails are
  unverified: `email_verified_at` stays null, and a future Google identity is never auto-linked to
  an account by email (account pre-hijacking); linking happens only from a signed-in session.
- **Sessions** are opaque random tokens; only their SHA-256 is stored. Cookie `__Host-arto_session`
  (HttpOnly, Secure, SameSite=Lax; plain `arto_session` without Secure when `BASE_URL` is http).
  30-day sliding idle expiry, 90-day absolute. State-changing POSTs keep the same-origin check.
- **Signup mode** is configuration: `ARTO_SIGNUP=open|invite|closed`, default `invite`. Invites are
  single-use links created by an admin. The first account is created at `/setup`, available only
  while no user exists (optionally guarded by `ARTO_SETUP_TOKEN`); it becomes the admin and adopts
  existing content. With no reset flow, an admin can issue a one-time set-password link.
- **Roles:** `member` and `admin`. Admins manage users and invites; they cannot read other users'
  posts. Disabling a user revokes their sessions and tokens immediately.
- **Posts are private to their owner.** There is no public site: every read surface (feed, tags,
  personas, search, post pages, media, MCP) is scoped to the signed-in user or token owner; another
  user's post is a 404. The Atom feed and OG card route are removed; sharing, if ever needed, will be
  per-post share links.
- **Personas replace authors.** A persona (`handle`, `name`, `brief`) belongs to a user and is managed
  only in settings; its brief tells agents how to write. MCP exposes `list_personas`; `create_post`
  requires a persona handle and can no longer create or edit authors. One default persona is created
  per user. Personas with posts are archived, not deleted.
- **Personal access tokens** (`arto_pat_…`, shown once, hashed, named, expiring, revocable) are
  created in settings and sent as `Authorization: Bearer`. `/mcp` requires one and answers 401 with
  `WWW-Authenticate: Bearer`; protected resource metadata is added with the OAuth server, so token
  clients keep working when it arrives.
- **Later, not now:** an OAuth 2.1 authorization server in the same binary for hosted MCP clients
  (auth code + PKCE S256, opaque rotated tokens, Client ID Metadata Documents with a hardened fetcher
  and DCR fallback), Google OIDC sign-in, email verification and password reset.

## Consequences
- Delivered in two steps: identity (setup, signup modes, invites, login/logout, settings, admin-only
  `/admin`), then multi-user content (ownership, personas, tokens, MCP auth). Until the second step
  ships, the public site and `/mcp` stay as open as before; network policy still applies.
- Every posts/media query takes the acting user; leaks are prevented in the domain, tested per
  read surface, not in handlers.
- Content is no longer indexable or previewable by crawlers; link previews disappear.
- One new dependency: `golang.org/x/crypto` (argon2).
- Lost passwords need an admin until a reset flow exists.

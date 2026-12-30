# 0010. Invite-only Google sign-in for members, a password door for the admin

Status: accepted (partially supersedes [0005](0005-identity-and-access.md): email + password
accounts, signup modes and admin-issued set-password links); one admin with fixed roles, the
`/admin/password` door and invite-only Google as fixed behavior superseded by
[0014](0014-admin-signup-settings.md) and [0021](0021-admin-in-web-app.md). Amended by
[0042](0042-teams.md): invitations name a team and role; a user with no team cannot sign in.

## Context
arto is going onto a public domain. Accounts must not be creatable by strangers, there must be
exactly one admin, and members should not manage another password. ADR 0005 deferred Google
sign-in and assumed an internal deployment with open/invite/closed signup and email + password for
everyone.

## Decision
- **One admin, made once.** While no account exists, each boot generates a random setup token (in
  memory only) and logs `BASE_URL/setup?token=…`. `/setup` is a 404 without that token and once
  any account exists. There is no other way to create an admin and no way to change roles.
  `ARTO_SETUP_TOKEN` and `ARTO_SIGNUP` are removed.
- **The admin signs in with a password** at the unlisted `/admin/password` (not linked anywhere,
  `noindex`, the 0005 throttle). `Login` succeeds only for the admin role; members get the same
  generic error as a wrong password. A lost admin password is recovered by the operator:
  `arto admin-password-link` prints a one-time, 24-hour set-password URL.
- **Members sign up only through an invite and sign in only with Google.** An invite is locked to
  one email (required). Accepting it runs Google's authorization-code flow with PKCE; the account
  is created only if Google reports that email (case-insensitive) as verified. Members have no
  password; existing member passwords and set-password links are purged by migration.
- **Accounts link to Google by subject**, never by email (`google_identities`, unique per user and
  subject). A Google account whose subject is not linked gets "No account", even if its email
  matches an account; the admin cannot link Google. This keeps 0005's rule against account
  pre-hijacking.
- **No OIDC library.** `internal/google` uses `golang.org/x/oauth2` (already a dependency) for
  the code exchange and reads the identity from Google's userinfo endpoint, server to server over
  TLS, instead of verifying an ID token's signature. State, PKCE verifier and the pending `next`
  or invite travel in a ten-minute HttpOnly, SameSite=Lax cookie checked on the callback.
- **Admin area.** `/admin` (users, invites) is admin-only and, to anyone else, answers exactly
  like an unknown path. Content management for every user moved to `/manage`.
- Google sign-in is optional configuration (`ARTO_GOOGLE_CLIENT_ID`/`_SECRET`, redirect URI
  `BASE_URL/auth/google/callback`); without it the server starts, warns, and only the admin can
  sign in.

## Consequences
- The setup token appears in logs until setup completes: complete setup right after the first
  deploy, and treat early logs as secret.
- `/admin/password` is hidden only by not being linked; its security is the password and the
  throttle.
- Hosted MCP clients' OAuth flow resumes through `/login` (Google). The admin, who has no Google
  link, signs in at `/admin/password` first.
- Member accounts from before this change cannot sign in (pre-launch; none exist in production).
- Email verification for members comes from Google; there is still no email sending or reset flow.

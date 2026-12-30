# 0021: Admin in the web app

Status: accepted. Date: 2026-12-05. Supersedes the separate admin console (binary, image,
domain, app-bound sessions, console sign-in, operator CLI) and the console parts of [0014](0014-admin-signup-settings.md) (settings page location, the
reused setup token, `setup-link`). Amended by [0042](0042-teams.md): admins create and
recover teams and see per-team counts, still never content; an instance admin with no team
reaches `/admin` only.

## Context

An earlier design split administration into `arto-console`, a second binary and image on its own domain
with its own session cookie, sign-in, Google redirect, account page and operator CLI. Its main
reasons were keeping the admin door off the public site and keeping web sessions away from admin
powers. ADR 0014 then let every password account, admins included, sign in on the public web app,
so the door was already public. What remained was cost: two images, two hosts, two Google
redirect URIs, duplicated sign-in and account code, and CLI steps for setup and lost passwords.

## Decision

- **One binary and image, `arto`.** `cmd/console`, `internal/consoleapp`, `config.LoadConsole`,
  `ARTO_SITE_URL`, the Dockerfile `console` target and the `console` mise tasks are gone. CI builds
  and deploys only `arto`.
- **Admin is an adapter in the web app.** `internal/admin`, mounted by `internal/app`, serves
  `/admin` (overview), `/admin/users`, `/admin/invites` and `/admin/settings`. Anonymous requests
  go to `/login`; any signed-in user who is not an enabled admin gets a 404. Every identity admin
  op still checks the actor's role. Admin pages keep the console's strict CSP and `no-store`.
- **Navigation.** Admins see an "Admin" item (shield icon) in the user menu after Manage and
  Settings; members see nothing about admins. Admin pages use the Manage layout: the web shell
  with Feed and Search tabs and a left section nav (Overview, Users, Invites, Settings).
- **One session kind.** Sessions no longer belong to an app; there is one cookie,
  `__Host-arto_session`. Migration `0009_one_app.sql` deletes console sessions and drops
  `sessions.app`. Demotion no longer ends sessions; a demoted admin loses `/admin` on their next
  request.
- **No operator CLI.** While no account exists, every boot issues a new setup token and logs
  `<BASE_URL>/setup?token=…`, unless a token was issued within 5 minutes (replicas starting
  together share it). A lost link needs only a restart. Setup creates the first admin, signs them
  in and opens `/admin`. `/setup` lives in `admin`.
- **Set-password links from Admin.** "Reset link" in `/admin/users` makes a one-time, 24-hour
  `/set-password?token=…` link for any other enabled user (Google-only accounts gain a password),
  shown once and replacing earlier unused links (`identity.PasswordResetLink`). `account` serves
  `/set-password`: it sets the password, ends the user's sessions and OAuth connections and signs
  them in. Admins change their own password in Settings.
- **Content porting removed.** `port-content` and `posts`/`media` `PortContent` are gone; content
  does not move between accounts.

## Consequences

- Admin pages move from a private console host to the public host, protected only
  by an admin session. A stolen admin password or session works from anywhere, for up to the
  session lifetime (30 days idle, 90 absolute), including an installed PWA.
- An XSS on the web app could now reach admin actions. The web CSP allows only same-origin
  scripts and HTML artifacts run sandboxed without same-origin access, so the exposure is small.
- The login throttle is per instance; every web replica multiplies the password attempts allowed,
  admins' included.
- Migration 0009 drops a column old pods query: during a rolling deploy, old pods fail session
  lookups until they are replaced. Console sessions end; admins sign in on the web app.
- Old `arto-console` pods refuse to restart on the new schema (`store.ErrSchemaTooNew`); deployments
  remove the console workload, host and Google redirect URI separately.
- An admin locked out of every admin account has no CLI recovery; another admin makes a reset
  link, or the database is edited.
- Moving an admin to Google no longer carries content: invite the Google address, promote it,
  disable the old account.

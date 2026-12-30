# 0014. Signup settings in the console, a stored setup token, member-only invites

Status: accepted. Replaces web signup modes as configuration (`ARTO_SIGNUP_OPEN`,
`ARTO_PASSWORD_AUTH`), admin-role invites, the in-memory setup token made each boot and turning
off web password sign-in. Signup settings in the console,
the setup token that later boots reuse, `arto-console setup-link` and the console's own sign-in
superseded by [0021](0021-admin-in-web-app.md): settings live at `/admin/settings` and each boot
replaces the setup token. Amended by [0042](0042-teams.md): open signup (`signup_open`) is
removed; accounts come from `/setup` and team invitations, and `/setup` also creates the
default team.

## Context
Web signup policy was two env flags. Changing them needs a redeploy of every web
replica, the console cannot show or change them, and turning `ARTO_PASSWORD_AUTH` off also locked
out every existing password account on the web app, admins included. The setup token lived in one
console process's memory: each boot (and each replica) made a different link, so a restart or a
second replica invalidated the logged URL. Admin invites were a second way to create admins next to
promotion, and every invite stayed usable for seven days.

## Decision
- **Signup policy is an instance setting**, not configuration. `identity` owns a one-row
  `instance_settings` table (`password_signup`, `signup_open`, both default true, `updated_at`,
  `updated_by`). Admins change it on the console Settings page (`identity.Service.UpdateSettings`,
  admin only, in a serializable transaction). `ARTO_PASSWORD_AUTH` and `ARTO_SIGNUP_OPEN` are
  removed; if still set, the web app logs a warning and ignores them.

  | Setting | On (default) | Off |
  | --- | --- | --- |
  | Open signup (`signup_open`) | Anyone may sign up at `/signup` (Google, or a password if password signup is on) | Invite only |
  | Password signup (`password_signup`) | New accounts (open or invite) may sign up with email and password | New accounts sign up with Google only |

- **Password signup governs only new password accounts.** Any user with a password, admins
  included, always signs in to the web app with it (`Login(web, …)` has no policy gate). `/login`
  always shows the email and password form, secondary to Google. Web Settings shows "Change
  password" exactly when the user has a password.
- **Snapshot plus in-transaction check.** The web app keeps the settings in memory (an atomic
  pointer in `identity.Service`), loaded at boot and re-read every 15 seconds by a goroutine `app`
  owns and stops before the database closes; a change is logged. Pages choose forms from the
  snapshot. `PasswordSignup`, `GoogleSignup` and invite signups re-read the row inside their
  serializable transaction, so a stale snapshot never lets through a signup the stored settings
  forbid. The console reads the row directly.
- **Invites always create members**: email-locked, single-use, revocable, valid 48 hours (was
  seven days). Migration `0003` revokes unused admin invites and drops `invites.role`. New admins
  come only from first-boot setup and promotion in the console. The console stays sign-in only
  (password always, Google optional); it has no signup.
- **The setup token is stored**, hashed, in a one-row `setup_token` table with a 24-hour TTL. On
  boot, while no account exists, the console issues a token and logs
  `<console base>/setup?token=…` only if no unexpired token exists (a serializable transaction, so
  replicas starting together issue one); otherwise it logs the current token's expiry and the hint
  to run `arto-console setup-link`. That operator subcommand replaces the token and prints the
  new URL; it fails once any account exists. Setup deletes the row in the transaction that creates
  the first admin.

## Consequences
- A fresh deploy, production included, is open to signups with Google or a password until an admin
  turns both settings off in the console. Do it right after setup.
- Web password sign-in can never be fully turned off for users who have a password. Its protection
  is the password and the login throttle (per instance as shipped, so web replicas multiplied
  attempts; shared through the database since [ADR 0029](0029-two-stateful-dependencies.md)).
  Admin passwords work on the web app too (a web session never opens the console).
- Password signup does not verify email: while open signup and password signup are both on,
  anyone can claim an address they do not own, blocking its owner from signing up with it.
- After a toggle, web pages may show the old forms for up to 15 seconds (the open `/signup` page
  may still answer "invite required" until the snapshot refreshes). What a signup is accepted on
  is always the stored settings, read in its transaction.
- The console cannot see the web app's Google configuration. With password signup off and no
  Google on the web app, nobody can sign up, invites included; the web app logs a warning when its
  snapshot shows that combination.
- The setup link appears only in the log of the console instance that issued it. A lost link
  needs `arto-console setup-link`, or a console restart once the 24 hours are up. Treat early
  console logs as secret.
- Moving the existing admin to Google now invites the Google address as a member, accepts it
  on the web app, promotes it in the console, ports content and disables the old account.

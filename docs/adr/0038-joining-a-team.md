# 0038 Joining a team through an invitation

Status: accepted. Date: 2026-12-12. Amended by [0042](0042-teams.md): team invitations
are the only way to sign up besides `/setup` (open signup removed); a new account joins the
team instead of starting with a personal library. Amended by 0042: signing up through an
invitation uses it (the membership is added in the signup transaction).

## Context

[ADR 0037](0037-team-membership-and-invitations.md) adds email-bound team invitations that an
issuer copies and sends privately, but no page to use them. The person receiving one may have an
account (password or Google) or not, and signup may be closed. Joining must stay an explicit act
of the invited account and must not weaken Google subject linkage, sessions, signup invites or
set-password links.

## Decision

- **The link is `/join/{token}`** (deployed, `account`). `GET`/`HEAD` only look the invitation up:
  team, role, invited email and expiry, then the ways in when signed out, a confirm form for the
  invited account, switch account (`POST /logout` with `next`) for any other, or "already in" for
  a member. Nothing is used or granted by looking. With `[teams]` off the paths are not found.
- **Joining is `POST /join/{token}`** by a signed-in account (same-origin, as every account form):
  `identity.AcceptTeamInvite` uses the invitation and adds the membership in one transaction, then
  303 to `/join/done?team={id}`, which shows only the session user's own membership.
- **The token stays in the URL** of the join paths, login's `next` and the Google flow cookie, as
  signup invites do. Join pages are `no-store` and `noindex`; a failure logs the route pattern
  instead of the path; the token is never shown as text; the success page carries no token.
- **Referrer policy is `same-origin`**, as on every account page (amended 2026-12-12). The first
  version sent `no-referrer`, but browsers then send `Origin: null` on the confirm POST and the
  same-origin check refused every join. `same-origin` never sends the link to another site; the
  token can still reach this site's own requests (and a proxy's access log) as a `Referer`.
- **A team invitation admits signup.** `PasswordSignupInput.TeamInvite` and
  `SignupInput.TeamInvite` (Google) let a new account through the existing methods while open
  signup is off, for the invitation's normalized email only, under the same password-signup
  setting, Google verified-email and subject rules. The invitation is checked in the signup
  transaction but not used: the new account is signed in and confirms on the link, so a signup
  whose session fails can still sign in and retry. Until it confirms the account has only its
  personal library.
- **Google from the link** signs in a linked subject or, with no account, signs up through the
  invitation; an email never links an existing account (`ErrEmailTaken` points to log in).
- **Dead links say why** without naming the team: already accepted (`ErrTeamInviteUsed`), expired
  (`ErrTeamInviteExpired`), otherwise not valid (both wrap `ErrInviteInvalid`). A signed-in member
  following a used link is told they are in (`TeamInviteMembership`).

## Consequences

- `email_verified_at` is untouched by joining or by signup through a team invitation.
- Admin provisioning and team settings screens issue the same service tokens; the join flow does
  not depend on them.

# Security

## Report a problem

Report it privately through
[GitHub security advisories](https://github.com/flexdinesh/arto/security/advisories/new).
Please don't open a public issue.

Say what an attacker can do, how to reproduce it, and the output of
`arto version`. Use your own install, never someone else's server.

One person maintains arto. Expect a first reply within a week. We'll agree on when
to publish, and you'll be credited unless you'd rather not be.

## Supported versions

Only the latest release gets fixes.

## What to expect

[Security](site/src/pages/docs/security.mdx) says what arto protects and what it
doesn't. These are known and not bugs on their own:

- Anyone with an image's address can open it, whatever the page's visibility.
- A server admin can make a set-password link for any account, and so sign in as
  that person.
- Sign-in and app registration aren't limited until you turn on
  [`rate_limit`](site/src/pages/docs/config.mdx).

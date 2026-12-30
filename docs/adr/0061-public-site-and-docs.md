# 0061. Public website and docs

Status: accepted. Amends [ADR 0033](0033-agent-setup-with-skills-cli.md).

## Context

The repository is becoming public. The README had grown to a manual, user docs
and contributor notes shared the same pages, and the only landing page was the
signed-out `/` of every deployed instance, tied to app releases and `noindex`.

## Decision

- **A separate static site in `site/`.** Vocs builds the landing page and the
  user docs to plain files, hosted on Cloudflare. It has its own pnpm package and
  is never part of the binary, the image or their validation.
- **No domain in the repository.** `SITE_URL` in the host's build settings sets
  the public origin, and the route is set at the host. Examples use
  `arto.example.com`. The README links to the docs' source files and installs
  from the raw GitHub URL. Error messages keep naming files under `docs/`.
- **One page per fact.** User docs live in `site/src/pages/docs`: Start (2),
  Guides (6) and Reference (4). `docs/` keeps architecture, decisions and
  contributor and maintainer notes.
- **One full copy of the agent setup text.** `internal/agentsetup` stays the
  source. The site's `docs/agents` page repeats all of it and
  `TestDocsRepeatSetupText` fails when it drifts.
- **No landing page in the app.** Signed out, `/` on a deployed instance goes to
  `/login`, which links to the repository. The site says what arto is.
- **Plain docs.** They say which features need a server, name no invented users or
  numbers, and never claim to be the first or only tool of their kind.

## Consequences

- Text can change without an app release. The docs describe `main`, so a change
  to a command, setting or limit updates its page in the same pull request.
- `mise run site:build` checks links and types on the host. Required validation
  covers only the agent setup text.

## Alternatives

- **Serve the docs from the binary:** every instance would carry this project's
  marketing, and a typo would need a release. Rejected.
- **Keep Markdown in `docs/` only:** no search, navigation or landing page.

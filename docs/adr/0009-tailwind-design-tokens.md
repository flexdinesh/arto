# 0009. Design tokens and styles built with the Tailwind v4 standalone CLI

Status: accepted (supersedes the "no build step" part of ADR 0001).
[ADR 0055](0055-react-app.md) adds a separate React build using the same tokens.

## Context

The Lime Workbench design (DESIGN.md) lived in four hand-written stylesheets. Colour and spacing
were tokens, but type sizes, tracking, leading and durations were repeated literals (`0.8125rem`
alone appeared 37 times), and shared components were implemented more than once (breadcrumbs in
three stylesheets, status in three, flash and notice, empty states, item lists). Nothing stopped a
new rule from adding another literal or another copy.

## Decision

- Build one stylesheet, `internal/ui/static/css/app.css`, from sources in `internal/ui/css/` with
  the Tailwind v4 standalone CLI (a single binary; no Node, no npm, no bundler). The version is
  pinned in `mise.toml`, the Dockerfile and `scripts/ci/css.sh`; a test keeps them equal.
- The output is generated, gitignored and embedded by `internal/ui`. `mise run css` builds it;
  `dev`, `build`, `test` and `docker:build` depend on it; CI and the image build it themselves.
  A clean checkout fails `go test` with a message naming `mise run css` instead of serving
  pages without styles.
- Tokens come in three tiers in `tokens.css`: primitives (raw ramps, private to the file),
  semantic tokens in `@theme` (`--color-*`, `--text-*`, `--tracking-*`, `--leading-*`,
  `--spacing-1…8`, breakpoints) and component tokens (control heights, tap target, panel
  padding). `@theme` resets Tailwind's defaults, so only arto tokens produce utilities.
- Styles are layered: Tailwind's preflight and `base.css` (reset, prose, syntax colours) in
  `base`, shared and surface components in `components`, generated utilities in `utilities`.
- Templates may use utilities for layout and spacing; components stay named classes. No
  arbitrary values, `dark:` or opacity modifiers: the theme comes from `light-dark()` tokens.
- `internal/ui/design_test.go` enforces it: no literal colours, font sizes, tracking, leading or
  durations outside `tokens.css`; every `var()` is defined; every static template class exists
  in the built stylesheet.

## Consequences

- One build step for CSS, owned by mise; Go remains the only language in the repo.
- Docker builds download the pinned CLI (checksum verified) on the build platform.
- Utilities are generated only for classes that appear literally in templates; class names are
  never assembled from parts.
- Pages load one stylesheet; reading pages also carry the admin and account rules.

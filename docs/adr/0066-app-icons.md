# 0066. App icons per platform, and dev icons

Status: accepted. Date: 2027-01-02.

## Context

The mark was drawn on one sharp square everywhere. macOS, iOS and Android round icons
themselves; Windows, Linux launchers and browser tabs draw the file as it is, so there the square
stood out. The favicon was the bare mark in the system theme's colours: on a dark tab under a light
system its bowl disappeared. Nothing answered `/favicon.ico`, which feed readers and older
browsers ask for. Arto Dev had a yellow desktop icon, but a dev or staging server looked exactly
like the real one.

## Decision

- **One drawing, two palettes, a shape per platform** (`internal/appicon`). A full-bleed square
  where the platform masks it: macOS `.icns`, apple-touch, maskable. A rounded tile (7 of 32
  units) where it does not: favicon and manifest `any` icons. The same tile inside a margin (26 of
  32 units) for Linux launchers. A plain silhouette for the badge and Android's themed icons.
- **The macOS icon stays square.** macOS 26 and later round it at every size. An icon that arrives
  rounded, on Apple's older grid, gets a grey plate at 16 and 32px. Before 26 the Dock shows the
  square. An icon right on both needs Apple's `actool` at build time, which release builds on Linux
  do not have.
- **The favicon is the app icon**, with its own ground, so it reads on any tab. The mark is half the
  tile's height, which lands on whole pixels at 16 and 32px. `/favicon.ico` holds 16, 32 and 48px.
- **Dev is yellow, with no label or stripes:** those do not survive 16px. `arto-dev` builds always
  use it. A deployed site opts in with `[site] icon = "dev"`, and `mise run dev` does. It is a
  setting, not a guess from the version, because images people build themselves also report `dev`.
  It changes the favicon, the manifest, notifications and the mark in the app.
- **Interface icons have five sizes:** 12, 14, 16, 20 and 24px, as tokens (`--icon-xs` to
  `--icon-xl`). There were eight, some a pixel apart.

## Consequences

- Installed web apps keep their old icon until the browser refreshes it. On iOS that means adding
  the app to the home screen again.
- The website is a static build and keeps copies of the favicon and apple-touch icon. A test
  compares them with the renderer and can rewrite them.

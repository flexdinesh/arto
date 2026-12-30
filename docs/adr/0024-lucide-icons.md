# 0024. Lucide icons

Status: superseded by [ADR 0045](0045-arto-icons.md). Amended the icon notes in [ADR 0009](0009-tailwind-design-tokens.md)'s design system.

## Context

The interface drew 49 icons by hand: 16-unit paths with a 1.5 stroke, square
caps and mitred joins in `internal/ui/icons.go`. Each new icon was drawn from
scratch, some glyphs read poorly at 14px, and several meanings were stretched
(an external-link arrow for Connected apps, one panel glyph for both the rail
and the details panel). Pages are server-rendered with no Node or bundler, so
an icon library has to arrive as files.

## Decision

Use stock [Lucide](https://lucide.dev) icons, vendored from the `lucide-static`
npm package (ISC):

- Only the icons the interface uses live in `internal/ui/icons/lucide`,
  unmodified, with the licence and a `VERSION.txt` naming the tarball and its
  integrity. `scripts/lucide-sync.sh VERSION [ICON...]` resyncs the set and
  adds icons after checking the registry's sha512.
- `internal/ui` embeds the files and parses each once. Templates call icons by
  their Lucide name (`{{icon "trash-2"}}`); there is no alias layer.
- `.icon` draws Lucide's own geometry: a 24-unit grid, a 2 stroke, round caps
  and joins. Colour is `currentColor` from the ink text tokens. These round
  strokes are the one exception to the Square Rule.
- Lucide has no brand marks. The Google sign-in button carries Google's own
  multicolour G from `internal/ui/icons/brand`, drawn with its fills
  (`.icon--brand`).
- Scripts that inject icons copy the registry's markup; a test keeps them equal.
  Another test fails when a vendored icon is no longer used.

## Consequences

- New icons are a sync away, and their meanings come from a shared vocabulary.
- Strokes are 1.33px at 1rem, a little lighter than the hand-drawn 1.5px.
- Upgrading Lucide is one script run. Renamed icons fail the sync, and missing
  ones fail template rendering and tests.

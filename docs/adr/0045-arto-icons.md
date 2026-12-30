# 0045. arto icons and sheet format marks

Status: superseded by [ADR 0046](0046-reading-room.md) (supersedes [ADR 0024](0024-lucide-icons.md))

## Context

Stock Lucide icons were the one rounded thing in a square frame: round caps,
round joins and corner radii beside 0px controls. The artifact format marks
grew to ten formats with mixed metaphors and weights. A folded sheet held a
boxed mono code (PAGE, MD, JSON) that was cramped at 2rem, five formats shared
one grey, and TXT and Log shared a glyph, so formats were hard to tell apart at
a glance.

## Decision

- **Format marks** (`ui-format`). One family: an ink sheet (the `text-3`
  outline and folded corner) with a band across its top in the format's hue,
  and a glyph centred on it. Each format has its own glyph and its own hue
  (`--color-format-*`, 700 step on light, 300 step on dark, 4.5:1 or better on
  `surface` and `surface-2`). Glyphs are drawn on a 16-unit grid with a 1.5
  stroke, square caps, miter joins and at most one tinted part. The sheet
  carries no text. Below 24px (Recent, search, Details, chips, badges over
  images) the glyph stands alone in the same hue. The format name stays
  visible beside the mark or as its screen-reader label, so hue never carries
  the meaning alone.
- **Interface icons.** arto draws its own line icons in `internal/ui/icons/arto`:
  a 24-unit grid, a 1.75 stroke, square caps, miter joins and no corner radii.
  A circle appears only where the thing is round (a lens, a head, a clock, the
  sun). Icons keep the names templates already call (`{{icon "trash-2"}}`), so
  there is no alias layer. `TestIconsAreSquare` rejects round caps, round
  joins and `rx`/`ry`. Markdown alert icons are byte-for-byte copies of the
  matching UI icons. Brand marks stay in `icons/brand` with their own fills.
- Lucide, its licence notice and `scripts/lucide-sync.sh` are removed.

## Consequences

- Icons follow the Square Rule with no exception, and format marks and chrome
  share one drawing language.
- A new icon is drawn by hand on the grid; there is no sync script.
- Ten hues share the screen. The ink sheet keeps the colour to a thin band and
  the glyph. CSV green and Log amber sit near the ok and need state tones;
  state chips lead with a square marker and format marks with a glyph, so the
  two stay distinct.
- Changing the alert icons changed rendered markdown, so `markdown.Version`
  moved to 11 and stored posts re-render on startup.

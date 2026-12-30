# 0047. Graphite neutrals and one type scale

Status: accepted (amends the colours and scale of [ADR 0046](0046-reading-room.md))

## Context

The rail set 12 to 14px text beside 16px library titles, so one side of the
screen read small and the other large. The stylesheet had 19 raw sizes, some
half a pixel apart, and 22 font weights. Green-tinted surfaces competed with
the format marks' own hues.

## Decision

- Every surface reads one ladder of size tokens and four weights. The design
  lint rejects a literal weight, as it does a literal size. Library-only and
  rail-only sizes and colours are gone.
- Neutrals are graphite with mint as the one accent. The dark ground is
  `#202226`: clearly above black, short of a blue-grey editor theme. The rail
  sits one step below the page in both themes. Code panels share the neutrals.
- The app icon and link preview cards keep their own colours.
- Artifact rows show grouped digits and rounded sizes. Link previews and
  Details keep exact values.
- The contents column stays in the source view, so Preview and Source share
  one layout.

## Consequences

Authored sections and kit artifacts read the same tokens, so published ones
take the new neutrals. `--text-meta`, `--text-subtitle` and `--text-stat`
stay as aliases for them.

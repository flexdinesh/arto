# 0046. Reading room library and duotone format marks

Status: accepted (supersedes [ADR 0045](0045-arto-icons.md))

## Context

Readers scanning Artifacts need the title and format first, then access and
publication state. The sheet border and fold took space from the identifying
symbol at small sizes. The table also put several bordered labels beside
each title, repeating the same shapes down the page.

## Decision

- Render a list or grid of title links. Both views use one entry partial
  with a visible format name, metric, author when relevant, update time and
  labelled state. Local mode continues to omit sharing. Keep sorting and
  layout in the header and preserve the current query in their links.
- Use the Reading room scale and four-pixel rhythm in [DESIGN.md](../../DESIGN.md).
  Rows grow with their contents. Narrow screens stack the details. Shared
  navigation uses a deep green rail or top bar and keeps the arto wordmark.
- Give each format a distinct duotone pictogram on a 24-unit grid. Use the
  same drawing at every size. Supply a text alternative wherever the format
  name is absent, including Recent. Hide decorative copies from assistive
  technology.
- Draw interface icons on the same grid with a 1.8-unit stroke, round caps
  and round joins. Keep the named registry and separate brand marks. Keep
  Markdown alerts in sync with their corresponding interface icons.

## Consequences

The larger titles and spacing fit fewer rows in a viewport. Full titles stay
readable without opening the artifact. Changing alert SVGs advances
`markdown.Version` to 12, so startup refreshes stale rendered Markdown.

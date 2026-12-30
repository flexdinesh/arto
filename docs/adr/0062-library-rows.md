# 0062. Library rows instead of a grid

Status: accepted. Amends [ADR 0022](0022-app-navigation.md),
[ADR 0035](0035-markdown-artifacts.md) and [ADR 0059](0059-mobile-tabs-and-sheets.md).

## Update

[ADR 0063](0063-two-line-rows.md) drops the columns of Compact: every row has its
facts under the title and leads with a 44px format tile again.

## Context

The library offered a list and a grid of tiles. Few artifacts have a picture, so
most tiles were text cards of uneven height beside a few previews. On phones the
grid became one tall card per row. On tablets it held two columns of cut titles.
Titles are what people scan for, and a grid scatters them.

## Decision

- **One artifact per row at every width.** The reader switches between two
  layouts. Compact is the default: format mark and title, with format, measure
  and age in columns from 46rem of library width and on a second line below it.
  Preview adds a picture of one fixed size, plus the summary from 46rem.
- **Collections and Series use the same rows.** Their picture shows the format
  marks of the first three artifacts. Media keeps its image grid, because there
  the images are the content.
- **The layout belongs to the browser, not the address.** It is kept in
  `localStorage` for the library, Collections and Series together. An old
  `?view=grid` link opens Preview and changes nothing saved.
- **A picture is the artifact itself or a drawn stand-in.** The cover, the image
  or the Mermaid diagram is shown when there is one. Everything else gets a
  sketch of its format, drawn in the browser from the id. The server renders no
  picture of Markdown text, HTML or designs. A picture that cannot load gives
  way to the sketch.
- **Lists read metadata only.** The library API loads no source bodies in either
  layout.

## Consequences

- `/_/thumbs/{id}.md.png` and its renderer are gone. Mermaid and image
  thumbnails keep their access checks.
- A shared library link opens in the layout its reader chose.
- A sketch says which format to expect, not what the artifact looks like. A
  cover remains the way to give one a picture.

## Alternatives

- **A better grid:** needs a real picture for every artifact. Screenshots of
  HTML and designs mean running authored code on the server. Rejected.
- **Only compact rows:** loses covers and images, which some people recognize
  faster than titles. Rejected.

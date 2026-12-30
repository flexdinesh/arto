# 0049. Source opens over the artifact, for everyone who can open it

Status: accepted (extends [ADR 0035](0035-markdown-artifacts.md) and
[ADR 0044](0044-file-artifacts.md))

## Context

Artifact pages carried a Preview/Source switch, and each file format added its
own frame, filename row, Download button and toolbar. Reading source is rare,
yet it had the most prominent control on the page. Access differed by format
too: any reader could see a Markdown or Mermaid file's source, and only the
author a page's, deck's or HTML artifact's.

## Decision

- The artifact page shows only the artifact. View source, Copy file and
  Download are in its menu.
- Whoever can open an artifact can view, copy and download its source: the
  author, members of its team, and anyone with a shared link, signed in or
  not. Editing, revisions, diffs and Delete keep their rules. Private
  artifacts and drafts stay the author's.
- `?view=source` is a page of its own and `/_/source/{id}` the download of the
  text formats. Both read through `web.readablePost` on every request, so
  losing the artifact loses its source. Stored files keep `/_/files/`.
- `js/source-viewer.js` shows that page's viewer in a dialog over the
  artifact, through the code the media viewer uses (`js/viewer.js`). It adds
  one history entry. Without JavaScript the link opens the page.
- Earlier addresses still work: `?view=html`, `json_view=original`,
  `csv_view=source`, `/_/md/{id}` and `/_/mmd/{id}`.
- `markdown.SourceLines` colours source when it is read, with a size limit and
  a time budget, since a lexer's time is not bounded by its input's size. Over
  either, lines are plain.
- File tools share one row: facts, main tools, Find, then a More menu.

## Consequences

- HTML comments in a page, deck or HTML artifact, which never render, can be
  read by everyone with the link, including links shared before this change.
  The agent guide says so.
- Changing status, visibility or metadata returns to the artifact, not to its
  source.

## Alternatives

- Keep the switch but restyle it, or put the two views side by side: source
  stays a main control. Rejected.
- Source only for authors: readers could already see a file's, and agents read
  a teammate's source over MCP. Rejected.

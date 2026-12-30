# 0043 Artifact metadata and validation

Status: Accepted

Extends [0018 Link previews](0018-link-previews.md), [0035 Markdown artifacts](0035-markdown-artifacts.md) and [0042 Teams](0042-teams.md).

## Stored titles and optional metadata

All domain creates, including transactional creates, store a single-line title
of at most 200 Unicode code points. Trim and collapse whitespace. Choose the
first usable input in this order:

1. Explicit nonblank title.
2. Leading H1 on a Page, Markdown document, or first non-empty slide.
3. Title text from a direct title element in the parsed HTML document head.
4. A safe client basename supplied as `filename`, including its extension.

A selected title over the limit fails with an actionable error. An explicit
title can override inference. The CLI sends only a basename from a named file
(the HTML document for HTML). For stdin, supply a title or filename when the
document cannot supply a title. No free-text, URL, path or payload inference.
The filename is a creation/preflight hint for these formats. Markdown and
Mermaid downloads keep the existing slug and extension.

Omitting title or sending null on update keeps the stored title, including
after replacing a Markdown H1 that matched it. This supersedes Markdown
auto-follow. An explicit blank update fails. Authored H1 and HTML remain
untouched. A reader shows a matching leading H1 once. The existing slug rules
apply: use a nonblank normalized explicit slug, regenerate on clearing the
slug or changing the title, and regenerate on a body replacement for legacy
untitled posts. The stable ID still resolves previous URLs.

Trim optional summaries to their entered text and enforce 300 Unicode code
points. An empty string clears summary, cover or canonical URL. There is no
generated stored summary or required preview field. Cover accepts HTTP(S)
URLs and `/media/…` paths. Canonical accepts absolute HTTP(S) URLs. Slugs
retain lowercase ASCII normalization and the 80-character limit.

The author's Details editor saves all five fields through one version-checked
update. Title edits in that form preserve the current slug. An edited slug
uses the shared normalizer, and an intentionally emptied field regenerates
the address. An unchanged normalized submission keeps the current revision.
On conflict, the form shows the current title and version, reuses current
values for untouched fields and lets the author review before retrying.

Revisions capture the slug, cover and canonical URL for comparison. On upgrade,
only the current revision can recover those values from the live post. Older
revisions still compare title, summary, audience, format and source.

## Projection and compatibility

Create, update, get and list share flat metadata for ID, stored title,
`display_title`, summary, format, slug, author display name, `mine`, persona,
status, effective visibility, version, timestamps, cover and canonical URL.
`published_at` is the first publication and is absent until it occurs.
Adapters preserve existing URL policies, including no reading URL for a hosted
draft and a desktop link for either local status. `admin_url` remains on get
and writes and uses the existing artifact route. Access and owner controls
are checked for its actual viewer. Team scoping and other omissions remain.

Legacy blanks and historical revisions require no backfill or new snapshots.
Legacy edits that omit title can keep the blank. `display_title` uses stored
title, then normalized summary or meaningful running text capped at 200
characters, then `Untitled <format>`. Running text reads a bounded rendered
excerpt, excluding code and diagrams. [ADR 0018](0018-link-previews.md) uses
that display title and the primary metric for link previews. The display
title never becomes the stored title.

Use one primary `metric` with `kind` and `value` for scalar quantities. Image
dimensions use width and height. Display measured zero as zero. Omit missing
metrics without substituting reading time or a guess. File properties such
as original basename, MIME and byte size belong to a separate descriptor.

| Format | Metric kind | Measurement |
| --- | --- | --- |
| Page | `words` | Rendered words |
| Markdown | `words` | Rendered words |
| Mermaid | `lines` | Source lines, normalizing CRLF and ignoring trailing newlines |
| Slides | `slides` | Rendered non-empty slides |
| HTML | `source_bytes` | UTF-8 document bytes, excluding the explanation |
| TXT | `lines` | Text source lines |
| Log | `lines` | Snapshot source lines, independent of viewer filters |
| CSV | `rows` | Data rows after the header |
| JSON | `source_bytes` | Original UTF-8 document bytes |
| Image | `dimensions` | Verified width and height in pixels |

Preserve existing word and reading fields for compatibility. Data formats
have no reading time. Lists project bounded values, compute HTML byte length
in SQL and do not load the full HTML document or issue per-artifact queries.

## Validation

MCP, stdio, local CLI and hosted CLI use the same validators. Check saves
nothing. The `validation` result reports validity, format, effective title
and origin (`explicit`, `heading`, `html_title` or `filename`), primary metric,
verified fields and up to 20 actionable findings with available positions,
total count and truncation. Submitted source and local paths stay out of
diagnostics. Existing check and write result fields remain available.

Create and update include a receipt with ID and version after commit.
A source replacement or format switch reports `checked`. Partial HTML edits
verify only the replaced source fields. An identical resubmission reports `unchanged`, and an update without source or a format
change reports `metadata_only`. The latter two retain source metrics without
a fresh content check. Validation errors and version conflicts write
nothing and return no success receipt.

## Global search

| Format | Indexed body text |
| --- | --- |
| Page | Rendered searchable text |
| Markdown | Rendered searchable text |
| Mermaid | Visible labels |
| Slides | Rendered slide text |
| HTML | Rendered Markdown explanation |
| TXT, log, CSV, JSON, image | None |

The five file formats index title, summary, persona handle and name, and safe
filename only. Payload text, headers, keys, values, OCR and EXIF stay out of
indexing, ranking and snippets. Viewer find scans the opened file independently
of library search. Future formats default to no body indexing. Maintain
SQLite FTS5 and Postgres tsvector parity on replacement, rename and deletion.
Hydration rechecks reader eligibility. Crawler noindex remains in force.

## Rollout

The original five formats shipped these rules. [ADR 0044](0044-file-artifacts.md)
adds file storage, transfer and the five file formats.
Clients creating formerly untitled
artifacts must supply a title or deterministic hint. To rename on body
replacement, pass the new title explicitly. This slice needs no schema upgrade.

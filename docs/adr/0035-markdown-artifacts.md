# 0035 Markdown artifacts

Status: accepted. Date: 2026-12-10.

## Context

Agents produce Markdown files such as runbooks, specifications and notes. Readers need to
view the rendered document and retain its original source. Agents need line-level feedback
when an artifact uses syntax or destinations the renderer cannot preserve.

## Decision

- Add the `markdown` format to posts and revisions on both storage engines. It uses the same
  body, slug, search, revisions, and visibility as other artifacts.
- Render GitHub-flavored Markdown with footnotes, syntax highlighting, Mermaid and a flat YAML
  front matter map. Display front matter as document properties. `arto-*` fences render as
  code with a warning. A leading H1 supplies a missing artifact title and stays in its authored
  position in Preview. GitHub alerts work in all Markdown bodies. Heading links work in Page and
  Markdown artifacts; slides link through their outline.
- Reuse rendering and validation for create, update, MCP `check_post` and `arto artifact check`.
  Markdown errors reject document writes. Other formats retain the existing validation rules
  and report new diagnostics as warnings.
- The artifact page opens on the file panel. Preview and Source are server-rendered views,
  and Source wraps long lines at the panel edge. Artifact summary and byline live in Details.
  Download and Copy use
  the original Markdown. Readers who can open a published unlisted document can read and
  download its source. Source access follows the same authorization as the artifact page.
- Protected grid thumbnails can depict the first blocks of the document. The link card
  uses the shared title and format metric under [ADR 0018](0018-link-previews.md#update-2026-12-17--shared-artifact-metadata).

## Update

[ADR 0043](0043-artifact-metadata.md) requires a title on every create and keeps
the stored title when replacing Markdown unless the caller supplies a new one.

[ADR 0062](0062-library-rows.md) removes the thumbnail of the document's first
blocks. Library previews show the cover or a sketch.

## Consequences

- SQLite rebuilds the two format-constrained tables during upgrade. It preserves row IDs,
  revisions, the sequence high-water mark and the search index.
- The renderer version bump refreshes stored previews and searchable text on startup.
- The published posting guide describes supported syntax and how to fix reported findings.

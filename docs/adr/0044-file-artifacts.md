# 0044 Immutable file artifacts

Status: Accepted

Extends [0043 Artifact metadata and validation](0043-artifact-metadata.md),
[0035 Markdown artifacts](0035-markdown-artifacts.md),
[0042 Teams](0042-teams.md) and
[0029 Two stateful dependencies](0029-two-stateful-dependencies.md).

## Scope and activation

Five formats join the existing artifact model. Personas, statuses, visibility
defaults, first-publish notifications, links, author history, ownership and
team-admin deletion follow posts. Each format is activated explicitly in code
when its validator, viewer, permissions, download, revisions, library and
agent transports ship together. Schema support alone adds no routes, choices,
filters, counts or tool schemas. There is no installation switch.

| Stored format | Maximum original bytes | Primary metric |
| --- | ---: | --- |
| `txt` | 26,214,400 (25 MiB), UTF-8 | Source lines |
| `log` | 26,214,400 (25 MiB), UTF-8 | Snapshot lines |
| `csv` | 26,214,400 (25 MiB), UTF-8 | Data rows after the header |
| `json` | 26,214,400 (25 MiB), UTF-8 | Source bytes |
| `image` | 5,242,880 (5 MiB) | Verified dimensions |

Delivery order is migration and private persistence, internal resumable
transfer and shared validation, TXT with protected reads and agent commands
(after owner metadata editing and the shared library presentation), log, JSON,
CSV, image, then ten-format integration verification. Each later worktree
starts from merged main. Format-specific validators and derived assets ship
with their owning slices. Standalone images use this storage and existing
pure image helpers. Embedded media, `/media/` and `upload_image` retain their
own contracts.

## Persistence and revisions

Migration `0014_artifact_files` extends both format checks in each engine.
SQLite uses the Mermaid table-rebuild pattern. It preserves rowids, the post
sequence high-water mark, FTS rows, triggers, indexes, foreign keys and revision
audience snapshots. Postgres keeps the rows and index in place. Both keep
legacy source unchanged.

Migration `0015_revision_metadata` adds slug, cover and canonical URL to
these same revision rows. The shared snapshot records the current file
descriptor reference and the metadata together.

`posts` owns the SQL and authorization. The existing `blob.Store` owns bytes.
`backends` selects the existing store for both application modes. File source
bytes belong exclusively to private original, index and preview prefixes under
`artifact-files/`. Random storage keys have one lifetime and are never reused,
including for identical files. The original is byte-for-byte immutable. The
descriptor holds byte size, SHA-256, MIME, download name, validation version,
bounded metrics and optional derived keys. Image previews use the same key
reservation and reference rules as originals. `posts` and `post_revisions` reference a descriptor of their own post
and format with deferred foreign keys. All sources cascade with their post.

The current descriptor is copied into the revision in the post transaction.
Metadata and status changes share it. A replacement always gets a new
descriptor, including resubmission of identical bytes. A supplied basename is
stored with that source. Otherwise the write derives and freezes its name
from the committed slug and verified media type. Title or slug changes keep
the descriptor and its historical download name. Supplied names are basenames
only. The format validator verifies extension agreement where applicable.
Stored titles, editing, optional summary, cover, canonical URL and slug follow
ADR 0043. A generated OG fallback uses the title, format and primary metric
without inspecting the original.

`posts.CreateFile` accepts common create metadata and a `ValidatedFile`
(receipt and exact byte stream from a trusted format validator).
`posts.UpdateFile` requires the current version and accepts the same-format
replacement or a nil source for metadata-only edits. It also covers explicit
status and visibility changes. The baseline validates descriptor bounds and
matches the bytes to the receipt's size and digest. Format validators supply
encoding, MIME and format-specific semantic checks before production activation.

Validate and check current membership, authorship and version before blob I/O
as applicable. Reserve the random key in SQL, put bytes outside the retryable
transaction, then recheck access and version inside `store.Tx`. The transaction
consumes the live reservation, attaches the descriptor and commits the current
post, revision, scope, publication, index and notification together. A retry
reuses the same put. A failed put or commit leaves no artifact change or
success receipt. Publication behaves as for legacy posts.

## Access and search

`posts.OpenFile` takes actor, post ID and current version.
`posts.OpenFileRevision` takes the same identifiers and requires current
authorship. Each resolves its descriptor in the scoped SQL before file access.
No reader accepts a storage key. A replacement or metadata/status version bump
invalidates a previously pinned current-file request. Readers can reopen the
new version if still eligible. Author history resolves its exact descriptor.
A missing blob after authorization returns a distinct unavailable error.
Storage and stream failures omit object identifiers and provider details.
Private file operations suppress driver spans to prevent raw provider errors
from reaching the trace exporter.

Current web reads use `web.readablePost` and recheck access for every
source, download, range, derivative, focus and thumbnail request. Published
link URLs follow the existing link policy and stay readable by URL when the
author leaves the team. Public fallback rejects a disabled author. Team
membership checks continue to follow ADR 0042, including when the author is
disabled. Agents use actor-scoped SQL and have no public fallback. Local reads
remain private. History remains author-only. Administrators keep their existing
aggregate views and deletion rights. Keep crawler noindex, use attachment
disposition for original downloads, and keep originals and derived content
out of persistent browser caches.

Library search on these formats indexes title, summary, persona handle and
name, and the safe filename. Payload text, headers, keys, values, OCR and
EXIF stay out of SQLite FTS5, Postgres tsvector and snippets. Page, Markdown
and Slides index rendered searchable text, Mermaid indexes visible labels,
and HTML indexes only its rendered Markdown explanation. Future formats
default to no body indexing. Rename, replacement and deletion update the
same existing indexes transactionally. Hydration rechecks scope. Viewer
find operates on the opened file across its full data and is independent
of library search. Lists and status changes perform no blob reads, and
startup rerender sees only the five legacy body formats.

## Agent surface

One `agentops` contract serves HTTP MCP, stdio, local CLI and hosted CLI. Keep
`check_artifact`, `create_artifact`, `update_artifact`, `get_artifact` and
`list_artifacts`. For an activated file format, check, create and replacement
accept a `file` object with optional safe `name` and exactly one source:

- `text` for UTF-8 file formats or `data_base64` for exact bytes, capped at 256 KiB
  (262,144 bytes) decoded per inline submission.
- `upload_id` to reference an explicit, complete, scoped staged upload.

Server paths and URL fetches are excluded. File source is mutually exclusive
with `body_markdown` and `artifact_html`. Omit the legacy `filename` field for file formats. Existing formats retain required-body
and legacy format-switch rules. File replacement is same-format only. File
writes to existing artifacts require `expected_version`. An explicit title
wins over a title inferred from the supplied basename. The saved title is
retained on replacement unless edited. Summary is optional.

Use the same validator for check and save. Check leaves no post, permanent
file, revision, job or event. Separate staging may precede it. A compact
validation receipt carries validity, format, byte count, SHA-256, format
stats, warnings, total findings and truncation. Errors carry actionable
codes, available locations and fixes. Cap findings at 20 and diagnostics
at 16 KiB. Source contents, storage keys and presigned URLs stay out of
diagnostics, logs and traces. Keep upload progress, validation, version
conflict and committed success distinct. Commit receipts carry ID and version.

Source is never implicit in lists, get, check, create or update. Explicit
`read_artifact_file(id, version, offset, limit)` is bounded and version-pinned.
The transfer slice owns begin, chunk, abort, verification, expiry,
cross-replica resume and atomic consume/replay. Temporary staged parts use
their own namespace and expiry policy. The original-file lease is internal
to permanent attachment.

The internal `agentops` transfer methods return the opaque upload ID, expiry,
256 KiB decoded chunk size and next expected byte. Send full chunks except
the last and use standard padded base64. An identical retry at a confirmed
offset reports current progress. An offset conflict reports the byte to
resume from. An empty TXT or Log upload is complete at creation. Each actor can have
four incomplete uploads with a one-hour absolute lifetime. Membership and
ownership are checked before disclosing upload state, including replay.

A successful staged write returns a compact ID, version and validation
receipt. The same write can replay it for 15 minutes without another post,
revision or publication. A different write against a consumed ID needs a new
upload. Check can be repeated before saving. Offset conflicts, invalid input,
version conflicts and retryable storage failures have distinct outcomes. The
TXT and Log validators stream UTF-8 without normalizing bytes and report a byte
offset for invalid UTF-8 or NUL. A leading BOM is preserved and excluded from
logical line counts. CR, LF and CRLF terminate lines without a phantom final
line.

Staging is temporary. SQL and the existing durable blob store let another
replica resume with the same ID and confirmed offset. Memory blobs remain
process-local. Expired and aborted transfers stop accepting writes
immediately. An hourly sweep reclaims unreferenced staging blobs after a
two-hour interruption grace, including on installations that retain
permanent sources for SQLite upgrade snapshots. Staging is disposable across
backup and restore.

## Log snapshots

Log uses TXT's original bytes, line boundaries, checkpoints, protected
version-pinned reads and CLI and MCP file contract. It adds one severity per
original line and persists counts with the immutable source descriptor used
by the revision. Sparse blocks hold 16,384 original lines in 8 KiB each,
with four bits per line. Missing blocks represent Unknown. Workers read at
most 16 level blocks (128 KiB) at a time, along with the existing 256 KiB source
chunks and a small results window.

Classification checks top-level string `level` or `severity` in JSON, or a
bounded leading text severity. The text form allows a leading ISO date-time
or clock timestamp, with optional brackets around the timestamp or level.
WARNING, ERR and CRITICAL map to WARN, ERROR and FATAL. Invalid or conflicting
levels and unclassified continuations count as Unknown. Receipts have
`stats.lines`, `stats.level_counts` and one advisory if any line is Unknown.
Count keys are `unknown`, `trace`, `debug`, `info`, `warn`, `error` and `fatal`.

## JSON files

JSON validation accepts one RFC 8259 value with at most 256 containers on a
path. It rejects repeated decoded object names and unpaired surrogate escapes.
A single leading UTF-8 BOM is excluded from parsing with an advisory. The
original, including BOM and surrounding whitespace, stays byte-for-byte intact.
Validation findings carry byte offsets and line and column. Diagnostic pointers
omit paths that would expose object names.

Migration `0019_json_index` adds root type, maximum depth, container count and
bounded source spans to each immutable descriptor. The metadata contains no
key text or values. The server uses those spans for the first Tree page. A
dedicated worker reads protected ranges for lazy branches, document-wide
literal Find, RFC 6901 pointers, and whitespace-preserving token transforms.
See [JSON artifacts](../json-files.md) for byte and memory budgets.

## CSV sheets

CSV is a versioned UTF-8 source with a saved first-record header choice.
Validation counts logical records, data rows, maximum columns, ragged records
and formula-like cells without changing the original. It stores sparse
parser checkpoints without cell values. Sheet pages bounded row and column
windows, with a temporary header switch. Dedicated worker operations keep
original record coordinates across whole-file filtering, sorting and
selection. Source, download and history reuse the protected versioned file
routes. See [CSV sheets](../csv-files.md).

## Standalone images

Image artifacts accept a validated PNG, JPEG, GIF, WebP or self-contained SVG
with a required accessibility description. Callers supply top-level
`alt_text` on check and create. The author can edit the description or replace
the file with the current version. `0021_standalone_images` stores the description
in the artifact and its revision, and verified animation facts and derived
asset references with the immutable source. The validation receipt reports
MIME, dimensions, animation state and raster frame count when available. It
advises that the unchanged original can contain location or device metadata.

Source inspection derives MIME from validated bytes. The basename's extension
must agree with the verified format. Parsers enforce byte, dimension and
animation limits. Original bytes use random private keys and are served as
attachments after authorization. The browser renders canonical derived images
through protected routes under the same version and visibility checks. Image
thumbnails and previews start static. Animated playback is opt-in. Neither the
original's metadata nor extracted image content is indexed. These controls
follow the [OWASP File Upload Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/File_Upload_Cheat_Sheet.html)
guidance on file type and extension validation, generated storage names,
size bounds, and authorization. See [Standalone image artifacts](../image-files.md).

## Viewer and owner controls

Use the existing reader and focus layout, shared format marks, Details and
revision navigation in `DESIGN.md`. Keep the file central. A compact file
toolbar gives the name, relevant metric, Download original and the actions
needed for that format. Editing optional metadata stays in author Details.
Once the format is active, its Details form uses the common version-checked
`posts.Update` path. It reuses the saved file descriptor without opening
the source. Source replacements still use `posts.UpdateFile`.
Viewer actions change the open view only. Keep reading and paging usable
with server-rendered controls and enhance with small self-hosted modules.
Show progress and cancellation for long operations, plain empty and no-match
states, a retry for a transient failure, and a clear reload action for a stale
version. Distinguish a missing original from an empty one.

Use keyboard and touch controls with visible focus, screen-reader semantics,
200% zoom, reduced motion, light and dark themes, and phone through desktop
layouts. Handle long names and wide data without silent clipping. Use
content-type-specific views and synthetic catalog examples when each format
ships. No original bytes belong in link cards, thumbnails or notifications.

## Cleanup, backups and rollback

The hourly River sweep reclaims only valid random keys under the three file
prefixes. Direct deletes, team removal with private-content deletion, and
database cascades leave the same collectible state. Sweep checks keys older
than 24 hours, expires abandoned reservations and checks current references
before deletion. A single database query observes either a live reservation
or an attached descriptor. A writer that loses its reservation cannot attach
the key. A retry allocates a new key if a previous put cannot be committed.
Published SQLite upgrade snapshots retain permanent bytes on durable storage,
including failed puts, until the operator removes the snapshots. The sweep
does not touch media or future staging prefixes.

Back up the database and durable blob store as a pair with writes and cleanup
quiesced, or use storage versions capable of restoring the same point in
time. SQLite upgrade snapshots include descriptors and references and depend
on retaining the underlying blobs. Postgres operators must retain the matched
file backup themselves. Memory storage is temporary and process-local. A
restart or another replica can see metadata with unavailable originals.
Database backups retain that metadata but cannot recover lost memory bytes.

For rollback stop every replica and its jobs, keep the durable file namespace,
and restore a compatible pre-upgrade database and its matched bytes before
starting the older binary. SQLite snapshots can reuse the retained durable
files. Verify restored originals before restarting cleanup or discarding
recovery copies. A schema guard prevents using an older binary with migration
0014 applied. Later artifacts and revisions remain in the newer recovery copy.

Activate reads and writes after every serving binary supports all ten formats.
Drain old replicas before the migration, then check the new fleet's readiness
before exposing it to readers and agents. See the [operator procedure](../storage.md#upgrade-a-deployment).

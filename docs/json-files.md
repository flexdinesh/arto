# JSON artifacts

Save one complete JSON value, including a scalar root. Arto accepts JSON
whitespace and preserves number spelling, key order, string escapes and every
original byte. A single leading UTF-8 BOM is retained in Original and reported
as an advisory. It is skipped by the JSON view, Formatted and Minified. Files can contain
up to 25 MiB of valid UTF-8 without NUL.

Validation follows [RFC 8259](https://datatracker.ietf.org/doc/rfc8259/) with
unique decoded member names per object, paired surrogate escapes and a maximum
of 256 nested containers. Trailing data and nonstandard syntax are rejected.
Findings point to a zero-based byte offset and one-based line and column. A
pointer is included when its components can be reported without echoing keys.
The receipt records byte count, SHA-256, `stats.root_type`, `stats.max_depth`
and `stats.top_level_count` for arrays and objects. Scalars have depth zero.

## Save and retrieve

```sh
arto artifact check --format json --file results.json --json
arto artifact create --persona personal --format json --file results.json --status draft --json
arto artifact get --id "$id" --output downloaded.json --json
```

Use the committed ID and version for subsequent operations. A replacement uses
`arto artifact update --id "$id" --expected-version "$version" --file revised.json --json`.
Metadata-only edits keep the immutable source. The download name comes from a
safe supplied basename or from the committed slug plus `.json`.

MCP check, create and update accept `file.name` and exactly one of `file.text`,
`file.data_base64` or `file.upload_id`. Inline inputs are limited to 256 KiB.
For larger inputs, use the shared [staged upload and read protocol](text-files.md).
CLI stages those inputs automatically. To retrieve exact bytes via MCP, call
`read_artifact_file` with the ID, explicit version and offset. Ordinary results
carry only metadata and, for check and file writes, the validation receipt.

## Read and find

The artifact page shows the file as JSON, two spaces per nesting level, with its
own keys, order, number spelling and escapes. Objects and arrays fold in place:
click the line or its arrow. A folded one shows `{…}` or `[…]` and how many keys
or items it holds. Files up to 1 MiB open expanded, up to 2,000 values below the
root's own children; the rest starts folded. A larger file opens with its first
level showing and reads a branch when it is opened. Lists show 200 children at a
time, and Show more adds the next ones below. Named objects and arrays stay
under the toolbar while their contents scroll.

Use the arrow keys to move among lines and to fold or open a branch. Expand all
opens everything loaded, then changes to Collapse all. Find matches
literal, case-sensitive text within decoded keys and strings and in the original
spelling of numbers, booleans and null. It scans the entire version and can
reveal a match behind folded branches. The toolbar shows the selected line's
path. Copy path follows
[RFC 6901](https://datatracker.ietf.org/doc/html/rfc6901/). Copy value, in the
More menu, returns the selected source value as JSON.

**View source** in the artifact's menu opens the text as Original, Formatted or
Minified. Formatted uses two spaces per nesting level. Minified removes structural
whitespace. Both preserve the token spelling and order and can page through
a long string or number. Original is paged and works without JavaScript, as
does the first JSON preview, with its containers folded. Download in the menu returns the exact bytes. Full
clipboard operations have a 1 MiB UTF-8 limit.

The server-side preview reads up to 8 KiB from the root and has up to
24 child spans. The source reader uses sparse line anchors, with pages capped
at 8 KiB and 96 rows. The worker reads version-pinned 256 KiB byte ranges on
demand. It retains a range and small boundary overlap, a 256-container stack,
up to 17 nearby match paths, and bounded pages of children. The page keeps up to
10,000 values and drops what folded branches had loaded to make room. A key or
value shows up to 2 KiB, then links to Original. Transforms
use up to 32 KiB and 200 lines per page, or a 1 MiB output buffer for full copy.
Copy may briefly hold both bytes and their decoded text. Nothing is put in
persistent browser storage. A stale version prompts reload. A failed access
check clears the open file panel.

Library search indexes title, summary, persona and filename. Viewer Find looks
inside the opened file. Sharing, current reads and author-only revision history
follow the same rules as other artifacts.

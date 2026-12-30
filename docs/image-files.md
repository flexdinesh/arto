# Standalone image artifacts

Save an image with its own title, link, accessibility description and revision
history. Arto accepts static PNG, JPEG, static WebP, GIF (including animation)
and self-contained SVG originals up to 5 MiB. Export APNG or animated WebP as
GIF, or export a single frame as PNG or WebP. Raster images can be up to
16,384 pixels on either side and 32 megapixels total. GIF also has limits of
200 frames and 64 megapixels across all composited frames.

The reader and focus view show a generated preview. The library uses a static
thumbnail. The reader can open a larger preview and play supported animation on
demand. Fit starts at or below actual size. In the canvas use arrow keys to
pan, plus and minus to zoom, 0 to reset to Fit and 1 for Actual size. On a
touchscreen, zoom in to inspect the image. Drag or use the pan buttons to move
around it, and pinch to zoom further. **Download** in the menu retrieves
the exact bytes submitted for that
version. Originals may contain location, device or other metadata. Prepare a
copy with that metadata removed before submitting if the original should be
shared without it.

Standalone images use regular artifact access. Local images stay on the
machine. On hosted Arto, a draft or private image requires the author, a published
team image requires team access, and a published link image opens to anyone with
the link. Arto checks access to the original and previews on each request.
The author can see previous versions, including their original and alt text.

## CLI

Use an active persona from `arto persona list`. Check the source before
saving. Supply a concise description of the image as `--alt-text` (1–300
Unicode characters after whitespace normalization).

```sh
arto artifact check --format image --file spillway.jpg --alt-text "Water above the spillway"
arto artifact create --format image --persona personal --status draft --file spillway.jpg --alt-text "Water above the spillway"
```

For hosted Arto, sign in with `arto auth login --url https://arto.example.com`
and add the same `--url` to the artifact commands. Use `--file -` for stdin.
`--file-name` supplies a basename with a matching extension and overrides the
basename used for downloads. Supply a title if there is no basename.

Use the ID and latest version from `artifact get` for every edit. The example
uses shell variables `id` and `version` for those values.

```sh
arto artifact update --id "$id" --expected-version "$version" --alt-text "High water flowing over the spillway"
arto artifact get --id "$id" --output saved-spillway.jpg
```

Add `--file PATH` to replace the source. The saved title and alt text carry
forward unless you edit them. For replacement from unnamed stdin, explicitly
set `--format image`. The CLI stages inputs larger than 256 KiB automatically.
`--output` requires a new path and verifies the complete SHA-256 before writing it.

## MCP

Call `check_artifact` with `format: "image"`, top-level `alt_text`, and a `file`
object. Give `file` exactly one source. Use `data_base64` for exact bytes
(standard padded base64), `text` for UTF-8 SVG, or `upload_id` for staged
bytes. Inline sources can be up to 262,144 bytes decoded. For larger inputs up to 5 MiB, call
`begin_artifact_upload` with `format: "image"` and the exact `size_bytes`, then send
262,144 decoded bytes per `put_artifact_chunk` except for the final chunk.
Pass that complete `upload_id` to check and save. Use `abort_artifact_upload`
to discard an unused transfer. An optional `file.name` is a safe basename ending
in the verified type's extension.

```json
{
  "format": "image",
  "alt_text": "Water above the spillway",
  "file": {
    "name": "spillway.jpg",
    "upload_id": "UPLOAD_ID"
  }
}
```

Review `file_validation` for the exact byte count, SHA-256, verified MIME and
dimensions, animation facts and warnings. Add an active `persona` and call
`create_artifact` with the same file and description. Use `update_artifact`
with the latest `expected_version` for metadata edits and same-format
replacements. Use `read_artifact_file` with `id`, `version`, `offset` and
`limit` to reconstruct the exact original. Follow `next_offset` until EOF,
then verify the size and SHA-256.

See [ADR 0044](adr/0044-file-artifacts.md) for the storage and validation design.

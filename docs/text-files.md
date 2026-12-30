# TXT and Log artifacts

[JSON artifacts](json-files.md) share the file transfer and revision contracts on this page.

TXT and Log accept up to 25 MiB (26,214,400 bytes) of UTF-8 without NUL. The original retains every byte, including a leading byte order mark (BOM), tabs and line endings. CR, LF and CRLF each finish a logical line. A final terminator adds no extra line. An empty or BOM-only file has zero lines and produces a warning.

## Upload and retrieve

Use `arto artifact check` to preflight the same file you intend to save. Choose an active persona with `arto persona list`.

```sh
arto artifact check --format txt --file handover.txt
arto artifact create --format txt --persona personal --status draft --file handover.txt
arto artifact update --id "$id" --expected-version "$version" --file revised.txt
arto artifact get --id "$id" --output saved-original.txt
```

Use the same commands for a static log snapshot.

```sh
arto artifact check --format log --file worker.log
arto artifact create --format log --persona personal --status draft --file worker.log
arto artifact update --id "$log_id" --expected-version "$log_version" --file worker-revised.log
arto artifact get --id "$log_id" --output saved-original.log
```

Take `log_id` and `log_version` from the create result. The CLI opens client paths. Use `--file -` for stdin and `--file-name worker.log` to supply or override the name. Files from disk use their basename. Check and create require a title if neither a name nor a title was supplied. Replacement keeps the saved title unless you send a new title. Use the current version for every file update. Replace a source with a file of the same format. Omit the source flags for metadata-only updates.

Inputs through 256 KiB go inline. Larger inputs are hashed and sent in bounded chunks automatically. The CLI reports errors on stderr and attempts to abort unused staging. Successful commands return JSON on stdout. `--output` writes to a new file only, after verifying every range, the declared size and the original SHA-256. On failure the destination is never installed. Use `get` without `--output` for metadata.

Local CLI and `arto mcp` use the installation owner's private Unix socket and work offline. Hosted CLI uses your OAuth account and selected team. Sign in with `arto auth login --url https://your-arto.example`, then add the same `--url` to each authoring command. Hosted MCP uses that installation's `/mcp` endpoint. Agents can read only through their current account and team connection. Published links also grant browser download access under the normal link rules.

## MCP examples

Call `check_artifact` with the planned source.

```json
{"format":"txt","file":{"name":"handover.txt","text":"Verify the backup.\r\n"}}
```

```json
{"format":"log","file":{"name":"worker.log","text":"[09:10:11] [WARN] Retry scheduled\r\n"}}
```

Call `create_artifact` with the same fields plus `persona` and any desired metadata. The file object accepts exactly one of `text`, `data_base64` or `upload_id`. Use standard padded base64 for exact bytes. File sources cannot include legacy body fields. A safe basename ending in the matching `.txt` or `.log` extension supplies a name and can infer a title. If you omit it, Arto derives the download name from the saved slug and verified type.

For a 600,000-byte file, compute its SHA-256 over the original bytes. Call `begin_artifact_upload` with `format: "txt"` (or `format: "log"` for a log), `size_bytes: 600000` and that `sha256`. Call `put_artifact_chunk` with the returned `upload_id`, the offset and padded `data_base64` for each of these decoded chunks.

| Offset | Decoded bytes |
| ---: | ---: |
| 0 | 262,144 |
| 262,144 | 262,144 |
| 524,288 | 75,712 |

Continue at the confirmed `next_offset`. An identical retry is safe. An `upload_offset` error identifies the position to resume. Pass `file: {"name":"handover.txt","upload_id":"…"}` to check, then to create with a persona. Check has no permanent side effects. The save consumes the upload and returns the artifact's ID and version. Retrying the identical staged write within 15 minutes replays that receipt. Abort unused uploads with `abort_artifact_upload`. Transfers expire after one hour. Each actor can have four incomplete uploads.

Inspect `file_validation` for the original byte count, SHA-256, line count and warnings. An invalid source produces a diagnostic code and fix, with a zero-based byte offset when available. For `invalid_utf8` or `nul_byte`, correct the input, abort the old staged upload if used, and check again with fresh bytes. Rejection leaves the previous version intact. On `version_conflict`, fetch the current metadata and reapply the intended change with its version.

`get_artifact` and `list_artifacts` return file facts. To reconstruct the exact file, call `read_artifact_file` with `id`, the current `version`, `offset: 0` and `limit: 262144`. Decode each result, continue at `next_offset` until `eof`, and verify the declared size and SHA-256. Restart from fresh metadata if the version changes.

## How Log levels are classified

Each original line gets one level. Arto first reads a JSON object's top-level string
`level` or `severity`. For plain text, it checks a bounded prefix for a leading
severity, optionally after an ISO date-time or clock timestamp. The timestamp
and severity can each be bracketed. For example, `[09:10:11] [WARN] Retry scheduled`
is WARN. Level names match without regard to case. WARNING maps to WARN, ERR to
ERROR, and CRITICAL to FATAL. Unrecognized, invalid or conflicting levels and
unclassified continuation lines go under Unknown.

The `file_validation.stats` receipt reports `lines` and `level_counts`. The
count keys are `unknown`, `trace`, `debug`, `info`, `warn`, `error` and `fatal`.
A snapshot with Unknown lines gets one classification advisory.

## Read and compare

The reader wraps numbered lines by default. Jump to a line from More or use the page links without JavaScript. Find scans the entire opened version and supports case matching and moving between results. In TXT, select text to copy the original byte span as UTF-8. Copy selection and Copy all are under More. Copy all is limited to 1 MiB. Download in the artifact's menu recovers larger content and works when clipboard permission is denied. Library search indexes title, summary, persona and filename. It never indexes the source.

Every source request checks the reader and artifact version, including ranges. Previously pinned current URLs require a reload after a new version is saved. Authors can read and download earlier versions. The revision view compares lines when each source is at most 256 KiB and 5,000 lines. Larger versions show both hashes and sizes, with independent paged sources and downloads.

### Read a Log snapshot

Under More, use Jump to start and Jump to end to reach either boundary, or go to
an original line number.
Find matches literal text without regard to case by default. Use Match case,
Previous and Next to step through matches. The checkboxes under Levels apply across the
whole snapshot, including Unknown. Toggle wrapping for wide lines and use Reset
to restore the default view.

Copy exact lines or an inclusive line range up to 1 MiB. Show context reveals
up to five original lines on either side, including lines outside the filter.
Expand to read further around that position and return to resume the results.

Review logs for secrets and personal data before sharing. Arto displays the
saved snapshot. For querying or live tailing a log data source, see
[Grafana Explore logs](https://grafana.com/docs/grafana/latest/visualizations/explore/logs-integration/).

## Read and memory bounds

The reader emits at most 96 source rows and 8 KiB of text per page, with explicit continuation after at most 4 KiB inside a wide line. Each source has at most 400 checkpoints spaced about 64 KiB apart, using at most 3,200 stored bytes. A jump resolves the nearest checkpoint and scans at most one checkpoint interval before rendering. The browser worker reads 256 KiB ranges sequentially, retains at most 129 nearby match positions plus the first and last, and rescans when navigation moves beyond those positions. Its decoded buffer needs at most 512 KiB of UTF-16 storage plus a bounded query tail. Copy holds at most 1 MiB of UTF-8 source. No worker data persists after navigation.

Log readers and on-demand workers use the same 256 KiB byte chunks and a small
window of results. Each worker retains at most 16 level-index blocks (128 KiB).
Counts and sparse level blocks are stored with the revision's immutable
source. Each populated block covers 16,384 original lines and uses 8 KiB.
Blocks containing only Unknown lines take no index space.

TXT was measured with Linux amd64 and the standard filesystem backend where applicable.

| Operation | Source bytes read | Allocated per operation |
| --- | ---: | ---: |
| First page, short lines | 4,096 | 21,632 B |
| First page, wide UTF-8 line | 8,191 | 16,904 B |
| Jump to final line after a near-25 MiB line | 69,632 | |
| Preflight a staged 25 MiB original | 26,214,400 | 1,141,853 B |

The wide-page HTTP fixture returned 22,027 HTML bytes including the application shell, with four source rows. Hosted OAuth HTTP CLI reconstructed a 26,214,400-byte original and rejected a 26,214,401-byte input. Local CLI and actual stdio MCP reconstructed a 360,462-byte multibyte original.

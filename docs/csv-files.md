# CSV sheets

A CSV artifact opens as a sheet. **View source** in its menu pages through the original text, and **Download** returns the saved bytes, including any byte order mark and original line endings. Everyone who can open the artifact can do both. Authors can also inspect and compare the originals in version history.

## Open a sheet

- Row numbers identify the original logical records, including quoted records that span multiple source lines. Column letters identify columns even when header labels are repeated or empty.
- The header choice, under More, starts in the mode chosen when the source was saved. Changing it affects the open view. In header mode the first record supplies column labels and stays outside the data results.
- **Find** keeps rows containing the literal, case-sensitive text in any data cell. **Filter** takes a column and requires literal matches in every filtered column. The match count covers the entire file.
- **Sort** one column as text or as numbers. Use text to keep identifiers such as `001` distinct from `1`. Numeric sort compares decimal values exactly and leaves their displayed text intact. Empty, missing and invalid numeric keys sort last in both directions. Equal keys keep their original order.
- Page rows and columns independently. Use the arrow keys to move in the enhanced grid and Shift with the arrow keys to extend a selection. Open a cell to read its full value in the inspector. Empty cells contain an empty value. Missing cells have no field in that record.
- Copy a cell or a rectangular range from the current result. Clipboard output uses tabs between fields, line breaks between records, and double quote escaping for values that need it. The clipboard limit is 1 MiB of UTF-8. Download the original for larger selections.

Spreadsheet apps may interpret formula-like cells when you paste or open a CSV. Arto warns before copying risky values or downloading a file with formula-like cells. It preserves all values exactly. [OWASP CSV Injection](https://owasp.org/www-community/attacks/CSV_Injection)

Server-rendered controls page the sheet and its source in a browser with JavaScript disabled. Whole-file operations run on demand in a dedicated worker. A version change asks you to reload. A loss of reader access clears the enhanced view. Library search covers title, summary, persona and filename. **Find** searches the opened file separately.

## Reader limits

Sheet renders up to 32 records and 12 columns at a time, with a separate
continuation for long cells. Source uses sparse physical-line checkpoints.

The worker receives same-origin byte ranges of at most 256 KiB. It discards
the ranges after parsing and packs decoded UTF-8 search and sort keys with
bit indexes for cells and records. For a maximum-size source the keys take
at most 25 MiB plus one byte. Boundary and match indexes use about 10 MiB
together, and the in-place sort permutation takes at most 50 MiB. Preview,
inspector and clipboard buffers are bounded separately. Navigation and
cancellation release the worker. Ranges and subsequent operations recheck
the pinned version and reader access.

## Check and save

```sh
arto artifact check --format csv --file inventory.csv --json
arto artifact create --format csv --persona personal --file inventory.csv --json
arto artifact get --id ID --output inventory-original.csv --json
```

Pass `--has-header=false` on check, create or replacement if the first record is data. To replace a source, use `arto artifact update --id ID --expected-version VERSION --file new.csv`. The CLI accepts the same flags for local and hosted libraries.

For HTTP or stdio MCP, send the same source and header choice to `check_artifact` and `create_artifact`, adding the active persona to the create call.

```json
{
  "format": "csv",
  "file": {
    "name": "inventory.csv",
    "has_header": true,
    "text": "SKU,Warehouse\r\n001,North\r\n002,South\r\n"
  }
}
```

CSV accepts up to 25 MiB of UTF-8 without NUL, with comma delimiters, double-quoted fields and doubled quotes, LF or CRLF record ends, and an optional leading BOM and final newline. Quoted fields can contain commas and line breaks. Whitespace, blank records, leading zeros and trailing empty fields are significant. At least one record is required. A header-only file or a single-column file is valid. Ragged records retain their own widths. The widest record sets the sheet width.

The file accepts one source, either inline `text` or `data_base64` up to 256 KiB decoded, or a staged `upload_id`. The receipt carries the exact byte count, SHA-256, and `stats.records`, `stats.rows`, `stats.max_columns`, `stats.has_header`, `stats.ragged_records` and `stats.formula_cells`. Rejections report the physical line, logical record and field for CSV syntax errors. Check creates no artifact. To replace the source, use `update_artifact` with `expected_version` and a CSV file object. Metadata-only edits preserve the source and header setting. Use `read_artifact_file` with ID, version, offset and limit for explicit reads.

The reader uses familiar spreadsheet sorting and header behavior, and the original remains available alongside the tabular view. [Google Sheets sorting and filters](https://support.google.com/docs/answer/3540681), [GitHub non-code files](https://docs.github.com/en/repositories/working-with-files/using-files/working-with-non-code-files)

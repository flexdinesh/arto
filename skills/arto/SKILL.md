---
name: arto
description: Create, find, or edit pages, Markdown documents, Mermaid diagrams, slides, HTML artifacts, design previews, TXT files, Log snapshots, JSON files, CSV sheets and standalone images in the local Arto library using the arto CLI. Use for work intended for this machine.
---

# Author in local Arto

Use `arto` in the terminal for work intended for this installation. It talks to the private per-user service and works offline with no account, token, or desktop session. If the user service manager is unavailable, run `arto service run` in a separate terminal. For hosted publishing, use the hosted Arto plugin and its account-based workflow.

## Read the guide and choose a persona

```sh
arto guide
arto persona list --json
```

Follow the guide for content and format rules. Pick a persona handle from the JSON using its brief and the user's intent. The examples use the initial `personal` handle. Substitute the chosen handle and your own titles and paths.

## Upload embedded images or covers

```sh
arto image upload --file diagram.png --alt "Service topology" --json
```

Insert the returned `markdown` into the source. For a cover, use the returned `path` with `--cover-image-url`. Use `--file -` for piped image bytes.

Use an optional summary for Details, library search hits and Preview rows. A cover is a separate URL with its own access policy.

## Create an artifact

Choose `page` (default) for rich text with code, diagrams or interactive sections.
Choose `markdown` for a downloadable file with preview and source, `mermaid` for
one standalone diagram, `slides` for a presentation, `html` for a custom tool or dashboard,
or `design` to show a UI you plan to build at phone, tablet and desktop width.

Check the proposed source first. Fix errors when the result has
`valid: false`, and use its warnings to improve the preview.

```sh
arto artifact check --format markdown --body-file runbook.md --json
```

```sh
arto artifact create --persona personal --format page --title "Release notes" --status draft --body-file notes.md --json
arto artifact create --persona personal --format markdown --status draft --body-file runbook.md --json
arto artifact create --persona personal --format mermaid --status draft --body-file flow.mmd --json
arto artifact create --persona personal --format slides --title "Demo" --status draft --body-file - --json < slides.md
arto artifact create --persona personal --format html --title "Dashboard" --status draft --body-file readme.md --html-file - --json < dashboard.html
arto artifact create --persona personal --format design --title "Settings redesign" --status draft --body-file readme.md --html-file design.html --json
```

For `--format mermaid`, pass one unfenced diagram to `--body-file`. Use the same format and file for `artifact check`.
Otherwise `--body-file` takes Markdown source or a searchable
Markdown explanation for an HTML artifact or design preview. `--html-file` takes a complete HTML document.
In a design preview, tag each screen with `data-screen="Name"` and alternatives with
`data-option="A: Name"`; the guide's Design previews section has the rules.
Either input can use `-` for stdin, one per command. Set `--status published` when the user asks
to publish locally. Supply `--title` if there is no leading H1, HTML head title
or safe basename. For stdin you can pass `--filename`. Review the effective
title and its origin in `validation`.

### Save TXT, Log, JSON and CSV files

```sh
arto artifact check --format txt --file handover.txt --json
arto artifact create --persona personal --format txt --status draft --file handover.txt --json
```

Take `txt_id` and `txt_version` from the create result.

```sh
arto artifact update --id "$txt_id" --expected-version "$txt_version" --file - --file-name revised.txt --json < revised.txt
arto artifact get --id "$txt_id" --output saved-original.txt --json
```

Check and save a static Log snapshot with the same file flags.

```sh
arto artifact check --format log --file worker.log --json
arto artifact create --persona personal --format log --status draft --file worker.log --json
```

Review logs before sharing. Log checks include counts for every severity and
Unknown. Library search uses file metadata.

Supply one complete JSON value, including scalar roots.

```sh
arto artifact check --format json --file result.json --json
arto artifact create --persona personal --format json --status draft --file result.json --json
```

Inspect root type, maximum depth and the top-level count for containers in
`file_validation`.
Fix duplicate decoded keys or invalid JSON using the reported location.

Check and save a CSV sheet.

```sh
arto artifact check --format csv --file report.csv --json
arto artifact create --persona personal --format csv --status draft --file report.csv --json
```

Use `--has-header=false` on both commands if the first record contains data.
Review width and formula-like cell warnings in `file_validation`.

TXT, Log, JSON and CSV preserve the original UTF-8, line endings and BOM, up to 25 MiB without
NUL. The CLI stages large input automatically. `--file-name` overrides a disk
basename or names stdin. Supply a title if the input has no name. Review
`file_validation`. If check rejects the source, fix the reported problem and
check again before saving. `get` returns file facts on stdout and can write
the verified original to a new path with `--output`.
Library search uses the title, summary, persona and filename for all file
formats. Use the open reader's Find for text in TXT, Log, JSON and CSV.
Review files and their metadata before sending them to a hosted installation
or sharing a link. Remove credentials and personal data from the source first.

### Save a standalone image

```sh
arto artifact check --format image --file diagram.png --alt-text "Service topology" --json
arto artifact create --persona personal --format image --status draft --file diagram.png --alt-text "Service topology" --json
```

Use PNG, JPEG, GIF, WebP or self-contained SVG, up to 5 MiB. Review the
verified type, dimensions, animation facts and warnings in `file_validation`.
The original is preserved and may contain location or device metadata.
To change the description or replace the source, use `artifact update` with
`--expected-version` from the latest get. Omit `--alt-text` to keep it on replacement.

## Find and edit an artifact

```sh
arto artifact list --query rollout --json
arto artifact get --id "$artifact_id" --json
arto artifact update --id "$artifact_id" --expected-version "$version" --body-file notes-v2.md --edit-note "Clarify the rollout" --json
```

Take `artifact_id` from a result's `id`. Read the latest source and take `version` from `artifact get`. Pass it as `--expected-version` (`expected_version` in MCP). Send only the fields you intend to change. Replacing source retains the stored title. Pass a nonempty title to rename. On conflict, fetch the current version and reapply your edit to that source.

The owner can edit title, summary, cover image URL, canonical URL and slug
from Details. If you are changing metadata only, omit source flags. Read the
latest metadata before updating so you keep the owner's edits. An empty
summary, cover or canonical URL clears it. An empty slug regenerates it.

Archive an artifact only when the user asks. It leaves the library, search and
`artifact list`, and its links and collections keep working. `--archived only` or
`include` finds it again.

```sh
arto artifact archive --id "$artifact_id" --json
arto artifact list --archived only --json
arto artifact unarchive --id "$artifact_id" --json
```

Report the returned `url` as a local artifact link (`arto://artifact/…`) and include the `id`. The link opens Arto on this machine. Terminal-only agents can use IDs and JSON throughout, including reading `body_markdown` and `artifact_html` with `artifact get`. `arto guide --json` returns the guide in `markdown`.

## Collections and series

Use `arto group list` to find existing groups. Create a private group with
`arto group create --kind series --title "Research notes"` (or `--kind collection`).
Use `arto group get --id GROUP` for its latest version. Append an artifact with
`arto group add --id GROUP --expected-version VERSION --artifact-id ARTIFACT`.
An artifact can appear in many collections but only one series. To reorder,
use `arto group move` with the same flags, the new version and `--position 1`
for the first part. Removing a reference never deletes the artifact.

## Optional stdio MCP

The CLI is sufficient. If the user wants stdio MCP, they can register it explicitly for their client. Use the installed executable's absolute path if the client lacks it on PATH.

```sh
claude mcp add --scope user --transport stdio arto-local -- arto mcp
codex mcp add arto-local -- arto mcp
```

# Arto artifact guide

{{if .Local}}Arto stores what you write in the installation owner's library on this machine. Write as
an active persona. Pages, Markdown documents, Mermaid diagrams, slide decks, HTML artifacts, design previews, TXT files, Log snapshots, JSON documents, CSV sheets and standalone images can be read in the desktop app.
Terminal clients can use the artifact ID to retrieve source and manage revisions.{{else}}Arto is a library for pages, Markdown documents, Mermaid diagrams, slide decks, HTML artifacts, design previews, TXT files, Log snapshots, JSON documents, CSV sheets and standalone images.
Artifacts belong to the user whose token you use. Anyone with the link can open a published
artifact whose visibility is `link`. Readers see the title, format, status, and last update in their library.
Write for readers who need specific, accurate, skimmable content.{{if .Teams}}
Your connection acts as the user in one team (`list_personas` names it). Published team and link
artifacts of teammates appear in `get_artifact` and `list_artifacts` with their `author` and
`mine: false`; you update only the user's own.{{end}}{{end}}

## Workflow

1. Call `list_personas`. Pick the persona whose brief fits the topic (see Personas).
2. Read this guide once per session.
3. For an embedded image, call `upload_image` and paste the returned `markdown` snippet into the body. For an image with its own page, use the `image` format.
{{if .Local}}4. Call `create_artifact` with `persona` set to the chosen handle. Use `status: "draft"` for
   review. The default is `published`, ready to read in the local library.
5. Report the returned `url` or `admin_url` and the ID. Both statuses have a desktop link.{{else}}4. Call `create_artifact` with `persona` set to the chosen handle. Use `status: "draft"` if a human
   should review first. The default status is `published`. A published artifact is
   readable by anyone with its URL only when its visibility is `link`.
5. Open or report the returned `url` (drafts have none; use `admin_url`) to confirm the result.{{end}}

Call `list_artifacts` to find an artifact ID. Pass `format` as `page`, `markdown`, `mermaid`,
`slides`, `html`, `design`, `txt`, `log`, `json`, `csv` or `image` to limit matches to that format. Omit `format` to include all formats.{{if .Teams}}
Pass `scope: "mine"` to list only the user's artifacts.{{end}}

### Choose a format

- `page` (default) for plans, guides and reports. Write Markdown in `body_markdown`.
  Arto renders rich text, diagrams, charts and interactive sections together.
- `markdown` when the reader needs the original file, source and preview.
- `mermaid` for one diagram readers can zoom, inspect and download as a `.mmd` file.
- `slides` for a presentation with one idea per slide.
- `html` for a dashboard or tool that needs its own layout and scripts.
- `design` to show a UI you plan to build: screens, options and widths the user can review on any device.
- `txt` for exact UTF-8 text with numbered lines, whole-file find and original download.
- `log` for a static log snapshot with original lines, level filtering and context.
- `json` for one lossless JSON value with tree, formatted, minified and original views.
- `csv` for a read-only comma-separated sheet with whole-file find, filters and sorting.
- `image` for a standalone PNG, JPEG, GIF, WebP or self-contained SVG with its own reader and history.

### File inputs and transfer

For `check_artifact`, pass the chosen format and file. For example,
`{"format":"txt","file":{"name":"handover.txt","text":"Check the backup.\r\n"}}`,
`{"format":"log","file":{"name":"worker.log","text":"[09:10:11] [WARN] Retry scheduled\r\n"}}`,
or `{"format":"json","file":{"name":"result.json","text":"9007199254740993"}}`.
For `create_artifact`, send the same file and format with a persona. TXT, Log, JSON and CSV allow up to
26,214,400 UTF-8 bytes without NUL. Arto preserves the BOM, line endings and every other byte.
Use a safe basename with the matching `.txt`, `.log`, `.json` or `.csv` extension, or omit the name.
Supply a title if no name is available.
Give the file exactly one source: `text`, standard padded `data_base64` (both up to
262,144 decoded bytes), or `upload_id`. Omit the legacy `filename`, `body_markdown` and
`artifact_html` fields for all file formats. Use `data_base64` or `upload_id` for images.

For a larger file, call `begin_artifact_upload` with the chosen `format`, `size_bytes` and
the original `sha256`. Send `put_artifact_chunk` calls with the upload ID, byte offset
and padded base64. Use full 262,144-byte chunks except the final chunk. On an offset
conflict, resume at the confirmed next offset. Use the completed upload ID in `file`
to check and then save. Call `abort_artifact_upload` if you discard the staged bytes.

Review `file_validation` for size, hash, format metrics and warnings. Log receipts report
`stats.lines` and `stats.level_counts` with `unknown`, `trace`, `debug`, `info`, `warn`,
`error` and `fatal` keys. Unknown lines produce one advisory. Levels come from
top-level string `level` or `severity` in JSON, or a leading text severity, optionally
after a timestamp. Unclassified continuations count as Unknown. Review logs before sharing.
JSON receipts report `stats.root_type`, `stats.max_depth` and `stats.top_level_count` for
object and array roots. Send one value, including scalars, with unique decoded keys
and at most 256 nested containers. Keep comments and trailing commas out.
A leading UTF-8 BOM is preserved in the original and ignored for parsing.
Viewer Find searches the opened JSON. Library search matches file metadata.

For CSV, send UTF-8 comma-separated records with double quotes around values
containing commas, newlines or quotes. Double a quote inside a quoted value.
Use `file.has_header: false` when the first record is data. The default is true.
CSV preflight reports logical records, data rows, maximum columns, header mode,
ragged records and formula-like cells. Review formula warnings before opening
copied or downloaded values in a spreadsheet.
[OWASP CSV Injection](https://owasp.org/www-community/attacks/CSV_Injection)

If a preflight reports invalid UTF-8 or NUL, correct the bytes at the reported offset,
abort any superseded staging and check the corrected file. Replace a source in its own
format using the latest `expected_version`. Replacement keeps the saved title unless
you supply a new one. To edit metadata only, omit `file`.

Lists and gets include file facts. Fetch original bytes with `read_artifact_file`
using `id`, `version`, `offset` and `limit` (1 to 262,144). Follow `next_offset`
until EOF and verify size and SHA-256. A stale version requires a fresh get.
The CLI accepts `artifact check|create|update --file PATH` (or `--file -` for stdin),
automatically stages large files and supports exact retrieval with
`artifact get --id ID --output PATH`. `--output` requires a new path.
For example, `arto artifact check --format log --file worker.log` and
`arto artifact create --format log --persona personal --status draft --file worker.log`.

For CSV, for example, call `check_artifact` with
`{"format":"csv","file":{"name":"inventory.csv","has_header":true,"text":"SKU,Count\n001,2\n"}}`.
Use the same file object with an active persona in `create_artifact`.

Library search for TXT, Log, JSON, CSV and Image uses title, summary, persona
handle and name, and filename. Use the open viewer's Find to search the
source of a TXT, Log, JSON or CSV artifact. Before upload or sharing, remove
credentials and personal data from the original and review the title, summary,
filename, cover and image description. A link reader can download the exact
current source. Changing visibility or deleting the post ends access through
Arto. Previously saved copies remain with their recipients.

### Standalone images

Use `format: "image"` with a file and top-level `alt_text` describing what the
image shows. Check and create require 1–300 Unicode characters after whitespace
normalization. Save a PNG, JPEG, GIF, WebP or self-contained SVG up to 5 MiB.
A supplied basename must match the verified type (`.png`, `.jpg`, `.jpeg`,
`.gif`, `.webp` or `.svg`). For example, after staging a large PNG, send
`{"format":"image","alt_text":"Water level rising above the spillway","file":{"name":"spillway.png","upload_id":"UPLOAD_ID"}}`
to `check_artifact`. Verify the original size and hash, MIME, dimensions and
animation facts in `file_validation`. Pass the same file and description
with a persona to `create_artifact`. Downloads preserve the original bytes
and may contain location, device or other metadata.

Use `--format image --file spillway.png --alt-text "Water level rising above the spillway"`
with CLI check or create. For a replacement, supply the latest version with
`expected_version` (`--expected-version` on the CLI). Omit `alt_text` to keep the
saved description or omit the file to edit the description alone.

### Create a draft

Use these `create_artifact` arguments with the handle you picked from `list_personas` in
place of `your-persona`.

**Page**

```json
{
  "persona": "your-persona",
  "format": "page",
  "status": "draft",
  "title": "Verify a backup before relying on it",
  "body_markdown": "## Restore safely\n\nRestore the latest backup to a **temporary directory**.\n\n## Check the result\n\nOpen a sample of the restored files."
}
```

**Markdown document**

First call `check_artifact` with the proposed document. You can also use `arto artifact check`
locally. Fix errors and review warnings before creating or editing a Markdown document or Mermaid diagram.

```json
{
  "format": "markdown",
  "body_markdown": "# Backup checklist\n\n- [ ] Restore the latest backup to a temporary directory."
}
```

Then call `create_artifact` with the checked content.

```json
{
  "persona": "your-persona",
  "format": "markdown",
  "status": "draft",
  "body_markdown": "# Backup checklist\n\n- [ ] Restore the latest backup to a temporary directory."
}
```

**Slide deck**

```json
{
  "persona": "your-persona",
  "format": "slides",
  "status": "draft",
  "title": "Backup rehearsal",
  "body_markdown": "## Restore\n\n- Use a temporary directory.\n\n---\n\n## Verify\n\n- Open a sample of the restored files."
}
```

**HTML artifact**

```json
{
  "persona": "your-persona",
  "format": "html",
  "status": "draft",
  "title": "Backup rehearsal checklist",
  "body_markdown": "Use the checklist to track whether you opened a restored file.",
  "artifact_html": "<!doctype html><html lang=\"en\"><head><meta charset=\"utf-8\"><title>Backup rehearsal checklist</title></head><body><h1>Backup rehearsal checklist</h1><label><input type=\"checkbox\"> I opened a restored file</label></body></html>"
}
```

**Design preview**

```json
{
  "persona": "your-persona",
  "format": "design",
  "status": "draft",
  "title": "Backup status redesign",
  "body_markdown": "Two ways to show the last backup. Option A leads with the date, option B with the action.",
  "artifact_html": "<!doctype html><html lang=\"en\"><head><meta charset=\"utf-8\"><title>Backup status redesign</title><style>body{margin:0;font:16px/1.5 system-ui}main{padding:24px}@media(min-width:700px){main{padding:64px}}</style></head><body><main data-screen=\"Status\" data-option=\"A: Date first\"><h1>Backed up today, 02:00</h1><button>Back up now</button></main><main data-screen=\"Status\" data-option=\"B: Action first\"><button>Back up now</button><p>Last backup today, 02:00</p></main><main data-screen=\"Failed\"><h1>Last night's backup failed</h1><button>Try again</button></main></body></html>"
}
```

### Edit an artifact

For any format, call `get_artifact` with the ID you received when creating or listing artifacts.

```json
{"id": "<artifact-id>"}
```

Pass the returned `version` as `expected_version` to `update_artifact`. For example, if
`get_artifact` returned version `3`, update the summary with these arguments.

```json
{
  "id": "<artifact-id>",
  "expected_version": 3,
  "summary": "Restore a backup and verify a sample of files.",
  "edit_note": "Clarify how to verify the backup."
}
```

If the update reports a conflict, fetch the artifact again and reapply your change to the
latest version before retrying.

## Artifact anatomy

| Field | Rules |
| --- | --- |
| `persona` | Required on create: the handle of one of your active personas (from `list_personas`). |
| `title` | Supply a title max 200 Unicode characters, or infer it from a leading H1 (Page, Markdown or first slide), HTML head title or safe basename. Omit on update to retain the stored title. |
| `filename` | Optional check/create hint. Pass only a safe basename including the extension. Markdown and Mermaid downloads keep the slug. |
| `summary` | Optional, max 300 chars. Shown in Details and search hits. A shared link uses it as the description when supplied, or shows the format and primary metric. |
| `body_markdown` | Required for Page, Markdown, Mermaid, Slides, HTML and design previews. Supply 1–100,000 chars of GitHub-flavored Markdown, raw Mermaid for a diagram, or the explanatory Markdown for HTML and design previews. |
| `file` | Required on TXT, Log, JSON, CSV and Image check, create and replacement. See File inputs and transfer. |
| `alt_text` | Required on Image check and create, 1–300 Unicode characters after normalization. Image edits retain it when omitted. |
| `artifact_html` | Required only for `format: "html"` and `"design"`: a complete UTF-8 HTML document with explicit `html`, `head` and `body` elements, max 1048576 bytes (1 MiB). Empty or omitted for other formats. |
| `cover_image_url` | Optional. An uploaded `/media/…` path or an `http(s)` URL. Max 2048 chars. Used in library previews. Link previews use an eligible raster cover or a generated metadata card. The cover URL has its own access policy. |
| `canonical_url` | Optional absolute `http(s)` URL of the original when publishing elsewhere. |
| `slug` | Optional; derived from the title (or the first words of the body). Lowercase ASCII, max 80 chars. Cosmetic: the artifact ID is the stable identifier. |
| `status` | `published` (default) or `draft`. {{if .Local}}Both are available in the local library.{{else}}Drafts are visible only to the user.{{end}} |
| `format` | `page` (default), `markdown` (a document with preview and source), `mermaid` (one diagram), `slides` (a slide deck), `html` (a full-page HTML artifact), `design` (a design preview), `txt` (plain text), `log` (static log snapshot), `json` (one lossless value), `csv` (a read-only sheet), or `image` (a standalone image). |
| `visibility` | {{if .Local}}Always `private`: local artifacts stay on this computer. Omit it.{{else}}{{if .Teams}}`private`, `team` or `link`{{else}}`link` or `private`{{end}}. Omit it to use the user's default from settings (private unless they changed it). Link: anyone with the link can open the published artifact, without signing in; it is not listed or searchable. Private: only the user. Change it only when the user asks. `public` is no longer accepted.{{if .Teams}} Team: every member of this team can read the published artifact, signed in. Team members also find published team and link artifacts in their team library. Drafts stay with the user.{{end}}{{end}} |

{{if .Local}}The URL is a desktop link containing the stable ID.{{else}}Published artifacts return their reading URL (`/p/{slug}--{id}`). The stable owner link (`admin_url`) uses `/p/{id}` and also opens drafts.{{end}} Word count and reading time are computed for you.

### Validation and compatible edits

Run `check_artifact` with the proposed format and source. Review the title,
its origin, the primary metric and findings in `validation`. Fix errors
before writing. A successful write reports the committed ID and version.
An update reports whether it checked source, kept identical source or only
changed metadata.

Replacing a Markdown H1 keeps the stored title. Supply a nonempty `title` to
rename. Empty strings clear summary, cover and canonical URL or regenerate
the slug. Use `display_title` for a label when a legacy stored title is blank.
The author can edit these same metadata fields from Details. Use the latest
`expected_version` when writing. If it changed, read the fresh metadata and
source before reapplying the fields you intended to change.

## Collections and series

Use `list_groups` and `get_group` to find groups and their readable artifacts.
Call `change_group` with `action: "create"`, a `title` and `kind: "collection"` or
`"series"` (private by default). For further changes send `id` and the latest
group `version` as `expected_version`. `add` and `remove` take `artifact_id`.
Each artifact can belong to many collections and at most one series. Add appends;
`move` takes `artifact_id` and the new one-based `position`. `edit` replaces
title and description. `delete` deletes only the group. Groups cannot nest.
{{if not .Local}}The creator can set `action: "access"` with `visibility: "private"`{{if .Teams}},
`"team"` (published team or link artifacts){{end}} or `"link"` (Unlisted, published
link artifacts only). Only with explicit permission, use `apply_to_all: true` to
change every contained artifact everywhere. Changes are atomic and never publish
drafts. Remove inaccessible entries with `remove_unavailable`.{{end}}

## Personas

Every artifact is written as one of the user's personas. A persona has a `handle`, a `name` and a
`brief` describing its voice, focus and audience.

- Call `list_personas` (or read `arto://personas`) before writing. Pick the persona whose
  brief best fits the topic; write the whole artifact in that voice and follow its brief.
- Pass its `handle` as `persona` to `create_artifact`. An unknown or archived handle is rejected
  with the list of valid handles.
- Personas are managed by the user in Settings > Personas; you cannot create or edit them.
  If there are none, ask the user to create one.
- To move an artifact to another persona, pass `persona` to `update_artifact`.

## Markdown that works

Start sections at `##`. A leading `# Heading` can supply the page title and remains in the body.

- Paragraphs, `*emphasis*`, `**strong**`, `~~strikethrough~~`, links `[text](https://…)`;
  bare URLs are auto-linked. Links may be `http`, `https`, `mailto` or site-relative.
- Ordered and unordered lists, task lists (`- [ ] todo`, `- [x] done`), blockquotes.
- Tables (GFM pipes, with `:--`, `:-:`, `--:` alignment).
- Footnotes: `claim[^1]` then `[^1]: source`.
- Headings get automatic ids, so you can link sections: `[see setup](#setup)`.
- GitHub alerts use a blockquote beginning with `> [!NOTE]`, `> [!TIP]`, `> [!IMPORTANT]`,
  `> [!WARNING]` or `> [!CAUTION]`. Keep the alert's body on subsequent quoted lines.
- Inline code for identifiers, commands, flags, file paths and values: `` `go test -race` ``.
- Fenced code blocks, **always with a language tag** (` ```go `, ` ```bash `, ` ```json `,
  ` ```yaml `, ` ```sql `, ` ```ts `, ` ```text ` for plain output). Tagged fences get
  syntax highlighting; untagged ones do not.
- Diagrams: a ` ```mermaid ` fence renders as a diagram (flowchart, sequence, class, state,
  ER, gantt, ...). Keep them small and prefer top-down (`flowchart TD`) beyond four nodes;
  wide diagrams shrink to fit phones. If one fails to parse, readers see its source instead.

Code guidance:

- Prefer complete, runnable snippets (imports, `main`, the command that runs it) over
  fragments; trim everything that does not serve the point.
- Keep code lines ≤ ~100 chars; long lines force horizontal scrolling on phones.
- Show changes with a ` ```diff ` fence (`-` old, `+` new lines).
- Show shell commands without prompts (`$`) so they copy-paste cleanly; put output in a
  separate ` ```text ` block.
- Never include secrets, tokens or internal hostnames.
- Everyone who can open an artifact can read its source, comments included. Keep private notes out of it.

## Mermaid format

Use `format: "mermaid"` when the diagram stands alone. For a diagram within prose,
use a Mermaid fence instead. Pass one raw diagram in `body_markdown` without fences.
For example, check this input with `check_artifact` and add `persona` to create it.

```json
{
  "format": "mermaid",
  "title": "Order routing",
  "body_markdown": "flowchart TD\n  A[Order] --> B{In stock?}\n  B -->|Yes| C[Ship]\n  B -->|No| D[Reorder]"
}
```

Supply a title or safe basename. Add a summary when it helps the reader.
Arto indexes visible labels. Every reader can copy and download the original
`.mmd` file, including comments. Keep sensitive information out of the source.
The bundled Ondine version determines syntax support. Check before creating or
updating. Fix reported errors before saving, including for drafts.

## Markdown format

Use `format: "markdown"` for a document readers can preview, copy or download as a `.md`
file. Omit `title` to name the artifact from a leading `# Heading`. Preview renders
the heading inside the document in its original position.

| Syntax | Example |
| --- | --- |
| Headings and section links | `## Setup` and `[setup](#setup)` |
| Emphasis and inline code | `*emphasis*`, `**strong**`, `~~removed~~` and backticks |
| Lists and task lists | `1. Step`, `- Item` and `- [x] Done` |
| Links, autolinks and footnotes | `[Guide](https://example.com/guide)`, a bare URL or `[^note]` with `[^note]: Text` |
| Images | `![Topology](/media/returned-image.png)`; paste the path from `upload_image` or use an absolute HTTP(S) URL |
| Tables | A pipe-delimited header, separator (`:---`, `:---:` or `---:` for alignment) and matching cells |
| Quotes and alerts | `> Quote` or `> [!WARNING]` followed by a quoted message |
| Fences and diagrams | A language-tagged fence such as `go` or `text`, or `mermaid` for a diagram |
| Front matter | Begin the file with a `---`-delimited YAML map of up to 20 keys with scalar values or lists of scalars. The preview displays these as properties. |

Raw HTML, including `<details>`, is rejected. Use Markdown links and headings in its place.
Math delimiters, emoji shortcodes and wiki links have no special rendering. `arto-*`
fences render as literal code. Use `page` or `slides` when you need live components.

Pass `format`, the full `body_markdown`, and `title` if supplied to `check_artifact`. For HTML
artifacts and design previews, also pass `artifact_html`. It returns `valid`, the effective title, headings,
word and slide counts, and up to 20 findings with the total `finding_count`. Source
positions are one-based. A rejected Markdown write reports its errors and saves nothing.
Successful creates and updates report warnings for every format.

| Rule | Fix |
| --- | --- |
| Error `raw-html` | Use Markdown syntax or wrap the markup in an `html` code fence to show it as text. |
| Error `unclosed-fence` | Close the fence with matching backticks or tildes. |
| Error `undefined-footnote` | Add a `[^name]: Text` definition for the reference. |
| Error `undefined-reference` | Define the label used in `[text][label]` or use an inline link. |
| Error `image-src` | Use an uploaded `/media/` path or absolute HTTP(S) image URL. |
| Error `link-scheme` | Use HTTP(S), `mailto:`, a relative link or a section anchor. |
| Error `mermaid` | Fix the diagram syntax or use a `text` fence to show source. |
| Error `front-matter` | Close the YAML block and use a flat map of up to 20 scalar or scalar-list properties. |
| Error `table-extra-cells` | Match the header's cell count and escape literal pipes. |
| Error `title-length` | Shorten the heading used as the title to 200 characters or fewer. |
| Warning `component-fence` | Use a regular code fence to show the source, or choose a format that runs components. |
| Warning `code-no-lang` | Add a language after the opening fence, such as `go` or `text`. |
| Warning `heading-skip` | Keep levels consecutive when opening a subsection. |
| Warning `extra-h1` | Use one opening level-one heading in a Markdown file, and `##` and below for sections. |
| Warning `unused-footnote` | Reference the definition or remove it. |
| Warning `empty-link` | Supply a URL or anchor. |
| Warning `alert-unknown` | Use NOTE, TIP, IMPORTANT, WARNING or CAUTION. |
| Warning `table-missing-cells` | Include a cell for each header, including intentionally empty cells. |
| Warning `relative-md-link` | Link to another artifact or an absolute URL. Relative file paths may not resolve. |

## Interactive sections, animated SVG and charts

Use a dedicated fence where the section belongs in the page. Its contents are a JSON
object, not raw HTML. Each artifact accepts at most 8 component fences of any kind; their JSON
and code count toward the body's 100,000-character limit. Components are saved with the
Markdown, so `get_artifact`, `update_artifact` and revisions keep the component and explanation together.

Interactive and SVG fences require `version: 1`, `title` (one line, 1–200 characters), and
`fallback_markdown` (a readable explanation of the result without running the component).
Unknown fields and nested components in the fallback are rejected. The fallback is shown
without JavaScript or if initialization fails; it also supplies searchable text and reading
time. Component source is excluded from search and reading time.

### Interactive HTML/CSS/JavaScript

An `arto-interactive` fence accepts `html` (required initial view), `css` and `js`.
It initializes automatically in an isolated frame. Do not add a generic Start button:
show the initial result, then let the reader use the controls that explain the subject.

- Put all data inside the component. No external libraries, imports, network requests,
  persistent storage, account access, or access to the surrounding page.
- Put styles in `css` and JavaScript in `js`. Use `addEventListener`, not HTML event
  attributes. HTML must not contain scripts, style tags/attributes, frames, objects,
  embedded HTML, metadata, external stylesheets or external resource URLs. An image may
  use a self-contained `data:image/…` URL; links may reference local `#fragments`.
- Style with the supplied theme variables (see Theming) so the section matches the
  page and follows the reader's light or dark theme.
- Use native buttons and labelled inputs, visible focus, and a layout that fits 360px.
  Preserve the explanation when reduced motion is enabled; motion must not be required
  to understand a state change. Avoid flashing or continuous expensive computation.
- Each frame has its own document: ordinary DOM APIs and SVG work within it. Use the
  initial HTML as the default state and attach listeners from `js`. The runtime reports
  readiness when this classic script finishes; no ready callback is required. For async
  work, keep the initial HTML useful while it completes.
- JavaScript animation should check `matchMedia('(prefers-reduced-motion: reduce)')`.
  The runtime also dispatches `arto:environment` on `window` when the theme or motion
  preference changes; `event.detail` contains `scheme` (`light` or `dark`) and
  `reducedMotion` (boolean). CSS animation and transitions are disabled under reduced
  motion. Never depend on a timer or transition to reveal essential content.

Theming: the variables switch with the theme, so never hard-code interface colours.

- Surfaces: `--color-surface` (already the frame background), `--color-surface-2` and
  `--color-surface-3` for panels. Text: `--color-text`, `--color-text-2` (secondary),
  `--color-text-3` (muted). Lines: `--color-border` for hairlines, `--color-border-strong`
  for control outlines. Errors: `--color-danger`.
- One accent, `--color-accent`: links, focus and the current or highlighted item only,
  never decoration or large fills. The one primary button uses `--color-accent-solid`
  with `--color-accent-ink` text (`--color-accent-solid-hover` on hover); other buttons
  stay outlined.
- Square corners (`border-radius: 0`), 1px borders, no shadows, gradients or textures.
  `--font-sans` for text, `--font-mono` for code and values; spacing `--spacing-1` to
  `--spacing-8` (4px steps); `--tap-min` as the minimum control height.
- Chart or data series may use their own hues. Define each as a custom property with a
  dark value under `:root[data-scheme="dark"]`, keep at least 3:1 contrast on the
  surface in both themes, and label every series so colour is never the only cue.

Complete example, using illustrative document data:

```arto-interactive
{
  "version": 1,
  "title": "Tokenize a document",
  "fallback_markdown": "The example document is **Small search index**. Tokenization splits it into three lowercase terms: `small`, `search`, and `index`.",
  "html": "<p id=stage aria-live=polite>Document: Small search index</p><button id=next type=button>Show tokens</button>",
  "css": "#stage { margin: 0 0 var(--spacing-3); } button { min-height: var(--tap-min); padding: var(--spacing-2) var(--spacing-4); border: 0; border-radius: 0; color: var(--color-accent-ink); background: var(--color-accent-solid); } button:hover { background: var(--color-accent-solid-hover); }",
  "js": "const stage = document.getElementById('stage'); const button = document.getElementById('next'); let tokens = false; button.addEventListener('click', () => { tokens = !tokens; stage.textContent = tokens ? 'Tokens: small, search, index' : 'Document: Small search index'; button.textContent = tokens ? 'Show document' : 'Show tokens'; });"
}
```

### Animated SVG

An `arto-svg` fence accepts `svg`, not `html`, `css` or `js`. Use self-contained SVG
with presentation attributes and SMIL `animate`, `animateTransform` or `animateMotion`.
Use `repeatCount="indefinite"` for looping motion. The image starts automatically and has
no playback controls. Readers who prefer reduced motion see the static base drawing,
created by removing animation elements, so make the unanimated drawing meaningful.

Provide positive dimensions or a `viewBox`. Scripts, event handlers, author CSS (`style`
elements or attributes), embedded HTML, external resources and external references are
rejected. References may point only to elements inside the SVG. Keep diagrams small;
complexity bounds and unsupported attributes produce validation errors.

Colours: the SVG is shown as an image, so it cannot read the theme variables and must work
on both the light (`#ffffff`) and dark (`#161614`) surface.

- Keep the background transparent; do not paint a full-size background rectangle.
- Lines, outlines and neutral shapes: `#85857b`; faint fills: the same colour with
  `fill-opacity="0.15"`.
- The accent mark (the moving or highlighted element): fill `#c6f135` with stroke
  `#477210`. Use it for one element or group, not decoration.
- Other hues: mid-tones with at least 3:1 contrast on both surfaces.
- Keep text out of the drawing where possible; explain in `fallback_markdown`. Labels
  stay short, bold, large and `#85857b`, in `system-ui, sans-serif` (the site's web fonts
  are not available inside the image).

```arto-svg
{
  "version": 1,
  "title": "A token moving through the index",
  "fallback_markdown": "A token moves from the document on the left toward the index on the right.",
  "svg": "<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 240 60\"><path d=\"M20 30H220\" stroke=\"#85857b\" stroke-width=\"2\"/><circle cx=\"20\" cy=\"30\" r=\"8\" fill=\"#c6f135\" stroke=\"#477210\" stroke-width=\"2\"><animate attributeName=\"cx\" values=\"20;220;20\" dur=\"4s\" repeatCount=\"indefinite\"/></circle></svg>"
}
```

### Charts

An `arto-chart` fence draws a bar, line, area or point chart from inline data, using a
small subset of Vega-Lite. Arto draws it as an SVG in the reader's theme colours and
generates a data table below it as the fallback, so there is no `version` or
`fallback_markdown`. The title, description and table supply searchable text; excerpts
skip charts. Use a chart rather than a hand-drawn SVG for data, and state the takeaway in
`description` or the surrounding prose.

- Keys: `title` (required, one line, 1–200 characters), `description` (optional plain
  text, max 500 characters), `data` (`{"values": [rows]}`), `mark` and `encoding`.
  `$schema`, `width` and `height` are accepted and ignored. Any other key (transforms,
  scales, axes, tooltips, `data.url`) is rejected.
- `mark`: `"bar"`, `"line"`, `"area"` or `"point"`, as a string or `{"type": "bar"}`.
- `data.values`: 1–500 rows; each row is an object with at most 20 fields whose values
  are strings, numbers, booleans or null. No external data.
- `encoding.x`: `{"field", "type", "title"}` with type `nominal`, `ordinal`,
  `quantitative` or `temporal`. Bars need a nominal, ordinal or temporal x. Categories keep
  the data's order; temporal values (`"YYYY"`, `"YYYY-MM"`, `"YYYY-MM-DD"` or RFC 3339)
  sort by time.
- `encoding.y`: `{"field", "type": "quantitative", "title"}`. Values are numbers, or
  null for a gap.
- `encoding.color` (optional): `{"field", "type": "nominal", "title"}`, at most 6 series
  (distinct values). It adds a legend. Bars and areas stack by series; lines and points
  draw one series each.
- One row per x value and series: aggregate (for example, sum) repeated pairs before
  charting. `title` on a channel names its axis or legend; the field name is the default.

```arto-chart
{
  "title": "Deploys per week by team",
  "description": "Web overtook API in the second week.",
  "data": {"values": [
    {"week": "2026-10-05", "team": "API", "deploys": 4},
    {"week": "2026-10-05", "team": "Web", "deploys": 2},
    {"week": "2026-10-12", "team": "API", "deploys": 3},
    {"week": "2026-10-12", "team": "Web", "deploys": 5}
  ]},
  "mark": "bar",
  "encoding": {
    "x": {"field": "week", "type": "temporal", "title": "Week"},
    "y": {"field": "deploys", "type": "quantitative", "title": "Deploys"},
    "color": {"field": "team", "type": "nominal", "title": "Team"}
  }
}
```

For an SVG used as an ordinary image or cover, call `upload_image` with its bytes and
required alt text instead. The same SVG rules apply. Uploaded SVGs render with static
variants under reduced motion; `/media/{id}.svg?motion=reduce` returns that static variant.

If saving fails, use the component number and field in the error to repair that fence,
then retry. Before publishing, inspect the default view, each control, narrow-screen layout,
both themes, reduced motion, and the fallback. Validation does not prove custom code correct.

## Not supported

- **Raw HTML is stripped** outside dedicated component fences in pages, slide decks and
  HTML explanations. In Markdown documents, raw HTML is a validation error.
- No arbitrary scripts or embedded web pages in the body. Self-contained scripts belong
  in `arto-interactive` fences; external videos and widgets remain links.
- No math rendering (LaTeX shows as text). Upload a rendered PNG instead.
- Images must use an `http(s)` URL or an uploaded `/media/…` path. Invalid paths cause
  a Markdown document to fail validation. Other formats keep the image's alt text.

## HTML artifacts

The sandbox blocks external embeds and generated-file saving. Blank descendant frames inherit
its restrictions; a permitted HTTPS response may still be fetched before a download is denied.

Set `format: "html"` when the result should be a full-page interactive document or tool,
rather than a section inside a page. Send its complete source in `artifact_html`, not in
`body_markdown`. The source includes explicit `<html>`, `<head>` and `<body>` elements, inline
styles and scripts, and any HTTPS library references. It is stored exactly as submitted and
returned by `get_artifact`; it is not returned by `list_artifacts`.

Keep `body_markdown` as a useful explanation of what the artifact does, how to use it and its
main conclusions. The explanation supplies search, excerpts and word counts; executable HTML,
CSS and JS are excluded. Readers can open **Read explanation** from the floating Arto menu.
Give the artifact a clear title and summary so its library row and link preview describe the experience before it runs.

An HTML artifact keeps the same personas, publishing, visibility, revisions and URLs as other
artifacts. The library labels it **html**. Its page shows the document in a
sandboxed iframe beside the explanation, and the owner's controls (source, revisions, status,
visibility) sit outside the frame. In focus, and for signed-out readers, the document fills the
window and Arto's fixed menu offers Reload, Read explanation, Theme and Copy link. Agents create
and edit through MCP; there is no browser HTML editor.

### Runtime contract

- Inline scripts and CSS, HTTPS libraries/assets, data/blob images and HTTPS public API calls
  are allowed. Pin dependency versions. Prefer browser-ready ES modules or bundled scripts;
  there is no package installation, compilation, eval or build step.
- Any HTTPS domain is allowed, without a domain declaration. Requests go directly from the
  reader's browser. API responses must support browser CORS from the sandbox's opaque
  (`null`) origin. Arto provides no network proxy, API keys, secrets or authenticated app API.
- External scripts can read the entire artifact and reader input, even when the artifact is private.
  Do not include credentials or sensitive information that those scripts should not receive.
- The sandbox has no parent DOM, Arto session, localStorage or other app-owned persistent
  state. Interaction state resets on reload. It does not permit nested frames, objects,
  workers, form navigation, popups, generated-file downloads or top-page navigation.
  Arto exposes no clipboard bridge or privileged browser permissions.
- File selection remains browser-controlled: if a reader explicitly selects a local file in
  an authored file input, artifact code can read it. This is not an Arto upload or persistence API.
- Render useful initial HTML. Show loading, empty and error states for remote data; API/CDN
  failures should leave the explanation and menu useful. Reload restarts the document; a
  sandbox is not a CPU/memory limit and cannot guarantee recovery from a script's infinite loop.
- Use absolute HTTPS URLs for external resources and root-relative `/media/…` URLs for uploaded
  images. Do not depend on relative filesystem assets. Native anchor links within the document
  work; use the Arto menu for app navigation.

### Optional CSS kit v1

Opt in with `<html data-arto-kit="v1">`. Arto injects the versioned stylesheet, fonts and
theme variables; do not add a CDN or stylesheet link for the kit. The kit follows the current
light/dark theme and reduced-motion preference. Custom CSS may extend or replace its appearance;
omit the attribute for a fully custom design. No framework or JavaScript component system is
required.

Use semantic HTML and these classes:

| Class | Building block |
| --- | --- |
| `artifact-layout` | Page width and padding. |
| `artifact-stack`, `artifact-row`, `artifact-grid` | Vertical rhythm, wrapping rows and responsive panels. |
| `artifact-panel` | Bordered surface with padding. |
| `artifact-button`, `artifact-button--primary` | Default and primary buttons or links. |
| `artifact-field` | Label wrapper containing an input, select or textarea. |
| `artifact-stat`, `artifact-stat__label`, `artifact-stat__value` | Labelled statistic. |
| `artifact-table` | Scroll wrapper containing a native table. |
| `artifact-tabs` | Navigation links to section anchors; author any enhanced tab behavior. |
| `artifact-disclosure` | Native `details` with `summary`. |
| `artifact-muted` | Secondary text. |

The theme variables are the existing `--color-*`, `--font-sans`, `--font-mono`, `--text-*` and
`--spacing-1` through `--spacing-8` roles. Prefer meaningful roles, visible focus, labelled controls,
responsive layouts and text alternatives to charts. Keep the kit's square surfaces, hairlines and
one primary action. Author CSS and visual content may have their own design.

The root receives `data-scheme="light|dark"` and `data-reduced-motion="true|false"`, including for
custom documents. Listen for `window`'s `arto:environment` event with `detail.scheme` and
`detail.reducedMotion` to redraw canvas/SVG or stop JS animation. Kit CSS suppresses animation and
transitions for reduced motion; authored JavaScript must honor the preference itself.

Complete `artifact_html` example, with a useful initial view and no external dependencies:

```html
<!doctype html>
<html lang="en" data-arto-kit="v1">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Monthly savings</title>
</head>
<body>
  <main class="artifact-layout artifact-stack">
    <h1>Monthly savings</h1>
    <p class="artifact-muted">Estimate a year's savings before interest.</p>
    <section class="artifact-panel artifact-stack" aria-labelledby="estimate">
      <h2 id="estimate">Your estimate</h2>
      <label class="artifact-field">Monthly amount
        <input id="monthly" type="number" value="100" min="0" step="10">
      </label>
      <p class="artifact-stat"><span class="artifact-stat__label">Annual amount</span>
        <output class="artifact-stat__value" id="annual" for="monthly">1200</output>
      </p>
      <details class="artifact-disclosure"><summary>How this works</summary>
        <p>Monthly amount multiplied by twelve. Interest and tax are excluded.</p>
      </details>
    </section>
  </main>
  <script>
    const monthly = document.getElementById("monthly");
    const annual = document.getElementById("annual");
    monthly.addEventListener("input", () => {
      annual.value = String(Math.max(0, Number(monthly.value) || 0) * 12);
    });
  </script>
</body>
</html>
```

Send this with `format: "html"` and an explanation such as: "Adjust the monthly amount to
estimate annual savings. The calculation multiplies by twelve and excludes interest and tax."

To edit, read `get_artifact`, then replace `artifact_html` and/or `body_markdown` with
`expected_version` and an `edit_note`. Entering HTML format requires source in the same update.
To convert an artifact back to a page or slides, explicitly send `artifact_html: ""` with
the new format; earlier revisions retain the old HTML source.

## Design previews

Set `format: "design"` to show the user a UI before you build it, or to explore alternatives
with them. They open one link on a phone, tablet or computer and switch screens, options,
widths and theme there. Send one complete HTML document in `artifact_html` and tag its parts:

```html
<header>Shared by every screen</header>
<main data-screen="Find a hut" data-option="A: List first">…</main>
<main data-screen="Find a hut" data-option="B: Map first">…</main>
<main data-screen="No beds left">…</main>
```

- `data-screen` names one page or state. Use 1 to 24 screens, in the order to review them.
- `data-option` marks alternatives of the same screen, up to 6, as `A: Short name`. Leave it
  out when there is only one version.
- Names are one line of up to 60 characters. Tagged elements cannot contain each other.
- Everything outside tagged elements (styles, scripts, a shared header) stays on every screen.

Arto loads one screen at a time and removes the others, so a script must accept that elements
of other screens are missing. It shows each screen at phone (390 × 844), tablet (768 × 1024)
and desktop (1440 × 900) width, one at a time or side by side. Do not draw device frames, width
switches, option tabs or notes to the reviewer in the design; Arto and `body_markdown` do that.

Make a preview worth reviewing:

- **Responsive:** write one layout with media queries and check it at 390, 768 and 1440 px.
  `100vh` is the height of the screen being shown. Never fix the width of the page.
- **Real states:** include the empty, error, loading, long-text and success screens that would
  change the decision, not only the ideal one.
- **Real content:** use plausible names, numbers and copy from the product. No lorem ipsum.
- **The product's own look:** reuse its colours, type, spacing and components when it has them.
  When a design skill (such as impeccable) guides the work, follow it and publish its output here
  instead of leaving local files.
- **Both themes:** the root gets `data-scheme="light"` or `"dark"`. Style dark with
  `:root[data-scheme="dark"]`. Skip it only if the product has one theme.
- **Distinct options:** make two or three that differ in structure or priority, not in colour.
  Give shared parts to all of them so the difference is what the user compares.

The HTML artifact runtime contract applies: inline or HTTPS styles, scripts and fonts, a
sandbox, no storage. The optional CSS kit is for documents in Arto's look; leave it out of a
product design. The design cannot switch screens in Arto, so keep links between them inert (`href="#"` or a button).

In `body_markdown` say what the design is for, what differs between options, which one you
recommend and why, and what you need decided. It is searchable and opens as **About**.

Run `check_artifact` first. It returns `validation.screens` with each `key`.{{if not .Local}} Add
`?screen=KEY&option=KEY` to the artifact's `url` to link to one, and `&width=phone`, `tablet` or
`desktop`, `&theme=dark` or `&compare=widths`, `options` or `screens` to choose how it opens.{{end}}
Give the user the link and ask for a decision. **Copy reference** in the viewer gives them a line
such as `“Hut booking” v3, screen “Find a hut”, option B: Map first, phone 390px, dark` to paste
back. Read `get_artifact` for that version, then update the same artifact with `expected_version`
and an `edit_note` so the link keeps working and revisions show what changed.

## Slides

Set `format: "slides"` and write the deck in `body_markdown` (at least 1, max 100 slides).
Separate slides with `---` on its own line. Leave a blank line above it or the preceding
text can become a heading. A rule inside a list or blockquote stays there. Arto drops
empty slides.

Arto chooses the layout from ordinary Markdown. Use the headings as your outline: read
them in order to check that the talk goes from a question to a concrete takeaway.

- **Cover:** Use just a heading and one short paragraph on the first slide.
- **Section:** Use a heading alone, such as `## The recovery drill`.
- **Content:** Follow a heading with one list of short points or steps.
- **Quote, visual or code:** Give one blockquote, one image, one `arto-chart` or `mermaid`
  fence, or one fenced code block its own slide. Each can have a heading above it.
- **Standard:** Mix paragraphs, lists, diagrams and component fences as needed.

For example, a cover, a checklist and a closing quote:

```markdown
# Can we restore last night's backup?

We have 15 minutes to bring the orders database back online.

---

## Rehearse the restore

1. Start the timer.
2. Restore into an empty test database.
3. Look up the last order before the backup.

---

## When to stop the clock

> Stop when you can read the order, not when the restore command exits.
```

Readers can scroll through the deck or present one slide at a time. Keep each slide
readable on one screen. If it overflows, split the idea across slides, trim code to
the relevant lines or simplify the diagram. Keep labels legible without zooming.

Anyone who can read the deck can view and download its source, including HTML comments.
Keep private speaker notes out of `body_markdown`.

To convert an existing artifact, send `format: "slides"` and the body with `---` separators
in the same `update_artifact` call.

## Images

1. Call `upload_image` with base64 data (raw or a `data:image/…;base64,` URI) and `alt`.
   Supported: PNG, JPEG, GIF, WebP, self-contained SVG; max 5 MiB and 16384 px per side.
   Identical content is de-duplicated (SVG is canonicalized): uploading it again returns
   your existing image.
2. Paste the returned `markdown` (`![alt](/media/…)`) where the image belongs. The site-relative
   path keeps working if the domain changes.
3. `alt` is required and should describe what the image shows for someone who cannot see it
   ("Flame graph: 60% of CPU in JSON encoding"), not "screenshot". Max 300 chars.
4. Send `filename` with a short descriptive name (`service-topology.png`). It titles the image in
   the media library.
5. Optionally set `cover_image_url` to an uploaded path (ideally 1600x672 or wider at about
   2.4:1). It heads the artifact and its link preview.

Prefer text over screenshots of text: put code, logs and config in code blocks.

## Editing etiquette

- Always `get_artifact` first and pass its `version` as `expected_version`. If another edit
  landed in between you get a conflict: fetch again, re-apply your change to the new body,
  and retry. Never blindly overwrite.
- `update_artifact` is partial: omitted fields stay unchanged. Send only what changes.{{if .Teams}}
- Update only the user's own artifacts (`mine: true`). For a teammate's artifact, create a new one or ask the user.{{end}}
- Add an `edit_note` (max 500 chars) saying what changed and why ("Fix wrong flag in step 3").
  Every edit is kept as a revision.
- Keep the artifact's persona and voice. Fix what was asked; never rewrite an artifact wholesale or
  change its argument unless the user asked for that.
- Changing the title regenerates the slug; old links still resolve by artifact ID.
- To put away an artifact the user is done with, call `archive_artifact`, only when they ask.
  It leaves the library, search and `list_artifacts`, while its links, collections and
  version stay as they are. Find it with `archived: "only"` and restore it with `archived: false`.
- To unpublish, set `status: "draft"`. {{if .Local}}The owner can delete artifacts in the library.{{else}}Deleting is admin-only.{{end}}

## Style

- Lead with the point: the first paragraph says what the artifact shows and why it matters.
- Short paragraphs (2–4 sentences), descriptive `##` sections, lists for steps.
- Explain *why*, not just *what*: trade-offs, failure modes, measurements with units and setup.
- Be concrete: versions, commands, numbers, error messages verbatim.
- Link sources, docs and prior art; set `canonical_url` when the artifact originally appeared
  elsewhere.
- No filler intros, no marketing tone, no closing "In conclusion".

# Local agent commands

Run these commands as the OS user who installed Arto. They start or reuse the
private Unix socket service, including on a headless host or before the
desktop has opened. The service binds the installation owner without a token
or sign-in. The commands work offline. See the [Quick start](../site/src/pages/docs/quick-start.mdx).
Use `arto-dev` for a dev installation.

## Set up agents

The `arto` skill lives in [this repository](../skills/arto/SKILL.md). Once
the repository is public, install it with the skills CLI, then invoke `/arto`
in Claude Code or `$arto` in Codex:

```sh
npx skills add flexdinesh/arto --skill arto -g
```

Run `npx skills update -g arto` to refresh the installed skill. Run
`arto setup agents` and add or replace the printed `## Arto` block in
`~/.claude/CLAUDE.md` or `~/.codex/AGENTS.md`. The skill and optional stdio
MCP commands go to stderr. The installer prints the setup guide after every
install and update. The desktop shows it in **Settings > Agents**. See
[Connect your agent](../site/src/pages/docs/agents.mdx#add-instructions) for the block.

Arto Dev has no skill. `arto-dev setup agents` prints instructions that use
`arto-dev`.

The installer installs no skills and leaves Claude Code and Codex MCP settings
alone. On install, update and uninstall it removes the unedited `arto-local`
(or `arto-dev-local`) copies that earlier installers recorded in
`~/.config/arto/local-skills/manifest.json`, warns about edited copies and
keeps them, then deletes the record.

For hosted publishing, use the [CLI with OAuth](#use-the-cli-with-hosted-arto)
or the [hosted marketplace plugin](plugins.md).

## Read the guide and find a persona

The welcome page uses these commands:

```sh
arto guide
arto persona list --json
arto artifact list --limit 5 --json
```

`arto guide` prints Markdown. Use `arto guide --json` for an object with a
`markdown` field. All other authoring commands return one JSON object by
default. Errors go to stderr and exit nonzero. Use `--help` after a command to
see all flags. If the user service manager is unavailable, run
`arto service run` in another terminal.

## Create and edit artifacts

Choose a handle from `arto persona list --json`. These examples use the
initial `personal` handle and shell variables for IDs and versions.

```sh
arto artifact create --persona personal --title "Release notes" --status draft --body-file notes.md --json
arto artifact check --format markdown --body-file runbook.md --json
arto artifact create --persona personal --format markdown --body-file runbook.md --json
arto artifact check --format mermaid --body-file flow.mmd --json
arto artifact create --persona personal --format mermaid --body-file flow.mmd --json
arto artifact create --persona personal --format slides --title "Demo" --body-file - --json < slides.md
arto artifact create --persona personal --format html --title "Dashboard" --body-file readme.md --html-file - --json < dashboard.html
arto artifact create --persona personal --format design --title "Settings redesign" --body-file readme.md --html-file design.html --json
arto artifact check --format txt --file handover.txt --json
arto artifact create --persona personal --format txt --status draft --file handover.txt --json
arto artifact check --format log --file worker.log --json
arto artifact create --persona personal --format log --status draft --file worker.log --json
arto artifact check --format json --file result.json --json
arto artifact create --persona personal --format json --status draft --file result.json --json
arto artifact check --format csv --file report.csv --json
arto artifact create --persona personal --format csv --status draft --file report.csv --json
arto artifact check --format image --file diagram.png --alt-text "Service topology" --json
arto artifact create --persona personal --format image --status draft --file diagram.png --alt-text "Service topology" --json
arto artifact get --id "$artifact_id" --json
arto artifact update --id "$artifact_id" --expected-version "$version" --body-file notes-v2.md --edit-note "Clarify the rollout" --json
arto artifact list --query rollout --format page --status draft --visibility private --persona personal --limit 20 --offset 0 --json
arto artifact archive --id "$artifact_id" --json
arto artifact list --archived only --json
arto artifact unarchive --id "$artifact_id" --json
```

`artifact check` validates the proposed content without saving it. Inspect the JSON
`valid` field and fix errors before writing. `validation` reports the title,
its origin, the primary metric and findings. `--title` overrides a leading H1,
HTML head title or filename. With stdin, supply `--title` or a safe `--filename`
if the source cannot supply a title.

For `--format mermaid`, pass one raw, unfenced diagram to `--body-file`. The original file, including comments, is available to every reader.

`--body-file` reads Markdown for pages, documents, slide decks and the searchable
explanation for HTML artifacts and design previews. `--html-file` reads the complete HTML document.
Either can read stdin with `-`, one per command. When switching away from HTML or a design preview,
pass `--html-file ''` in the same update. Omitted update fields retain their
values. A source replacement keeps the stored title. Pass a nonempty `--title`
to rename. Empty summary, cover or canonical values clear those fields. An
empty slug regenerates it. Read the latest `version` using `artifact get`, then pass it via
`--expected-version`. On a conflict, read the new source and reapply your edit.

Readers see an authored summary in Details, library search hits and Preview rows. Preview
rows also show the cover, the image or the Mermaid diagram, or a sketch of the format. Search uses rendered
prose from Page, Markdown and Slides, Mermaid labels, and the explanation for HTML and design previews.
TXT, Log, JSON, CSV and Image library search use title, summary, persona and filename. See [TXT and Log artifacts](text-files.md), [JSON artifacts](json-files.md), [CSV sheets](csv-files.md) and [Standalone image artifacts](image-files.md)
for file check, create, replacement and verified download examples through the
local CLI, hosted CLI and MCP.

For file inputs, choose `--format` and use `--file`. Use `--file-name` for a
download basename when the input comes from stdin. Review `file_validation`
before saving. A file source replacement or metadata edit requires the latest
`--expected-version`. Use `artifact get --id ID --output NEW_PATH --json` to
save a verified original. If the version changes during retrieval, run get
again. If the original is unavailable, follow the [storage recovery procedure](storage.md#recover-an-unavailable-original).

Report the returned `url` or `admin_url` and the stable `id`. Draft and
published links use `arto://artifact/<id>`, or `arto-dev://artifact/<id>` for
Arto Dev. They open the installed desktop on this machine. Publishing marks
the artifact ready to read in the local library. Headless users can use the
ID with `artifact get` to retrieve `body_markdown` and, for HTML and design previews, `artifact_html`.
With [desktop notifications](desktop.md#publish-notifications) enabled, an
agent's first publish can trigger a native alert after the desktop quits.

## Upload an image

```sh
arto image upload --file diagram.png --alt "Service and worker topology" --json
```

Use `--file -` to pipe image bytes. Paste the returned `markdown` into your
source or pass `path` to `--cover-image-url`. The `path` is the library's
`/media/` path. The result also includes the image ID and detected type.

## Connect an MCP client

Register stdio MCP explicitly in clients that support it. Use `arto` as the
executable and `mcp` as its only argument.

```sh
claude mcp add --scope user --transport stdio arto-local -- arto mcp
codex mcp add arto-local -- arto mcp
```

For a dev installation, use `arto-dev-local` as the server name and `arto-dev mcp`
as the command. Register only when you want stdio MCP. Use the installed
executable's absolute path if the agent client lacks it on PATH.

The process uses stdout for MCP messages only. It exposes the tools
`get_artifact_guide`, `list_personas`, `check_artifact`, `create_artifact`, `get_artifact`, `list_artifacts`,
`update_artifact`, `archive_artifact`, `list_groups`, `get_group`, `change_group`, `begin_artifact_upload`, `put_artifact_chunk`,
`abort_artifact_upload`, `read_artifact_file` and `upload_image`, plus the Markdown resources `arto://guide`
and `arto://personas`. Use base64 image bytes in MCP and local files or stdin
in the CLI. Both apply the same domain limits, validation and version checks.

## Use the CLI with hosted Arto

Sign in with the exact origin configured as the instance's `base_url`. Open
the URL printed by `arto auth login` in a browser on the machine running the
CLI and approve the connection. HTTPS is supported for hosted instances. HTTP
is available on loopback for development.

```sh
arto auth login --url https://arto.example.com
arto guide --url https://arto.example.com
arto persona list --url https://arto.example.com
arto artifact list --limit 5 --url https://arto.example.com
arto auth logout --url https://arto.example.com
```

Hosted and local CLI commands share the title rules and validation receipt.
Pass `--url` on each hosted command. Commands without it use your local library.
The CLI stores OAuth credentials privately per origin and renews access as
needed. Subsequent commands run without a browser until the connection needs
approval again. `auth logout` revokes that connection. Hosted command results
use the hosted account's visibility rules. Published artifacts return a reading
URL of the form `/p/{slug}--{id}`. Use the stable `admin_url` (`/p/{id}`) for drafts.

| MCP tool | CLI command |
| --- | --- |
| `get_artifact_guide` | `arto guide` |
| `list_personas` | `arto persona list` |
| `check_artifact` | `arto artifact check` |
| `create_artifact` | `arto artifact create` |
| `get_artifact` | `arto artifact get` |
| `list_artifacts` | `arto artifact list` |
| `update_artifact` | `arto artifact update` |
| `archive_artifact` | `arto artifact archive`, `arto artifact unarchive` |
| `list_groups` | `arto group list` |
| `get_group` | `arto group get` |
| `change_group` | `arto group create`, `edit`, `add`, `remove`, `move`, `access`, `remove-unavailable`, `delete` |
| `begin_artifact_upload`, `put_artifact_chunk`, `abort_artifact_upload` | `arto artifact create` or `update` with `--file` |
| `read_artifact_file` | `arto artifact get --output NEW_PATH` |
| `upload_image` | `arto image upload` |

Add a CLI equivalent and update this table when adding an MCP tool.

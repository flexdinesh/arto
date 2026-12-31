# Deployed agent plugins

The marketplace plugin connects Claude and ChatGPT/Codex to hosted Arto over
HTTP MCP with OAuth. For a self-hosted deployed server, see
[manual OAuth setup](../site/src/pages/docs/agents.mdx#on-your-server).
See [ADR 0015](adr/0015-agent-plugins.md) and [ADR 0020](adr/0020-plugin-repository-and-directories.md).

For Arto Desktop or headless Arto, users install the `arto` skill from this
repository with `npx skills add flexdinesh/arto --skill arto -g`. It uses the
credential-free CLI, and stdio MCP registration is optional. See
[AI agent setup](../site/src/pages/docs/agents.mdx) and
[local agent commands](local-agents.md).

## Agent instructions

**Settings > Connected apps** on a deployed instance shows the `claude mcp add`
and `codex mcp add` commands for its `/mcp` URL and these instructions to add
to a global `~/.claude/CLAUDE.md` or `~/.codex/AGENTS.md`. The text lives in
`internal/agentsetup`; an `mcpserver` test fails if it names a tool or field
that does not exist.

```markdown
## Arto

Use the arto MCP tools to publish pages, Markdown documents, Mermaid diagrams, slide decks, HTML artifacts, design previews, TXT files, log snapshots, JSON files, CSV sheets and standalone images to my Arto account. Call `get_artifact_guide` once per session and follow it.

Core workflow:
1. `list_personas` - Pick a persona
2. `upload_image` - Upload each image, paste the returned markdown
3. `check_artifact` - Check the effective title and source before writing
4. `create_artifact` - Create (omit `status` to publish, `"draft"` for a draft)
5. `get_artifact`, then `update_artifact` with `expected_version` - Edit
6. Report the returned `url`
```

## Where things live

| What | Where |
| --- | --- |
| Plugin, marketplaces, logo | [flexdinesh/arto-plugins](https://github.com/flexdinesh/arto-plugins) (public) |
| MCP server, OAuth | this repo: `/mcp`, `internal/oauthserver` |
| Privacy, terms | the pages the operator links with `site.privacy_url` and `site.terms_url` |
| OpenAI domain check | `/.well-known/openai-apps-challenge`, token from `[openai] apps_challenge` |
| Support | GitHub issues on `arto-plugins` |

## How each client gets it

| Client | Install | Mobile |
| --- | --- | --- |
| Claude Code CLI | `claude plugin marketplace add flexdinesh/arto-plugins`, `claude plugin install arto@arto` | n/a |
| Claude web/desktop | Customize > Plugins > Add > Add marketplace > `flexdinesh/arto-plugins`; or from the directory once listed | uses what the account installed (skills + remote MCP) |
| Codex CLI/desktop | `codex plugin marketplace add flexdinesh/arto-plugins`, `codex plugin add arto@arto` | n/a |
| ChatGPT web/mobile | only from OpenAI's plugin directory | same, once listed |

Mobile apps install nothing themselves. Only skills and remote HTTP MCP servers work there: no
hooks, no local (stdio) servers, no variables in the MCP URL.

## Server contract (keep these true)

- `<base_url>/mcp`, streamable HTTP; unauthenticated requests get `401` with
  `WWW-Authenticate` pointing at protected resource metadata.
- OAuth: authorization code + PKCE S256, dynamic client registration and client metadata
  documents, refresh tokens. Any `https` redirect URI is accepted at registration
  (Claude: `https://claude.ai/api/mcp/auth_callback`).
- Every tool has a `title` and `readOnlyHint` or `destructiveHint`; read and write tools stay
  separate; tool names at most 64 characters. Both directories check this.
- Each OAuth connection acts as one user in one team, picked on the consent page; reconnecting
  switches team. `get_artifact` and `list_artifacts` return `author` and `mine`; `list_artifacts`
  takes `scope` (`mine`|`team`) and `archived` (`exclude`|`include`|`only`); with teams on, visibility accepts `team` and `list_personas`
  returns `team {slug, name}`.
- Visibility values are `private`, `link` and, with teams on, `team`. `unlisted` is a validation
  error naming the allowed values; update the plugin to 0.5.0 or later.
- Discovery lists the artifact tool names. Direct calls using the previous post tool names
  also work for existing clients.
- OpenAI scans the MCP server daily; a tool change ships to ChatGPT users without a new upload,
  and may trigger review.

## Shared authoring operations

Local adapters can construct `agentops.Service` with the posts and media services and a
mode-specific `Links` implementation. Call `GetPostingGuide`, `ListPersonas`,
`CreatePost`, `GetPost`, `ListPosts`, `UpdatePost` and `UploadImage` with the typed
inputs and results in `internal/agentops`. Supply `Caller{UserID, TeamID, Via}` from trusted
service context. The operation payloads contain only tool fields. For the personas
resource, render `ListPersonasResult.Markdown()`.

CLI and stdio MCP can use [agent-contract.json](../internal/mcpserver/testdata/agent-contract.json)
to check operation names, input fields, required fields, result fields and resources.
The deployed adapter checks this same fixture through MCP discovery.

## Every plugin change

- Bump `version` in both manifests (`plugins/arto/.claude-plugin/plugin.json`,
  `plugins/arto/plugin.json`); Claude updates installs only when it changes.
- Run `claude plugin validate plugins/arto`.
- Anthropic: each version is validated, scanned and published by a reviewer (unless auto-publish
  is on). OpenAI: skills or metadata changes need a new zip upload and review.
- Renaming an MCP tool or field: update `arto-plugins` skills in the same release; nothing in this
  repository tests them.

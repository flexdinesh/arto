# 0015. Agent plugin for Claude Code and Codex

Status: accepted; repository layout superseded by [ADR 0020](0020-plugin-repository-and-directories.md)

## Context

Agents connect to arto by adding the MCP URL by hand (`claude mcp add`, `codex mcp add`) and
learn the workflow from the server instructions. Claude Code and Codex both install plugins from a
Git marketplace: a manifest, an MCP server definition and `skills/<name>/SKILL.md`. The server
already offers everything a plugin's remote MCP server needs: streamable HTTP, OAuth with PKCE,
dynamic registration and client metadata documents ([ADR 0007](0007-mcp-oauth.md)).

The clients differ. Claude Code expands `${VAR:-default}` and `${user_config.*}` in a plugin MCP
URL; Codex expands nothing there and names tools without a plugin prefix. Codex reads a portable
root `plugin.json` (agent-plugins schema) before `.claude-plugin/plugin.json`, and its own
marketplace at `.agents/plugins/marketplace.json`.

## Decision

- One plugin, `plugins/arto`, in this repository, which is also its marketplace for both clients.
  No server code changes.
- Per-client manifest and MCP file in the same directory: Claude reads `.claude-plugin/plugin.json`
  and `.mcp.json`; Codex reads `plugin.json` and `mcp.json`. Both share `skills/`.
- Claude's URL is `${ARTO_URL:-<prod>}/mcp`: users get prod without a prompt;
  developers select staging or localhost per session. Codex is pinned to prod; other instances are
  added next to it with `codex mcp add`.
- Skills `publish` and `setup` only order tool calls and point at sign-in. The server instructions
  and posting guide stay the single source of rules and limits; skills name tools by bare name.
  `publish` keeps the server's default status (published).
- Manual semver, the same in both manifests. Claude Code updates installed plugins only when it
  changes.
- `internal/mcpserver/plugin_test.go` checks manifests, URLs, marketplaces and that every
  backticked identifier in a skill is a tool or tool field the server exposes.
- Public directory listings (Anthropic, OpenAI) are deferred.

## Consequences

- The repository was private then, so only collaborators could add the marketplace.
- A forgotten version bump leaves Claude users on old skills.
- Plugins install from the default branch, so skills can run ahead of prod, which deploys only
  when a staged `main` commit is promoted. Thin skills keep that drift harmless.
- Codex users of other instances cannot reuse the plugin's MCP server; its skills still work with a
  manually added server.
- A directory listing will need an icon, a privacy policy URL and, for OpenAI, domain verification
  at `/.well-known/openai-apps-challenge`.

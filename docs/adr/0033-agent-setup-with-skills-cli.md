# 0033: Agent setup with the skills CLI and AGENTS.md instructions

Status: accepted. Date: 2026-12-09.

## Context

The local installer wrote an embedded `arto-local` skill (`arto-dev-local` for Dev) into
`~/.claude/skills` and `~/.agents/skills`, tracked by a manifest with an opt-out. That reached only
Claude Code and Codex, needed ownership bookkeeping, and gave agents nothing outside a skill
invocation. Tools such as agent-browser instead publish a skill for the
[skills CLI](https://github.com/vercel-labs/skills) (`npx skills add`, which installs into many
agents) and recommend a short section for the user's global `AGENTS.md` or `CLAUDE.md`. This
repository is becoming public, so it can host the skill. `flexdinesh/arto-plugins` stays the
hosted plugin ([ADR 0020](0020-plugin-repository-and-directories.md)).

## Decision

- **Skill in this repository.** `skills/arto/SKILL.md` is a static skill named `arto` for the
  stable `arto` CLI. Users install it with `npx skills add flexdinesh/arto --skill arto -g`. Arto
  Dev has no skill.
- **The installer installs no skills.** `arto setup skills` and the opt-out are gone; `--no-skills`
  is accepted with a deprecation warning and does nothing. On install, update, recovery and
  uninstall, `localskills.RemoveLegacy` removes the copies earlier installers recorded when they
  are unedited, warns about and keeps edited or linked ones, and deletes the manifest.
- **Instructions everywhere.** `internal/agentsetup` holds the text: the skill command, the
  local instructions (for `arto` or `arto-dev`), the hosted instructions (MCP tools), and the
  stdio and HTTP MCP commands. The installer prints the local instructions after every install
  and update, `arto setup agents` prints them on stdout (commands on stderr), local
  **Settings > Agents** shows them with the skill and stdio MCP commands, and deployed
  **Settings > Connected apps** shows the hosted instructions and MCP commands for the
  instance's own `/mcp`.

## Consequences

- Existing users lose the installer's skill on upgrade until they run the printed `npx` command.
- `npx skills add flexdinesh/arto` works only while the repository is public.
- README, `docs/install.md` and `docs/plugins.md` repeat the text verbatim; `agentsetup` tests fail
  on drift, an `mcpserver` test checks the hosted instructions name real tools and fields, and e2e
  runs the skill's CLI examples.

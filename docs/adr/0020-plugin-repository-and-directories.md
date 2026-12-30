# 0020: Plugin repository and directory listings

Status: accepted. Date: 2026-11-12. Supersedes the repository layout of
[ADR 0015](0015-agent-plugins.md); its client split and skill rules stand.

Privacy and Terms later moved to the signed-in Profile settings, then to links each operator sets
(`site.privacy_url`, `site.terms_url`, [ADR 0064](0064-opt-in-rate-limits.md)), replacing the public
URLs below.

## Context

The arto repository was private then, so its in-repo plugin marketplace only worked for collaborators.
The public copy in [flexdinesh/arto-plugins](https://github.com/flexdinesh/arto-plugins) had
already diverged (prod-pinned Claude URL, license, newer skills). Mobile apps install nothing
themselves: Claude mobile uses plugins added on claude.ai or desktop, and ChatGPT mobile uses only
plugins from OpenAI's directory. Both directories want a privacy policy and terms URL; OpenAI also
verifies the MCP domain at `/.well-known/openai-apps-challenge`.

## Decision

- `flexdinesh/arto-plugins` is the only plugin source. This repository drops `plugins/`, its
  marketplaces and `internal/mcpserver/plugin_test.go`.
- Both MCP files pin one hosted instance's `/mcp`; other instances are added with `claude mcp add` /
  `codex mcp add`.
- The web app serves `/privacy` and `/terms` (static, public, linked from the footer) and, when
  `ARTO_OPENAI_APPS_CHALLENGE` is set, that token at `/.well-known/openai-apps-challenge`.
- Directory reviewers get member accounts created by hand from console invites.

## Consequences

- No test here keeps plugin skills in step with MCP tool names; renaming a tool or field needs a
  manual check of `arto-plugins` skills.
- The legal pages name the operator, so other instances show them unchanged.
- Steps to list and maintain the plugin are in [docs/plugins.md](../plugins.md).

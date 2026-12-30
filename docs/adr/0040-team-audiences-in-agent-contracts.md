# 0040 Team audiences in agent contracts

Status: superseded by [0042](0042-teams.md) (tokens act as one team; agents read the
team's team-visible artifacts; `unlisted` becomes `link`). Date: 2026-12-12.

## Context

Authors can share a published artifact read-only with one shared team
([ADR 0039](0039-artifact-team-audiences.md)), behind `[teams] enabled` and only through the
human-only `posts.SetTeamAudience`. Agent tools (hosted MCP, the hosted CLI over it, the local
private socket and stdio) still described visibility as private or unlisted, and a team post
would have surfaced as an unexplained `team` or as a misleading link. The first release keeps
sharing a person's choice in the web app.

## Decision

- **Read the effective audience, never set it.** No new tools; `get_artifact`, `list_artifacts`
  (incl. its full-text query) and `update_artifact` stay owner-scoped. Agents never share, never
  read artifacts others shared with their teams, and never act for a teammate.
- **Teams on (hosted, `[teams] enabled`).** Owner results (`create_artifact` and
  `update_artifact` summaries, `get_artifact`, `list_artifacts` items) report `visibility: "team"`
  with `team: {id, name}`, present only then. Names come from a consumer-side
  `agentops.TeamNames` that composition wires to `identity.TeamNames`, looked up once per call
  and only when a result holds a team post; a failed lookup omits the name instead of failing a
  completed write. `list_artifacts` accepts `team` as an owner-only visibility filter with the
  usual total and offsets. `team` on create or update is rejected with
  `agentops.TeamVisibilityMessage`. Omitting visibility keeps a share; `private`, `unlisted` or
  `status: "draft"` ends it for good. Schemas, instructions, guide and result text describe this
  only in this mode; the guide notes images stay readable by URL.
- **Teams off and local.** The single-user contract is unchanged: no `team` property in any
  schema, no team text, a dormant share reads as `private` in every owner projection and matches
  the `private` filter (`posts.AdminList` with teams off), and `team` is rejected as before. An
  unrelated edit keeps the dormant grant. Local agentops ignores `Teams`.
- **Compatibility.** `team` is an additive optional field; existing fields, names and error
  messages with teams off are as before, so no plugin release is needed.

## Consequences

- `mcpserver.Options.Teams` and `agentops.Options.Teams` are set only by deployed composition
  with teams on.
- Revisions are not part of the agent contract, so no agent surface shows revision audiences.
- Tests: agentops flag cycle and teammate isolation, in-memory MCP schema contract per mode and
  flag cycle, OAuth HTTP isolation row, posts filter per mode, local e2e contract without teams.

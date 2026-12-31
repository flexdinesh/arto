# 0065. Archive artifacts

Status: accepted. Date: 2026-12-31. Amends [ADR 0042](0042-teams.md) (what a team admin may do to
a teammate's artifact).

## Context

A library only grows. Work that is finished stays between the reader and what they look for,
and the only way to put it away was to delete it, which ends its links and revisions.

## Decision

- **Archived is its own state**, `posts.archived_at`, beside status and visibility. Archiving
  makes no revision, keeps the version and the update time, and an edit does not undo it. A
  restored artifact returns to its old place.
- **It hides, and does nothing else.** An archived artifact leaves the library, its type counts,
  Recent, search and `list_artifacts`, for the whole team. Its page, its shared link and its place
  in collections and series stay, there with an “Archived” label.
- **Whoever may delete may archive:** the author, or an admin of the team on an artifact they can
  read. Someone reading by a shared link is not told it is archived.
- **No confirmation.** It loses nothing, so the library's notice offers Undo, and the artifact
  shows when it was archived with Unarchive.
- **The filter belongs to search.** Hide (the default), Include or Only is on the search page, and
  in the library only while it shows search results. “Only archived” without a term lists the whole
  archive. A search that finds only archived artifacts says how many and offers them.
- **Agents archive only their user's artifacts**, and only when asked: `archive_artifact` and
  `arto artifact archive|unarchive`. A team admin's agent cannot archive a teammate's.

## Consequences

- Every new list of artifacts must choose what to do with archived ones. The zero value of
  `posts.Archived` leaves them out.
- An empty result runs one more count.
- There is no bulk archive and no automatic archiving.

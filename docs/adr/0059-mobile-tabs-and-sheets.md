# 0059. Thumb-first tabs, sheets and a one-bar reader

Status: accepted. Supersedes [ADR 0051](0051-navigation-as-a-page.md) and
amends [ADR 0050](0050-one-bar-and-a-drawer.md),
[ADR 0053](0053-no-navigation-swipe.md) and
[ADR 0046](0046-reading-room.md).

## Context

Below 64rem the navigation was a full-screen page opened from the top-left
corner. Artifact pages spent two sticky bars before the content, the inspector
pushed the article and jumped scroll, filters opened a full-page panel without
a title, and Settings and Admin asked for the same menu. The reading room's
palette, typography, format marks and icons stayed strong; the small-screen
shell felt like a desktop web page.

## Update

[ADR 0062](0062-library-rows.md) replaces the 44px format tile in library rows
with a 20px mark or a picture. Rows inside a collection or series keep the tile.
[ADR 0063](0063-two-line-rows.md) brings the tile back everywhere and puts the
heading and controls of list pages in one strip.

## Decision

- **Bottom tabs replace the navigation page below 64rem.** Artifacts, Search,
  Collections and Media sit at the bottom with labels; Collections holds both
  Collections and Series. Library and Media root pages get a compact top bar
  with the workspace button (or wordmark with `[teams]` off) and the account
  avatar. The sidebar returns from 64rem unchanged. Reader, focus, source,
  media viewer, edit, Settings and Admin hide the tabs; Settings and Admin are
  pushed screens with a back arrow.
- **One sheet at a time, in thumb reach.** Base UI Drawer sheets hold Filter &
  sort, Account, workspace switch, Contents, Details, Revisions, artifact
  actions and media Details. Filter & sort has a title, an honest close button
  and a footer naming what closing shows. Focus keeps a bottom dock on phones.
- **One-bar reading.** Below 64rem the artifact bar is a single row: back,
  format mark, title, Contents when present, Focus and More. A 2px progress
  hairline runs under it for long documents. Group context moves into the
  article. Source stays a full-screen layer; per-format readers keep their own
  toolbars under the shorter bar.
- **Library rows lead with a 44px format tile.** Two-line titles at 15px
  desktop and 16px phone, one facts line, an inline age on phones and a
  right-aligned age column from 64rem. Rows are separated by hairlines.
  Library and Media end with an explicit end marker. Collections and Series
  share a segmented mobile heading.
- **Sheets are the responsive branch, not a second app.** The desktop rail,
  bar, reading measure and inspector rail remain; the existing tokens, type
  ladder, palette and icons carry both layouts. Safe areas, 16px fields and
  44px targets still apply.

## Consequences

- Search becomes a first-class bottom destination; its panel gains focus on
  open and remains the same query form in the library.
- A second sticky artifact row and the mobile navigation page disappear from
  the stylesheet and markup. `--tab-h` and `--library-tile` join the component
  tokens.
- The React shell owns mobile chrome; Go placeholders keep the desktop rail, so
  a slow mobile first load shows the route skeleton without a header flash for
  a moment.
- Focus return and panel URLs are preserved; panels open as sheets on phones
  and as the inline/side inspector from 64rem.

## Alternatives

- Keep the full-screen navigation page and improve its rows: still buries the
  four primary destinations behind the top-left corner, away from the thumb.
  Rejected.
- Bottom tabs everywhere including the reader: takes reading height and
  competes with the artifact. Rejected; tabs remain in browsing contexts only.
- Popover menus for all mobile actions: centering menus near the top is the
  opposite of thumb reach and crowds narrow bars. Rejected in favour of
  sheets.
- Add reader appearance controls (`Aa`) or a share receipt in this pass: useful
  follow-ups, not needed to replace the shell. Deferred.

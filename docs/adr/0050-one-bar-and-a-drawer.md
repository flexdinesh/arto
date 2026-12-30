# 0050. One bar per page, navigation behind a burger

Status: accepted (extends [ADR 0022](0022-app-navigation.md),
[ADR 0046](0046-reading-room.md) and
[ADR 0047](0047-graphite-and-one-type-scale.md); amended by
[ADR 0051](0051-navigation-as-a-page.md) and
[ADR 0059](0059-mobile-tabs-and-sheets.md): below 64rem bottom tabs replace the
navigation page)

## Context

On a phone every signed-in page spent three bands on chrome: an app bar, the
page's heading and bottom tabs. Settings and Admin replaced the navigation with
their own, so the way back changed place. Controls of 34 to 44px and 17px prose
left little of the artifact on screen. Library rows repeated Published and
Private on almost every line.

## Decision

- One sticky 48px bar tops every signed-in page: a burger, the page's title and
  its controls. The app bar and bottom tabs are gone.
- The burger opens the same navigation everywhere. Below 64rem it is a native
  popover drawer, which works without JavaScript. From 64rem it is a sidebar the
  burger hides altogether. The choice is kept per browser, in `localStorage`,
  and applied before first paint; Search moves into the bar meanwhile.
- The navigation never changes with the area. Settings and Admin stay in the
  account menu, and put their sections in tabs under the bar at every width.
- Titles, navigation and controls are 14px, facts 13px, prose 15px. Buttons are
  32px, or 36px with a 44px touch area on phones.
- Library rows are two lines and mark only exceptions: Draft, and an icon when
  others can open the artifact. In order of Updated, rows sit under Last 24
  hours, Last 7 days and Older.
- Filters stay menus, since formats do not fit in tabs. Where the bar has no
  room, one button with a count opens them together, and the choices in effect
  show as removable chips.
- Published HTML artifacts keep the sizes they were written for, frozen as
  `--artifact-*` tokens.

## Consequences

- Artifacts and Media are two taps away on a phone instead of one.
- Settings and Admin pages show the navigation without counts or Recent, since
  `account` and `admin` do not read the library.
- A row says nothing about a published, private artifact. The filters and the
  artifact page name both states.
- With JavaScript off the desktop sidebar always shows.

## Alternatives

- Keep the bottom tabs and tighten the rest: they cover content on every page
  for two destinations. Rejected.
- A tab per artifact type above the library: too many formats. Rejected.
- Collapse the desktop sidebar to icons: a third layout to keep for little
  gain. Rejected.

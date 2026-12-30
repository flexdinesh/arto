# 0063. Two-line rows and one strip above lists

Status: accepted. Amends [ADR 0062](0062-library-rows.md) and
[ADR 0059](0059-mobile-tabs-and-sheets.md).

## Context

On wide screens a compact row put format, measure, age, groups and access in
columns at the right, far from the title they describe. Rows inside a collection
or series kept an older layout, so lists did not match.

Below 64rem a list page stacked a large title, a line repeating the team's name,
a boxed Collections and Series switch and a row of buttons. On a phone the first
collection started about 265px down.

## Decision

- **Every row is two lines at every width.** A 44px format tile is centred beside
  the title, and one line under the title holds every fact: format, measure,
  teammate, age, groups, access and Draft. Nothing sits at the right except the
  controls of an edit page. The library, Collections, Series and the lists inside
  them share it. Preview keeps its picture and the same facts line.
- **Groups stay an icon.** A name on the row is too easy to hit instead of the
  artifact.
- **Below 64rem a list page has one 48px strip under the bar.** It holds the
  page's name and count, then its controls. The team is named only in the bar.
  Phones show the controls as icons and leave sorting to the filter sheet.
- **Collections and Series are tabs in that strip**, underlined like the section
  tabs of Settings.

## Consequences

- A compact row on a wide screen is 60px high instead of 40px, so fewer fit.
- On a phone the first row starts about 130px down on every list page.
- At 320px the strip of Collections and Series wraps to a second line.

## Alternatives

- **Keep the columns on wide screens:** good for comparing values, but this list
  is scanned by title. Rejected.
- **A third, one-line density:** another choice to explain for little gain.
  Rejected.

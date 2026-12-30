# 0051. On small screens the navigation is a page

Status: superseded by [ADR 0059](0059-mobile-tabs-and-sheets.md) (amended [ADR 0050](0050-one-bar-and-a-drawer.md); see [ADR 0053](0053-no-navigation-swipe.md) for how it opened)

## Context

Below 64rem the menu button opened a drawer up to 320px wide. It cut titles
short, had no search, used the sidebar's palette over a scrim and kept the
account at its far end, while half of it stood empty. Settings and Admin showed
it without recent artifacts.

## Decision

- Below 64rem the navigation is a page: it covers the screen in the page's own
  palette, under a bar of the same height. The menu button's two bars cross into
  a close button in the same place. It is still a native popover, so it opens
  and closes without JavaScript.
- Top to bottom: the team switcher, search, Artifacts and Media, and eight
  recent artifacts on the library's two lines with whole titles. The account
  opens from an avatar at the end of the bar. Search opens the existing search
  panel over the navigation, and Cancel leads back to it.
- Settings and Admin load Recent from `/_/api/v1/recent` (`/t/{slug}/_/api/v1/recent`) when the
  navigation opens. `web` serves it with the library's read rules, so `admin`
  still never reads content. Without JavaScript, or when it fails, the
  navigation shows without Recent.
- The menu icon is two bars at every width. From 64rem the sidebar is unchanged,
  with five recent artifacts.

## Consequences

- The page being read is out of sight while the navigation is open.
- On the library, Recent repeats the top of the list behind it.
- Every page of the library and reader renders eight recent artifacts; the
  sidebar hides the last three.

## Alternatives

- The page's title as the menu, opening a panel under the bar: quicker between
  pages, but nothing says the title is a menu. Rejected.
- A sheet from the bottom: closer to the thumb, but its button stays at the top,
  closing it by a swipe needs JavaScript and the keyboard covers its search.
  Rejected.

# 0053. The menu button alone opens the navigation

Status: accepted (supersedes [ADR 0052](0052-swipe-the-navigation.md), amends
[ADR 0051](0051-navigation-as-a-page.md))

## Context

The swipe made every page slower to use. To follow the finger, the button slid
the whole page aside too and took twice as long to settle. The swipe cancelled
any touch that drifted 6px sideways, which a tap can do. It stayed unreliable in
Safari on iOS, where the system also decides what a touch means, and hover was
taken away from touch screens to keep it from marking rows, which left a tapped
artifact with no response until its page arrived.

## Decision

- Nothing but the menu button opens the navigation, and Close or Escape closes
  it. It fades in over 150ms; the page underneath does not move.
- A tapped artifact or navigation link is marked from the tap until its page
  opens. A held one is marked after 80ms, so that a scroll does not flash.
- Pull to reload stays, in the installed app only. It starts after 10px, so that
  a tap with a little movement is still a tap.

## Consequences

- The navigation opens from the top left corner only, out of easy reach of the
  thumb of the right hand.
- No script on a page listens for sideways touches except where the content
  itself moves: diagrams, images and slides.

## Alternatives

- Keep the swipe with a longer threshold: still competes with the system's
  gestures and with whatever scrolls sideways. Rejected.
- A drawer over a dimmed page: familiar, but narrow enough to cut titles short,
  which is why ADR 0051 replaced it. Rejected.
- No animation: fastest, but the page is replaced without a cue. Rejected.

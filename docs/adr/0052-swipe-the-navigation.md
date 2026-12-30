# 0052. Swipe the page aside for the navigation

Status: superseded by [ADR 0053](0053-no-navigation-swipe.md)

## Context

Below 64rem the navigation opened and closed only from the top left corner, the
hardest place to reach with the thumb of the hand that holds the phone.

## Decision

- The navigation sits to the left of every page. A swipe to the right slides the
  page aside, and one to the left slides it back. Both follow the finger. Letting
  go past a third of the width, or with a flick, finishes the move; anything less
  springs back.
- The menu button, Close and Escape make the same slide, in CSS alone, in place
  of the fade. The button stays in every bar: it needs no JavaScript, and it
  shows where the navigation is to those who have not tried a swipe. No hint
  does.
- A swipe gives way to whatever else wants the touch: the system's back gesture
  within 24px of either edge, scrolling, anything that scrolls or pans sideways,
  a second finger, a zoomed page, selected text, a focused field and an open
  menu, dialog or presentation.
- A thumb moves in an arc, so a touch that leans up or down may still turn into
  a swipe until the page scrolls. That the browser no longer lets a move be
  cancelled does not end it: Safari on iOS does so for sideways moves too.
- What the navigation holds, and its order, do not change.

## Consequences

- HTML artifacts run in a sandbox that keeps its touches, and only theme and
  motion preferences cross its boundary. There a swipe works on the bar alone.
- A wide table or code block never opens the navigation, even at its start.
- The page is translated while the navigation is open, so what is fixed inside
  `.app-shell__main` is placed from the page then, not the screen. `navigate.js`
  puts the page back before it measures a loading skeleton.
- The popover opens when the finger lifts. Opened during a touch that began
  outside it, the browser would close it again as a tap outside.

## Alternatives

- `touch-action: pan-y pinch-zoom` on the page, which leaves sideways movement to
  the script: Safari then keeps a zoomed page from panning sideways. Rejected.
- A second menu button near the thumb, opening a sheet: works over HTML
  artifacts too, but covers a corner of every page. Rejected.
- The whole bar at the bottom of the screen: puts Back and Details in reach too,
  but changes every page, and in a browser tab it can sit on the browser's own
  bar. Rejected.
- Letting HTML artifacts report swipes: opens a way for authored code to drive
  the app. Rejected.

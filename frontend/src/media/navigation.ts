import { linkOptions } from "@tanstack/react-router"

declare module "@tanstack/react-router" {
  interface HistoryState {
    artoMedia?: string
    artoTile?: string
    artoMediaOffset?: number
  }
}

// Keep the grid mounted and its scroll position intact. A copied or
// reloaded URL opens the standalone viewer route instead.
export function overlay(home: string, id: string) {
  return linkOptions({
    to: home + "media",
    search: true,
    state: { artoMedia: id },
    mask: { to: home + "media/" + id + "/view", unmaskOnReload: true },
    resetScroll: false,
  })
}

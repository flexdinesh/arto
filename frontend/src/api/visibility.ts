import type { QueryClient } from "@tanstack/react-query"

// A session cookie can change while another tab is in front. Returning to
// the tab keeps the page on screen, with its drafts, scroll positions and
// sandboxed frames, and rechecks every query on screen in the background.
// A 401 or another user ends the session (createNavigationClient); any
// other failure shows in the page that made the request.
export function guardSession(client: QueryClient) {
  const check = () => {
    if (!document.hidden) void client.refetchQueries({ type: "active" })
  }
  document.addEventListener("visibilitychange", check)
  return () => document.removeEventListener("visibilitychange", check)
}

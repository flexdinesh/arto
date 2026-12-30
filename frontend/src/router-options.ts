import { RouteSkeleton } from "./components/skeletons"
import { pendingMs } from "./components/pending"
import { parseSearch, stringifySearch } from "./urls"

// Shared by the app and its tests. A route's skeleton replaces only the main
// region; the shell above it stays mounted. The previous page stays until the
// next one loads or pendingMs passes, and a shown skeleton stays pendingMs.
// Hovering or touching a link runs its loader, prefetching the page's query;
// Query, not the router, decides freshness (ADR 0058).
export const routerOptions = {
  defaultStaleReloadMode: "blocking",
  parseSearch,
  stringifySearch,
  trailingSlash: "preserve",
  defaultPreload: "intent",
  defaultPreloadStaleTime: 0,
  defaultPendingComponent: RouteSkeleton,
  defaultPendingMs: pendingMs,
  defaultPendingMinMs: pendingMs,
} satisfies {
  defaultStaleReloadMode: "blocking"
  trailingSlash: "preserve"
  defaultPreload: "intent"
  [key: string]: unknown
}

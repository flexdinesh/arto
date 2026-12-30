import { createFileRoute } from "@tanstack/react-router"
import { loadSession, slugOf } from "@/api/navigation"
import { Layout, PendingShell } from "@/components/layout"

// The reading app: library, artifacts, groups and media share one shell.
export const Route = createFileRoute("/_app")({
  loader: ({ context, location, preload }) =>
    loadSession(context, slugOf(location.pathname), preload),
  pendingComponent: PendingShell,
  component: Layout,
})

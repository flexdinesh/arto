import { createFileRoute } from "@tanstack/react-router"
import { loadSession, slugOf } from "@/api/navigation"
import { Layout, PendingShell } from "@/components/layout"

// Settings and admin: a separate document under a stricter policy, with
// its own mounted shell.
export const Route = createFileRoute("/_section")({
  loader: ({ context, location, preload }) =>
    loadSession(context, slugOf(location.pathname), preload),
  pendingComponent: PendingShell,
  component: Layout,
})

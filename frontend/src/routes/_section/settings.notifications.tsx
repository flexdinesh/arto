import { createFileRoute } from "@tanstack/react-router"
import { loadSession } from "@/api/navigation"
import { z } from "zod"
import { NotificationsPage } from "@/notifications"

export const Route = createFileRoute("/_section/settings/notifications")({
  validateSearch: z.object({
    notice: z.enum(["device-removed", "push-on", "push-off"]).optional().catch(undefined),
  }),
  loader: ({ context, preload }) => loadSession(context, undefined, preload),
  staticData: { nav: "settings", skeleton: "section" },
  component: Notifications,
})

function Notifications() {
  return <NotificationsPage notice={Route.useSearch().notice} />
}

import { createFileRoute } from "@tanstack/react-router"
import { loadSession } from "@/api/navigation"
import { Settings } from "@/admin/settings"

export const Route = createFileRoute("/_section/admin_/settings")({
  loader: ({ context, preload }) => loadSession(context, undefined, preload),
  staticData: { nav: "admin", skeleton: "section" },
  component: Settings,
})

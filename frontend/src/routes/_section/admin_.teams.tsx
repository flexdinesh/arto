import { createFileRoute } from "@tanstack/react-router"
import { loadSession } from "@/api/navigation"
import { Teams } from "@/admin/teams"

export const Route = createFileRoute("/_section/admin_/teams")({
  loader: ({ context, preload }) => loadSession(context, undefined, preload),
  staticData: { nav: "admin", skeleton: "section" },
  component: Teams,
})

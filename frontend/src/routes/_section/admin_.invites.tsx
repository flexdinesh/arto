import { createFileRoute } from "@tanstack/react-router"
import { loadSession } from "@/api/navigation"
import { Invites } from "@/admin/invites"

export const Route = createFileRoute("/_section/admin_/invites")({
  loader: ({ context, preload }) => loadSession(context, undefined, preload),
  staticData: { nav: "admin", skeleton: "section" },
  component: Invites,
})

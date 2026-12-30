import { createFileRoute } from "@tanstack/react-router"
import { loadSession } from "@/api/navigation"
import { Users } from "@/admin/users"

export const Route = createFileRoute("/_section/admin_/users")({
  loader: ({ context, preload }) => loadSession(context, undefined, preload),
  staticData: { nav: "admin", skeleton: "section" },
  component: Users,
})

import { createFileRoute } from "@tanstack/react-router"
import { loadSession } from "@/api/navigation"
import { Overview } from "@/admin/overview"

export const Route = createFileRoute("/_section/admin")({
  loader: ({ context, preload }) => loadSession(context, undefined, preload),
  staticData: { nav: "admin", skeleton: "section" },
  component: Overview,
})

import { createFileRoute } from "@tanstack/react-router"
import { loadSession } from "@/api/navigation"
import { AgentsPage } from "@/settings/agents"

export const Route = createFileRoute("/_section/settings/agents")({
  loader: ({ context, preload }) => loadSession(context, undefined, preload),
  staticData: { nav: "settings", skeleton: "section" },
  component: AgentsPage,
})

import { createFileRoute } from "@tanstack/react-router"
import { loadSession } from "@/api/navigation"
import { PersonasPage } from "@/settings/personas"

export const Route = createFileRoute("/_section/settings/personas")({
  loader: ({ context, preload }) => loadSession(context, undefined, preload),
  staticData: { nav: "settings", skeleton: "section" },
  component: PersonasPage,
})

import { createFileRoute } from "@tanstack/react-router"
import { loadSession } from "@/api/navigation"
import { PersonaPage } from "@/settings/personas"

export const Route = createFileRoute("/_section/settings/personas_/$handle")({
  loader: ({ context, preload }) => loadSession(context, undefined, preload),
  staticData: { nav: "settings", skeleton: "section" },
  component: EditPersona,
})

function EditPersona() {
  return <PersonaPage handle={Route.useParams().handle} />
}

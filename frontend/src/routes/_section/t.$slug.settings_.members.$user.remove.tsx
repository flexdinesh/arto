import { createFileRoute } from "@tanstack/react-router"
import { loadSession } from "@/api/navigation"
import { TeamRemovalPage } from "@/team-settings/removal"

export const Route = createFileRoute("/_section/t/$slug/settings_/members/$user/remove")({
  loader: ({ context, params, preload }) => loadSession(context, params.slug, preload),
  staticData: { nav: "settings", skeleton: "section" },
  component: Remove,
})

function Remove() {
  return <TeamRemovalPage {...Route.useParams()} />
}

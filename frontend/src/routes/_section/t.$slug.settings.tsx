import { createFileRoute } from "@tanstack/react-router"
import { loadSession } from "@/api/navigation"
import { z } from "zod"
import { TeamSettingsPage } from "@/team-settings/page"

export const Route = createFileRoute("/_section/t/$slug/settings")({
  validateSearch: z.object({ notice: z.string().optional().catch(undefined) }),
  loader: ({ context, params, preload }) => loadSession(context, params.slug, preload),
  staticData: { nav: "settings", skeleton: "section" },
  component: Settings,
})

function Settings() {
  return <TeamSettingsPage slug={Route.useParams().slug} notice={Route.useSearch().notice} />
}

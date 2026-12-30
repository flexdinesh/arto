import { createFileRoute } from "@tanstack/react-router"
import { loadSession } from "@/api/navigation"
import { TeamDetail } from "@/admin/teams"

export const Route = createFileRoute("/_section/admin_/teams_/$id")({
  loader: ({ context, preload }) => loadSession(context, undefined, preload),
  staticData: { nav: "admin", skeleton: "section" },
  component: Detail,
})

function Detail() {
  const { id } = Route.useParams()
  return <TeamDetail key={id} id={id} />
}

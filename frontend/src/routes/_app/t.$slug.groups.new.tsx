import { createFileRoute } from "@tanstack/react-router"
import { loadSession } from "@/api/navigation"
import { NewGroupPage } from "@/groups/new"
import { newGroupSearch } from "@/groups/search"

export const Route = createFileRoute("/_app/t/$slug/groups/new")({
  validateSearch: newGroupSearch,
  loader: ({ context, params, preload }) => loadSession(context, params.slug, preload),
  staticData: { nav: "new-group", skeleton: "form" },
  component: Group,
})
function Group() {
  return <NewGroupPage slug={Route.useParams().slug} search={Route.useSearch()} />
}

import { createFileRoute } from "@tanstack/react-router"
import { loadSession } from "@/api/navigation"
import { NewGroupPage } from "@/groups/new"
import { newGroupSearch } from "@/groups/search"

export const Route = createFileRoute("/_app/groups/new")({
  validateSearch: newGroupSearch,
  loader: ({ context, preload }) => loadSession(context, undefined, preload),
  staticData: { nav: "new-group", skeleton: "form" },
  component: Group,
})
function Group() {
  return <NewGroupPage search={Route.useSearch()} />
}

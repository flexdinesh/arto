import { createFileRoute } from "@tanstack/react-router"
import { loadGroup } from "@/api/pages"
import { GroupPage } from "@/groups/page"
import { groupSearch } from "@/groups/search"

export const Route = createFileRoute("/_app/s/$id")({
  validateSearch: groupSearch,
  loader: (load) => loadGroup(load, load.params.id, "series"),
  staticData: { nav: "series", skeleton: "library" },
  component: Group,
})
function Group() {
  return <GroupPage kind="series" id={Route.useParams().id} search={Route.useSearch()} />
}

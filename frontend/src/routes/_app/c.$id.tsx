import { createFileRoute } from "@tanstack/react-router"
import { loadGroup } from "@/api/pages"
import { GroupPage } from "@/groups/page"
import { groupSearch } from "@/groups/search"

export const Route = createFileRoute("/_app/c/$id")({
  validateSearch: groupSearch,
  loader: (load) => loadGroup(load, load.params.id, "collection"),
  staticData: { nav: "collection", skeleton: "library" },
  component: Group,
})
function Group() {
  return <GroupPage kind="collection" id={Route.useParams().id} search={Route.useSearch()} />
}

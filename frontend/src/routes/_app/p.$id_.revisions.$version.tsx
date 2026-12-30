import { createFileRoute } from "@tanstack/react-router"
import { loadHistory } from "@/api/pages"
import { historySearch } from "@/history/search"
import { RevisionPage } from "@/history"

export const Route = createFileRoute("/_app/p/$id_/revisions/$version")({
  validateSearch: historySearch,
  loader: (load) => loadHistory(load, load.params.id, load.params.version, false),
  staticData: { nav: "artifact", skeleton: "artifact" },
  component: History,
})

function History() {
  return <RevisionPage {...Route.useParams()} search={Route.useSearch()} />
}

import { createFileRoute } from "@tanstack/react-router"
import { loadHistory } from "@/api/pages"
import { historySearch } from "@/history/search"
import { DiffPage } from "@/history"

export const Route = createFileRoute("/_app/p/$id_/revisions/$version_/diff")({
  validateSearch: historySearch,
  loader: (load) => loadHistory(load, load.params.id, load.params.version, true),
  staticData: { nav: "artifact", skeleton: "artifact" },
  component: History,
})

function History() {
  return <DiffPage {...Route.useParams()} search={Route.useSearch()} />
}

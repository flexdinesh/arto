import { createFileRoute } from "@tanstack/react-router"
import { loadArtifact } from "@/api/pages"
import { ReaderPage } from "@/reader"
import { reading } from "@/urls"
export const Route = createFileRoute("/_app/p/$id")({
  validateSearch: reading,
  loader: (load) => loadArtifact(load, load.params.id),
  staticData: { nav: "artifact", skeleton: "artifact" },
  component: Reader,
})
function Reader() {
  return <ReaderPage id={Route.useParams().id} search={Route.useSearch()} />
}

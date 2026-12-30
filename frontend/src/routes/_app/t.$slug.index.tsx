import { createFileRoute } from "@tanstack/react-router"
import { loadLibrary } from "@/api/pages"
import { LibraryPage } from "@/library"
import { filters } from "@/urls"
export const Route = createFileRoute("/_app/t/$slug/")({
  validateSearch: filters,
  loader: (load) => loadLibrary(load, load.params.slug),
  staticData: { nav: "library", skeleton: "library" },
  component: Team,
})
function Team() {
  return <LibraryPage slug={Route.useParams().slug} filters={Route.useSearch()} />
}

import { createFileRoute } from "@tanstack/react-router"
import { loadLibrary } from "@/api/pages"
import { LibraryPage } from "@/library"
import { filters } from "@/urls"
export const Route = createFileRoute("/_app/")({
  validateSearch: filters,
  loader: (load) => loadLibrary(load),
  staticData: { nav: "library", skeleton: "library" },
  component: Index,
})
function Index() {
  return <LibraryPage filters={Route.useSearch()} />
}

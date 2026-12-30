import { createFileRoute } from "@tanstack/react-router"
import { loadSearch } from "@/api/pages"
import { SearchPage } from "@/search/page"
import { searchFilters } from "@/urls"

export const Route = createFileRoute("/_app/t/$slug/search")({
  validateSearch: searchFilters,
  loader: (load) => loadSearch(load, load.params.slug),
  staticData: { nav: "search", skeleton: "library" },
  component: Search,
})

function Search() {
  return <SearchPage slug={Route.useParams().slug} search={Route.useSearch()} />
}

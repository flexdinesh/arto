import { createFileRoute } from "@tanstack/react-router"
import { loadMedia } from "@/api/pages"
import { MediaPage } from "@/media/grid"
import { filters } from "@/urls"

export const Route = createFileRoute("/_app/t/$slug/media")({
  validateSearch: filters.pick({ offset: true }),
  loader: (load) => loadMedia(load, load.params.slug),
  staticData: { nav: "media", skeleton: "media" },
  component: Grid,
})
function Grid() {
  return <MediaPage slug={Route.useParams().slug} offset={Route.useSearch().offset} />
}

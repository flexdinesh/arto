import { createFileRoute } from "@tanstack/react-router"
import { loadMedia } from "@/api/pages"
import { MediaPage } from "@/media/grid"
import { filters } from "@/urls"

export const Route = createFileRoute("/_app/media")({
  validateSearch: filters.pick({ offset: true }),
  loader: (load) => loadMedia(load),
  staticData: { nav: "media", skeleton: "media" },
  component: Grid,
})
function Grid() {
  return <MediaPage offset={Route.useSearch().offset} />
}

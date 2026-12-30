import { createFileRoute } from "@tanstack/react-router"
import { loadImage } from "@/api/pages"
import { MediaViewPage } from "@/media/viewer"

export const Route = createFileRoute("/_app/t/$slug/media_/$id/view")({
  loader: (load) => loadImage(load, load.params.id, load.params.slug),
  staticData: { nav: "media-item", skeleton: "media-item" },
  component: Viewer,
})
function Viewer() {
  return <MediaViewPage slug={Route.useParams().slug} id={Route.useParams().id} />
}

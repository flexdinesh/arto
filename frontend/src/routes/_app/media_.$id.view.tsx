import { createFileRoute } from "@tanstack/react-router"
import { loadImage } from "@/api/pages"
import { MediaViewPage } from "@/media/viewer"

export const Route = createFileRoute("/_app/media_/$id/view")({
  loader: (load) => loadImage(load, load.params.id),
  staticData: { nav: "media-item", skeleton: "media-item" },
  component: Viewer,
})
function Viewer() {
  return <MediaViewPage id={Route.useParams().id} />
}

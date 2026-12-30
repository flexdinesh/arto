import { createFileRoute } from "@tanstack/react-router"
import { loadSession } from "@/api/navigation"
import { MetadataPage } from "@/edit/metadata"
import { reading } from "@/urls"

export const Route = createFileRoute("/_app/p/$id_/metadata/edit")({
  validateSearch: reading.pick({ from: true, group: true }),
  loader: ({ context, preload }) => loadSession(context, undefined, preload),
  staticData: { nav: "artifact", skeleton: "form" },
  component: Metadata,
})

function Metadata() {
  const { id } = Route.useParams()
  const { from, group } = Route.useSearch()
  return <MetadataPage key={id} id={id} from={from} group={group} />
}

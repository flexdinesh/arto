import { createFileRoute } from "@tanstack/react-router"
import { loadSession } from "@/api/navigation"
import { AddToPage } from "@/edit/add-to"
import { filters, reading } from "@/urls"

export const Route = createFileRoute("/_app/p/$id_/add-to")({
  validateSearch: reading.pick({ from: true, group: true }).extend({ q: filters.shape.q }),
  loader: ({ context, preload }) => loadSession(context, undefined, preload),
  staticData: { nav: "artifact", skeleton: "form" },
  component: AddTo,
})

function AddTo() {
  const { id } = Route.useParams()
  const { from, group, q } = Route.useSearch()
  return <AddToPage key={id} id={id} from={from} group={group} initial={q ?? ""} />
}

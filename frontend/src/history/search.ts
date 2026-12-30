import { z } from "zod"
import { reading, stringifySearch } from "@/urls"

const cursor =
  /^(?:before_|after_)?(?:line|offset|back|end|tail|json_view|csv_(?:view|header|row|column|continue|record|field|cell))$/
export const historySearch = z.looseObject({
  from: reading.shape.from,
  group: reading.shape.group,
  type: reading.shape.type,
})
export type HistorySearch = z.infer<typeof historySearch>
export type Side = "" | "before_" | "after_"

export function pageQuery(search: HistorySearch) {
  return Object.fromEntries(
    Object.entries(search).filter(
      ([key, value]) => typeof value === "string" && (cursor.test(key) || key === "diff_page"),
    ),
  )
}

// Moving one reader must retain the other reader's position and the library filters.
export function changePage(search: HistorySearch, side: Side, changes: Record<string, string>) {
  const retained = Object.fromEntries(
    Object.entries(pageQuery(search)).filter(([key]) => !key.startsWith(side)),
  )
  return {
    ...retained,
    from: search.from,
    group: search.group,
    type: search.type,
    ...Object.fromEntries(Object.entries(changes).map(([key, value]) => [side + key, value])),
  }
}

export function historyEndpoint(id: string, version: string, diff: boolean, search: HistorySearch) {
  return (
    "/_/api/v1/artifacts/" +
    encodeURIComponent(id) +
    "/revisions/" +
    encodeURIComponent(version) +
    (diff ? "/diff" : "") +
    stringifySearch(pageQuery(search))
  )
}

import { infiniteQueryOptions } from "@tanstack/react-query"
import { librarySchema, pageSchema } from "@/groups/schema"
import { groupSearch, type GroupSearch } from "@/groups/search"
import { historyEndpoint, historySearch } from "@/history/search"
import { diff, revision } from "@/history/schema"
import { imageID, mediaPage, mediaView } from "@/media/schema"
import {
  filters as filterSchema,
  reading,
  searchFilters,
  stringifySearch,
  type Filters,
  type Reading,
  type SearchFilters,
} from "@/urls"
import { dataQuery, readMs, request, responses, settleMs, type Session } from "./client"
import { loadPage, type PageLoad, type Prefetch } from "./navigation"

// The reading pages' queries, shared by each route's loader and its
// component so both use the same key and cache policy (ADR 0058).

export function pageAt(filters: Filters, offset: number): Filters {
  return { ...filters, offset: offset > 0 ? String(offset) : undefined }
}

export function searchQuery(session: Session, filters: SearchFilters) {
  const path =
    session.home +
    "_/api/v1/search" +
    stringifySearch({ ...filters, limit: "25" })
  return dataQuery(session, path, responses.search, "read")
}

export function loadSearch(load: PageLoad, slug?: string) {
  return loadPage(load, slug, (session) => {
    const search = searchFilters.safeParse(load.location.search)
    if (!search.success) return
    return one(searchQuery(session, search.data))
  })
}

export function libraryQuery({ home, userId, teamId }: Session, filters: Filters) {
  const start = Number(filters.offset ?? 0)
  // Both layouts show the same items.
  const list = { ...filters, view: undefined }
  return infiniteQueryOptions({
    queryKey: [userId, teamId, "library", home + stringifySearch(list)],
    initialPageParam: start,
    queryFn: ({ signal, pageParam }) =>
      request(
        home + "_/api/v1/library" + stringifySearch(pageAt(list, pageParam)),
        responses.library,
        signal,
      ),
    getNextPageParam: (page) =>
      page.items.length && page.offset + page.limit < page.total
        ? page.offset + page.limit
        : undefined,
    gcTime: readMs,
    staleTime: settleMs,
  })
}

// Collections and series accept only some library filters.
export function groupFilters(session: Session, filters: Filters): Filters {
  return {
    show: filters.show,
    sort: filters.sort === "published" ? undefined : filters.sort,
    view: filters.view,
    offset: filters.offset,
    scope: session.teamsEnabled ? filters.scope : undefined,
    visibility:
      session.local || (!session.teamsEnabled && filters.visibility === "team")
        ? undefined
        : filters.visibility,
  }
}

export function groupsQuery(session: Session, filters: Filters) {
  const list = { ...groupFilters(session, filters), view: undefined }
  const path = session.home + "_/api/v1/groups" + stringifySearch(list)
  return dataQuery(session, path, librarySchema, "read")
}

export function groupPath(id: string, kind: "collection" | "series", search: GroupSearch) {
  return "/_/api/v1/groups/" + encodeURIComponent(id) + stringifySearch({ ...search, kind })
}

export function artifactQuery(
  session: Session,
  id: string,
  { file_version, group }: Pick<Reading, "file_version" | "group">,
) {
  const path =
    "/_/api/v1/artifacts/" + encodeURIComponent(id) + stringifySearch({ file_version, group })
  return dataQuery(session, path, responses.artifact, "read")
}

export function mediaQuery({ home, userId, teamId }: Session, start: number) {
  return infiniteQueryOptions({
    queryKey: [userId, teamId, "media", start],
    initialPageParam: Number.isSafeInteger(start) ? start : 0,
    queryFn: ({ signal, pageParam }) =>
      request(
        home + "_/api/v1/media" + (pageParam ? "?offset=" + pageParam : ""),
        mediaPage,
        signal,
      ),
    getNextPageParam: (page) =>
      page.items.length && page.offset + page.limit < page.total
        ? page.offset + page.limit
        : undefined,
    gcTime: readMs,
    staleTime: settleMs,
  })
}

export function imageQuery(session: Session, id: string) {
  const path = session.home + "_/api/v1/media/" + encodeURIComponent(id)
  return dataQuery(session, path, mediaView, "read")
}

// Route loaders. Each prefetches only what its component reads first.

function one<T>(options: ReturnType<typeof dataQuery<T>>): Prefetch {
  return [options.queryKey, (client) => client.prefetchQuery(options)]
}

export function loadLibrary(load: PageLoad, slug?: string) {
  return loadPage(load, slug, (session) => {
    const filters = filterSchema.safeParse(load.location.search)
    if (!filters.success) return
    if (filters.data.show) return one(groupsQuery(session, filters.data))
    const query = libraryQuery(session, filters.data)
    return [query.queryKey, (client) => client.prefetchInfiniteQuery(query)]
  })
}

export function loadGroup(load: PageLoad, id: string, kind: "collection" | "series") {
  return loadPage(load, undefined, (session) => {
    const search = groupSearch.safeParse(load.location.search)
    // Adding, editing and sharing are forms; only the group itself is cached.
    if (search.success && !search.data.mode)
      return one(dataQuery(session, groupPath(id, kind, search.data), pageSchema, "read"))
  })
}

export function loadArtifact(load: PageLoad, id: string) {
  return loadPage(load, undefined, (session) => {
    const search = reading.safeParse(load.location.search)
    if (search.success) return one(artifactQuery(session, id, search.data))
  })
}

export function loadHistory(load: PageLoad, id: string, version: string, changes: boolean) {
  return loadPage(load, undefined, (session) => {
    const search = historySearch.safeParse(load.location.search)
    if (!search.success) return
    const path = historyEndpoint(id, version, changes, search.data)
    return changes
      ? one(dataQuery(session, path, diff, "read"))
      : one(dataQuery(session, path, revision, "read"))
  })
}

export function loadMedia(load: PageLoad, slug?: string) {
  return loadPage(load, slug, (session) => {
    const search = filterSchema.pick({ offset: true }).safeParse(load.location.search)
    const query = mediaQuery(session, Number((search.success && search.data.offset) || 0))
    return [query.queryKey, (client) => client.prefetchInfiniteQuery(query)]
  })
}

export function loadImage(load: PageLoad, id: string, slug?: string) {
  return loadPage(load, slug, (session) => {
    if (imageID.safeParse(id).success) return one(imageQuery(session, id))
  })
}

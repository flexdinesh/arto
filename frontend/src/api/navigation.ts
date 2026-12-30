import { MutationCache, QueryCache, QueryClient, type QueryKey } from "@tanstack/react-query"
import { RequestError, sessionQuery, type Session } from "./client"

export type RouterContext = { queryClient: QueryClient }

// The team a team URL names, for the session the layout loads.
export function slugOf(pathname: string) {
  const slug = /^\/t\/([^/]+)\//.exec(pathname)?.[1]
  return slug && decodeURIComponent(slug)
}

// Keep private data in Query only, never in the router's match cache. Wait
// for the session only on a cold start: entering a page afterwards
// revalidates it in the background, and Go still authorizes every request.
// A 401 or another user ends the session. A link's preload reads only what
// is already known.
export async function loadSession({ queryClient }: RouterContext, slug?: string, preload = false) {
  const query = sessionQuery(slug)
  const known = queryClient
    .getQueriesData({ queryKey: ["session"] })
    .some(([, data]) => data !== undefined)
  if (!known) await queryClient.fetchQuery(query)
  else if (!preload) void queryClient.prefetchQuery(query)
}

export type PageLoad = { context: RouterContext; location: { search: object }; preload: boolean }
export type Prefetch = [queryKey: QueryKey, fetch: (client: QueryClient) => Promise<void>]

// A route's loader prefetches its page's query (ADR 0058). A cached page
// renders at once and its component revalidates it in the background.
// Otherwise the router keeps the previous page while the query loads, until
// pendingMs shows the route's skeleton. Errors reach the page through its
// own query. The loader returns nothing, so the match cache holds no data.
// A session this page reads but nothing has loaded yet, such as the
// unscoped one an artifact reads after a team library, loads within the
// same wait.
export async function loadPage(
  { context, preload }: PageLoad,
  slug: string | undefined,
  page: (session: Session) => Prefetch | undefined,
): Promise<void> {
  await loadSession(context, slug, preload)
  const client = context.queryClient
  const query = sessionQuery(slug)
  const session =
    client.getQueryData(query.queryKey) ?? (await client.fetchQuery(query).catch(() => undefined))
  const target = session && page(session)
  if (target && client.getQueryState(target[0])?.status !== "success") await target[1](client)
}

export function createNavigationClient(endSession: () => void, guardVisibility = false) {
  let userId: string | undefined
  function onError(error: unknown) {
    if (error instanceof RequestError && error.status === 401) endSession()
  }
  const client: QueryClient = new QueryClient({
    defaultOptions: {
      queries: {
        retry: false,
        gcTime: 0,
        // A browser's offline hint says nothing about the local desktop service.
        networkMode: "always",
        refetchOnWindowFocus: guardVisibility ? false : "always",
      },
      mutations: { retry: false, gcTime: 0, networkMode: "always" },
    },
    mutationCache: new MutationCache({
      onError,
      // A write can change any reading page. Refresh the pages on screen and
      // drop the rest, so no later visit shows what the write replaced.
      onSuccess() {
        if (!userId) return
        client.removeQueries({ queryKey: [userId], type: "inactive" })
        void client.invalidateQueries({ queryKey: [userId] })
      },
    }),
    queryCache: new QueryCache({
      onError,
      onSuccess(data, query) {
        if (
          query.queryKey[0] !== "session" ||
          !data ||
          typeof data !== "object" ||
          !("userId" in data) ||
          typeof data.userId !== "string"
        )
          return
        if (userId && userId !== data.userId) endSession()
        else userId = data.userId
      },
    }),
  })
  return client
}

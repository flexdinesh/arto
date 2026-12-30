import { afterEach, expect, it, vi } from "vitest"
import { createNavigationClient, loadSession } from "./navigation"
import { readMs, type Session } from "./client"
import { onlineManager, QueryObserver } from "@tanstack/react-query"

const account: Session = {
  userId: "one",
  displayName: "Reader",
  local: false,
  admin: false,
  home: "/",
  teamId: "team",
  teamsEnabled: false,
  teams: [],
}

afterEach(() => vi.unstubAllGlobals())

it("can still reach the local service without an internet connection", async () => {
  const queryClient = createNavigationClient(vi.fn())
  const fetch = vi.fn().mockResolvedValue(Response.json({ ...account, local: true }))
  vi.stubGlobal("fetch", fetch)
  onlineManager.setOnline(false)
  try {
    await loadSession({ queryClient })
    expect(fetch).toHaveBeenCalledOnce()
  } finally {
    onlineManager.setOnline(true)
    queryClient.clear()
  }
})

it.each(["expiry", "account change"])(
  "ends the current session on %s found by a background check",
  async (reason) => {
    const end = vi.fn()
    const queryClient = createNavigationClient(end)
    const fetch = vi.fn().mockResolvedValueOnce(Response.json(account))
    vi.stubGlobal("fetch", fetch)
    await loadSession({ queryClient })
    expect(end).not.toHaveBeenCalled()

    fetch.mockResolvedValueOnce(
      reason === "expiry"
        ? new Response(null, { status: 401 })
        : Response.json({ ...account, userId: "two" }),
    )
    await loadSession({ queryClient })
    await vi.waitFor(() => expect(end).toHaveBeenCalledOnce())
    queryClient.clear()
  },
)

it("waits for the session only on a cold start", async () => {
  const queryClient = createNavigationClient(vi.fn())
  const fetch = vi.fn().mockResolvedValueOnce(Response.json(account))
  vi.stubGlobal("fetch", fetch)
  await loadSession({ queryClient })
  expect(fetch).toHaveBeenCalledOnce()

  // Go authorizes every read; entering a page revalidates without waiting.
  fetch.mockReturnValueOnce(new Promise(() => undefined))
  await loadSession({ queryClient }, "notes")
  expect(fetch).toHaveBeenCalledTimes(2)
  queryClient.clear()
})

it("refreshes the pages on screen and drops the others after a write", async () => {
  const queryClient = createNavigationClient(vi.fn())
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(Response.json(account)))
  await loadSession({ queryClient })
  const read = vi.fn().mockResolvedValue("rows")
  const shown = new QueryObserver(queryClient, {
    queryKey: ["one", "team", "/library"],
    queryFn: read,
    gcTime: readMs,
  })
  const remove = shown.subscribe(() => {})
  await vi.waitFor(() => expect(read).toHaveBeenCalledOnce())
  const left = ["one", "team", "/p/item"]
  await queryClient.prefetchQuery({ queryKey: left, queryFn: () => "before", gcTime: readMs })

  await queryClient
    .getMutationCache()
    .build(queryClient, { mutationFn: async () => "saved" })
    .execute(undefined)
  expect(queryClient.getQueryState(left)).toBeUndefined()
  await vi.waitFor(() => expect(read).toHaveBeenCalledTimes(2))
  remove()
  queryClient.clear()
})

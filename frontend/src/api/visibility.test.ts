// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest"
import { QueryObserver } from "@tanstack/react-query"
import { createNavigationClient } from "./navigation"
import { sessionQuery, type Session } from "./client"
import { guardSession } from "./visibility"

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

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

function returnToTab() {
  const hidden = vi.spyOn(document, "hidden", "get")
  hidden.mockReturnValue(true)
  document.dispatchEvent(new Event("visibilitychange"))
  hidden.mockReturnValue(false)
  document.dispatchEvent(new Event("visibilitychange"))
}

it("keeps the page on screen while a returning tab rechecks it", async () => {
  const end = vi.fn()
  const client = createNavigationClient(end, true)
  let finish = () => {}
  const request = new Promise<string>((resolve) => {
    finish = () => resolve("updated")
  })
  const read = vi.fn().mockResolvedValueOnce("initial").mockReturnValue(request)
  const observer = new QueryObserver(client, { queryKey: ["one", "private"], queryFn: read })
  const remove = observer.subscribe(() => {})
  await observer.refetch()
  const stop = guardSession(client)
  returnToTab()
  expect(read).toHaveBeenCalledTimes(2)
  expect(observer.getCurrentResult().data).toBe("initial")
  expect(document.body.hidden).toBe(false)
  finish()
  await vi.waitFor(() => expect(observer.getCurrentResult().data).toBe("updated"))
  expect(end).not.toHaveBeenCalled()
  stop()
  remove()
  client.clear()
})

it("ends the session when a returning tab finds another account", async () => {
  const end = vi.fn()
  const client = createNavigationClient(end, true)
  const fetch = vi.fn().mockResolvedValueOnce(Response.json(account))
  vi.stubGlobal("fetch", fetch)
  const observer = new QueryObserver(client, sessionQuery())
  const remove = observer.subscribe(() => {})
  await vi.waitFor(() => expect(observer.getCurrentResult().data?.userId).toBe("one"))
  const stop = guardSession(client)
  fetch.mockResolvedValueOnce(Response.json({ ...account, userId: "two" }))
  returnToTab()
  await vi.waitFor(() => expect(end).toHaveBeenCalledOnce())
  stop()
  remove()
  client.clear()
})

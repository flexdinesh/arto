// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest"
import { cleanup, render, screen } from "@testing-library/react"
import { QueryClientProvider } from "@tanstack/react-query"
import { z } from "zod"
import { createNavigationClient } from "./navigation"
import { settleMs, useData, type Cache, type Session } from "./client"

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
  cleanup()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

function Page({ cache }: { cache: Cache }) {
  const query = useData(account, "/_/api/v1/page", z.object({ title: z.string() }), cache)
  return <p>{query.isError ? "Failed" : (query.data?.title ?? "Loading")}</p>
}

// Mounts the page, then opens it again with the next answer.
async function revisit(cache: Cache, next: Promise<Response>) {
  const fetch = vi.fn().mockResolvedValueOnce(Response.json({ title: "Before" }))
  vi.stubGlobal("fetch", fetch)
  const client = createNavigationClient(vi.fn())
  const view = render(
    <QueryClientProvider client={client}>
      <Page key="first" cache={cache} />
    </QueryClientProvider>,
  )
  await screen.findByText("Before")
  vi.useFakeTimers({ toFake: ["Date"] })
  vi.setSystemTime(Date.now() + settleMs)
  fetch.mockReturnValueOnce(next)
  view.rerender(
    <QueryClientProvider client={client}>
      <Page key="second" cache={cache} />
    </QueryClientProvider>,
  )
  return fetch
}

it("never shows a form the previous response", async () => {
  const fetch = await revisit("form", new Promise(() => undefined))
  expect(fetch).toHaveBeenCalledTimes(2)
  expect(screen.getByText("Loading")).toBeTruthy()
  expect(screen.queryByText("Before")).toBeNull()
})

it("replaces a revisited page with its error when the recheck fails", async () => {
  await revisit("read", Promise.resolve(new Response(null, { status: 404 })))
  expect(screen.getByText("Before")).toBeTruthy()
  await screen.findByText("Failed")
  expect(screen.queryByText("Before")).toBeNull()
})

// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest"
import { act, cleanup, render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { QueryClientProvider } from "@tanstack/react-query"
import { createMemoryHistory, createRouter, RouterProvider } from "@tanstack/react-router"
import { createNavigationClient } from "@/api/navigation"
import { parseSearch, stringifySearch } from "@/urls"
import { routeTree } from "@/routeTree.gen"
import type { Page } from "./schema"

const summary = {
  title: "Manual",
  path: "/s/book",
  creator: "",
  updatedAt: "2026-10-01T00:00:00Z",
  count: 2,
}
const chapter = {
  title: "Install",
  path: "/p/install--first",
  id: "first",
  archived: false,
  metric: "",
  author: "",
  format: "page",
  status: "published",
  visibility: "team",
  updatedAt: summary.updatedAt,
  cover: "",
  summary: "",
  groups: [],
}
const page: Page = {
  ...summary,
  kind: "series",
  home: "/t/docs/",
  visibility: "team",
  canCurate: true,
  canDelete: false,
  canShare: false,
  mode: "",
  sort: "updated",
  from: "show=series",
  query: "",
  previous: "",
  next: "",
  back: "/t/docs/?show=series",
  backLabel: "Series",
  description: "",
  version: 4,
  items: [chapter, { ...chapter, title: "Launch", id: "second", path: "/p/launch--second" }],
}
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

function start(url: string, group = page) {
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }))
  vi.stubGlobal("scrollTo", vi.fn())
  const posts: URLSearchParams[] = []
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    if (init?.method === "POST") {
      if (init.body instanceof URLSearchParams || typeof init.body === "string")
        posts.push(new URLSearchParams(init.body))
      return Response.json({ error: "Conflict" }, { status: 409 })
    }
    if (path.startsWith("/_/api/v1/session"))
      return Response.json({
        userId: "reader",
        displayName: "Reader",
        home: page.home,
        teamId: "docs",
        teamsEnabled: true,
        teams: [{ id: "docs", slug: "docs", name: "Docs", admin: false }],
        local: false,
        admin: false,
      })
    if (path.endsWith("/recent")) return Response.json({ items: [] })
    if (path === "/t/docs/_/api/v1/groups?show=series")
      return Response.json({
        items: [{ ...summary, preview: [], inside: "", visibility: "team" }],
        total: 1,
        offset: 0,
        limit: 25,
      })
    if (path.startsWith("/_/api/v1/groups/book?")) {
      const query = new URL(path, location.href).searchParams
      return Response.json({ ...group, mode: query.get("mode") ?? "", query: query.get("q") ?? "" })
    }
    return new Response(null, { status: 404 })
  })
  const client = createNavigationClient(() => client.clear())
  const router = createRouter({
    routeTree,
    context: { queryClient: client },
    parseSearch,
    stringifySearch,
    trailingSlash: "preserve",
    history: createMemoryHistory({ initialEntries: [url] }),
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return { user: userEvent.setup(), posts, router, client }
}

it("retains the draft and original version when another tab edits the group", async () => {
  const group = { ...page, mode: "edit" } satisfies Page
  const { user, posts, client } = start("/s/book?mode=edit", group)
  const title = await screen.findByLabelText("Title", {}, { timeout: 4000 })
  await user.clear(title)
  await user.type(title, "Draft")
  group.version++
  group.title = "Concurrent title"
  await act(async () => {
    await client.refetchQueries()
  })
  expect(await screen.findByDisplayValue("Draft")).toBe(title)
  await user.click(screen.getByRole("button", { name: "Save details" }))
  await screen.findByRole("alert")
  expect(posts[0]?.get("version")).toBe(String(page.version))
  expect(posts[0]?.get("title")).toBe("Draft")
})

it("opens a team series from the library and keeps explicit reading context", async () => {
  const { user, router } = start(page.back)
  const link = await screen.findByRole("link", { name: "Manual" }, { timeout: 5000 })
  expect(link.getAttribute("href")).toBe("/s/book?from=show%3Dseries")
  expect(screen.getByRole("link", { name: "New series" }).getAttribute("href")).toBe(
    "/t/docs/groups/new?from=show%3Dseries&kind=series",
  )
  await user.click(link)
  expect((await screen.findByRole("link", { name: "Install" })).getAttribute("href")).toBe(
    "/p/install--first?from=show%3Dseries&group=book",
  )
  const add = screen.getAllByRole("link", { name: "Add artifacts" })[0]
  if (!add) throw new Error("Missing Add link")
  await user.click(add)
  const search = await screen.findByRole("searchbox", { name: "Find an artifact" })
  await user.type(search, "alpha+beta{Enter}")
  await screen.findByDisplayValue("alpha+beta")
  expect(router.state.location.href).toBe("/s/book?from=show%3Dseries&mode=add&q=alpha%2Bbeta")
})

it("moves a part once using its displayed version and blocks stale resubmission", async () => {
  const { user, posts } = start("/s/book?mode=edit", { ...page, mode: "edit" })
  await user.click(await screen.findByRole("button", { name: "Move part 2, Launch" }))
  await user.click(await screen.findByRole("button", { name: "Move up" }))
  await screen.findByRole("alert")
  expect(posts.map((p) => Object.fromEntries(p))).toEqual([
    { action: "move", artifact: "second", position: "1", version: "4" },
  ])
  expect(screen.getByRole("button", { name: "Save details" }).hasAttribute("disabled")).toBe(true)
})

it("withholds move controls when a series contains unavailable parts", async () => {
  start("/s/book?mode=edit", { ...page, mode: "edit", count: 3 })
  await screen.findByRole("button", { name: "Remove unavailable artifacts" })
  expect(screen.queryByRole("button", { name: /Move part/ })).toBeNull()
})

// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest"
import { act, cleanup, render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { QueryClientProvider } from "@tanstack/react-query"
import { createMemoryHistory, createRouter, RouterProvider } from "@tanstack/react-router"
import { createNavigationClient } from "@/api/navigation"
import { routeTree } from "@/routeTree.gen"
import { parseSearch, stringifySearch } from "@/urls"
import type { Schema } from "./shared"

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

async function start(url: string, respond: (path: string, fields?: URLSearchParams) => Response) {
  let teamId = "team"
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }))
  vi.stubGlobal("scrollTo", vi.fn())
  vi.stubGlobal("fetch", async (path: string, init?: RequestInit) => {
    if (path === "/_/api/v1/session")
      return Response.json({
        userId: "owner",
        displayName: "Owner",
        admin: false,
        local: false,
        teamsEnabled: true,
        home: "/t/" + teamId + "/",
        teamId,
        teams: [],
      })
    if (path.endsWith("/_/api/v1/recent")) return Response.json({ items: [] })
    return respond(path, init?.body instanceof URLSearchParams ? init.body : undefined)
  })
  const client = createNavigationClient(() => client.clear())
  const router = createRouter({
    routeTree,
    context: { queryClient: client },
    parseSearch,
    stringifySearch,
    history: createMemoryHistory({ initialEntries: [url] }),
  })
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return {
    user: userEvent.setup(),
    async switchTeam() {
      teamId = "another"
      await act(async () => {
        await client.refetchQueries({ queryKey: ["session"] })
      })
    },
  }
}

it("pairs a reconciled image draft with its new version and focuses validation errors", async () => {
  const page: Schema["MetadataEdit"] = {
    label: "Figure",
    home: "/",
    version: 1,
    format: "image",
    detailsUrl: "/p/figure--a?panel=details#edit-metadata",
    title: "Figure",
    titleRequired: true,
    summary: "",
    slug: "figure",
    alt: "Diagram",
    canonical: "",
    cover: "",
    coverEligible: false,
    maxTitle: 90,
    maxSummary: 240,
    maxSlug: 50,
    conflict: false,
  }
  const writes: URLSearchParams[] = []
  const { user, switchTeam } = await start("/p/a/metadata/edit", (path, fields) => {
    if (path !== "/_/api/v1/artifacts/a/metadata") return new Response(null, { status: 404 })
    if (!fields) return Response.json(page)
    writes.push(fields)
    const current = { ...page, version: 2, alt: "Revised", summary: "New summary" }
    return writes.length === 1
      ? Response.json({ ...current, conflict: true }, { status: 409 })
      : Response.json({ ...current, errors: { alt_text: "Describe this image" } }, { status: 422 })
  })
  const alt = await screen.findByLabelText("Alt text")
  await user.clear(alt)
  await user.type(alt, "Revised")
  await switchTeam()
  expect(await screen.findByDisplayValue("Revised")).toBe(alt)
  await user.click(screen.getByRole("button", { name: "Save" }))
  expect(await screen.findByRole("alert")).toBe(document.activeElement)
  expect(screen.getByDisplayValue("New summary")).toBeTruthy()
  await user.click(screen.getByRole("button", { name: "Save" }))
  await screen.findByText("Describe this image")
  expect(document.activeElement).toBe(screen.getByLabelText("Alt text"))
  expect(
    writes.map((fields) => [
      fields.get("expected_version"),
      fields.get("alt_text"),
      fields.has("cover_image_url"),
    ]),
  ).toEqual([
    ["1", "Revised", false],
    ["2", "Revised", false],
  ])
  expect(writes[1]?.get("summary")).toBe("New summary")
})

it("refreshes saved membership and keeps other series unavailable through filtering", async () => {
  const row = { id: "one", title: "Architecture", version: 4, count: 0, in: false }
  const other = { ...row, id: "two", title: "Other" }
  const writes: URLSearchParams[] = []
  const { user } = await start("/p/a/add-to?from=view%3Dgrid", (path, fields) => {
    if (fields) {
      writes.push(fields)
      return Response.json({ redirect: "/p/a/add-to?from=view%3Dgrid" })
    }
    const filtered = path.endsWith("&q=Other")
    const page: Schema["AddToPage"] = {
      label: "Plans",
      home: "/",
      backUrl: "/p/plans--a?from=view%3Dgrid",
      newCollection: "/groups/new?kind=collection&artifact=a",
      query: filtered ? "Other" : "",
      collections: [],
      more: false,
      ...(writes.length
        ? { inSeries: row.title }
        : { newSeries: "/groups/new?kind=series&artifact=a" }),
      series: filtered
        ? [other]
        : [{ ...row, in: !!writes.length, version: writes.length ? 5 : 4 }, other],
    }
    return Response.json(page)
  })
  const choice = await screen.findByRole("checkbox", { name: /Architecture/ })
  await user.click(choice)
  await waitFor(() => expect(choice.getAttribute("aria-checked")).toBe("true"))
  expect(writes.map((fields) => Object.fromEntries(fields))).toEqual([
    { group: "one", action: "add", expected_version: "4" },
  ])
  await user.type(screen.getByRole("searchbox", { name: "Find a collection or series" }), "Other")
  await waitFor(() => expect(screen.queryByRole("checkbox", { name: /Architecture/ })).toBeNull())
  const disabled = await screen.findByRole("checkbox", { name: /Other/ })
  expect(disabled.hasAttribute("disabled")).toBe(true)
  expect(screen.queryByRole("link", { name: /New series/ })).toBeNull()
})

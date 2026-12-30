// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest"
import { cleanup, render, screen, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { QueryClientProvider } from "@tanstack/react-query"
import { createMemoryHistory, createRouter, RouterProvider } from "@tanstack/react-router"
import { createNavigationClient } from "@/api/navigation"
import { routeTree } from "@/routeTree.gen"
import { parseSearch, stringifySearch } from "@/urls"
import { diff, type Diff, type Revision } from "./schema"
import { changePage } from "./search"

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

const header: Omit<Revision, "persona" | "snapshot" | "body" | "htmlSource" | "file"> = {
  id: "item",
  title: "Current title",
  path: "/p/current--item",
  home: "/t/notes/",
  version: 2,
  total: 2,
  format: "html",
  saved: "2026-09-01T00:00:00Z",
  note: "",
  via: "web",
  older: "",
  newer: "",
}
const payload = '<img alt="unsafe" src="https://example.com/tracker"><script>alert(1)</script>'

it("opens the author snapshot and comparison directly, keeps library filters and treats HTML as text", async () => {
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }))
  vi.stubGlobal("scrollTo", vi.fn())
  vi.stubGlobal("scrollBy", vi.fn())
  const snapshot: Revision = {
    ...header,
    older: "/p/item/revisions/1",
    body: "Explanation",
    htmlSource: payload,
    persona: "Notes",
    snapshot: [{ label: "Title", value: "Second" }],
  }
  const comparison: Diff = {
    ...header,
    fields: [
      {
        label: "Title",
        was: "First",
        now: "Second",
        emptyText: "Untitled",
        changed: true,
        unavailable: false,
      },
    ],
    body: { added: 0, removed: 0, rows: [] },
    html: {
      added: 1,
      removed: 0,
      rows: [{ gap: 0, old: 0, new: 1, kind: "ins", text: payload, continued: false }],
    },
  }
  const paths: string[] = []
  vi.stubGlobal("fetch", async (path: string) => {
    paths.push(path)
    if (path === "/_/api/v1/session")
      return Response.json({
        userId: "owner",
        displayName: "Owner",
        local: false,
        admin: false,
        teamsEnabled: true,
        teamId: "other",
        home: "/t/other/",
        teams: [{ id: "notes", slug: "notes", name: "Notes", admin: false }],
      })
    if (path === "/t/notes/_/api/v1/recent") return Response.json({ items: [] })
    if (path === "/_/api/v1/artifacts/item/revisions/2") return Response.json(snapshot)
    if (path === "/_/api/v1/artifacts/item/revisions/2/diff") return Response.json(comparison)
    return new Response(null, { status: 404 })
  })
  const queryClient = createNavigationClient(() => queryClient.clear())
  const from = "q=release&type=html&type=page"
  const router = createRouter({
    routeTree,
    context: { queryClient },
    parseSearch,
    stringifySearch,
    trailingSlash: "preserve",
    history: createMemoryHistory({
      initialEntries: ["/p/item/revisions/2" + stringifySearch({ from })],
    }),
  })
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  const source = await screen.findByRole("region", { name: "HTML source" }, { timeout: 4000 })
  expect(source.textContent).toContain(payload)
  expect(source.querySelector("img,script")).toBeNull()
  const crumbs = screen.getByRole("navigation", { name: "Breadcrumb" })
  expect(within(crumbs).getByRole("link", { name: "Artifacts" }).getAttribute("href")).toBe(
    "/t/notes/?" + from,
  )
  await userEvent.click(screen.getByRole("link", { name: "Compare with v1" }))
  await screen.findByRole("heading", { name: "Changes in v2" })
  const insert = screen.getByText(payload)
  expect(insert.closest("ins")).not.toBeNull()
  expect(insert.querySelector("img,script")).toBeNull()
  expect(screen.getByText("First").closest("del")).not.toBeNull()
  expect(router.state.location.search.from).toBe(from)
  expect(paths).not.toContain("/_/api/v1/artifacts/item")
  expect(paths).toContain("/t/notes/_/api/v1/recent")
})

it("binds both historical originals to adjacent versions and preserves the opposite cursor", () => {
  const file = (version: number) => ({
    version,
    name: "log.txt",
    sizeBytes: 10,
    sha256: "a".repeat(64),
    lines: 1,
    formulaCells: 0,
    records: 0,
    root: "",
    depth: 0,
    mime: "text/plain",
    frames: 0,
    downloadUrl: "/_/files/item/revisions/" + version + "/original",
  })
  const comparison = {
    ...header,
    format: "txt",
    fields: [],
    file: {
      before: file(1),
      after: file(2),
      large: false,
      unchanged: true,
      added: 0,
      removed: 0,
      rows: [],
      previous: "",
      next: "",
    },
  }
  expect(diff.safeParse(comparison).success).toBe(true)
  comparison.file.before.downloadUrl = comparison.file.after.downloadUrl
  expect(diff.safeParse(comparison).success).toBe(false)
  expect(
    changePage(
      {
        from: "q=logs",
        before_offset: "45",
        before_end: "81",
        after_line: "7",
        after_json_view: "tree",
      },
      "before_",
      { line: "96" },
    ),
  ).toEqual({ from: "q=logs", before_line: "96", after_line: "7", after_json_view: "tree" })
})

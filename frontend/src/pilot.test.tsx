// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest"
import { cleanup, render, screen, within, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { QueryClientProvider } from "@tanstack/react-query"
import { createNavigationClient } from "./api/navigation"
import { createMemoryHistory, createRouter, RouterProvider } from "@tanstack/react-router"
import { enhance } from "./enhance"
import { routeTree } from "./routeTree.gen"
import { parseSearch, stringifySearch } from "./urls"
import {
  responses,
  settleMs,
  type Artifact,
  type Entry,
  type Library,
  type Session,
} from "./api/client"

const session: Session = {
  userId: "one",
  displayName: "Reader",
  local: false,
  admin: false,
  home: "/t/notes/",
  teamId: "team",
  teamsEnabled: true,
  teams: [{ slug: "notes", name: "Notes", id: "team", admin: false }],
}
const entry: Entry = {
  id: "item",
  title: "Release checklist",
  path: "/p/release--item",
  format: "page",
  status: "published",
  visibility: "team",
  updatedAt: "2026-09-01T00:00:00Z",
  archived: false,
  metric: "2 min read",
  summary: "",
  author: "",
  cover: "",
  groups: [],
}
const library: Library = {
  items: [entry, { ...entry, id: "file", format: "html", title: "Chart", path: "/p/chart--file" }],
  total: 2,
  offset: 0,
  limit: 2,
  archivedTotal: 0,
  formats: [
    { value: "page", label: "Pages", count: 1 },
    { value: "markdown", label: "Markdown", count: 0 },
  ],
}
const article: Artifact = {
  ...entry,
  format: "page",
  hasSource: true,
  canCopy: true,
  downloadUrl: "/_/source/item",
  home: session.home,
  bodyHtml:
    "<h1>Release checklist</h1><h2 id='step'>Build</h2><p>Review the changes.</p><pre><code>go test</code></pre>",
  canEdit: false,
  canDelete: false,
  byline: "Written by Dana’s agent using Notes persona",
  version: 2,
  copyUrl: "",
}

beforeEach(() => {
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }))
  HTMLDialogElement.prototype.showModal = function () {
    this.open = true
  }
  HTMLDialogElement.prototype.close = function () {
    this.open = false
  }
  vi.stubGlobal("scrollTo", vi.fn())
  vi.stubGlobal("scrollBy", vi.fn())
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

function start(
  url: string,
  artifact = article,
  account = session,
  results = library,
  recent: Entry[] = [],
) {
  const requests: string[] = []
  vi.stubGlobal("fetch", async (path: string) => {
    requests.push(path)
    if (path.startsWith("/_/api/v1/session")) return Response.json(account)
    if (path.startsWith(account.home + "_/api/v1/library")) return Response.json(results)
    if (path === account.home + "_/api/v1/recent") return Response.json({ items: recent })
    if (path.startsWith(account.home + "_/api/v1/search?"))
      return Response.json({ items: [entry], groups: [], total: 1, archivedTotal: 0 })
    const [endpoint, params] = path.split("?")
    if (endpoint === "/_/files/item/2/page")
      return Response.json({
        rows: [{ line: 2, offset: 4, text: "text", level: 0, continued: false }],
      })
    if (
      endpoint === "/_/api/v1/artifacts/" + artifact.path.slice(3) ||
      endpoint === "/_/api/v1/artifacts/" + artifact.id
    ) {
      const pin = new URLSearchParams(params).get("file_version")
      if (pin && pin !== String(artifact.version)) return new Response(null, { status: 409 })
      return Response.json(artifact)
    }
    if (endpoint === "/_/api/v1/artifacts/" + artifact.id + "/details")
      return Response.json({
        version: artifact.version,
        canGroup: artifact.home !== "/admin",
        facts: [{ label: "Size", value: "2 min read" }],
        fileName: "",
        cover: "",
        canonical: "",
        owner: artifact.canEdit
          ? {
              createdAt: article.updatedAt,
              slug: "release",
              revisions: [2, 1].map((version) => ({
                version,
                createdAt: article.updatedAt,
                status: "published",
                visibility: "team",
                team: "Notes",
                note: "Saved",
                via: "web",
              })),
            }
          : undefined,
      })
    if (endpoint === "/_/api/v1/artifacts/" + artifact.id + "/source") {
      const second = new URLSearchParams(params).has("offset")
      return Response.json({
        facts: "2 lines",
        startsInsideLine: false,
        continues: false,
        lines: [{ number: second ? 2 : 1, html: second ? "last line" : "first line" }],
        previous: "",
        next: second ? "" : "view=source&file_version=2&offset=11",
      })
    }
    return new Response(null, { status: 404 })
  })
  const client = createNavigationClient(() => client.clear())
  const router = createRouter({
    routeTree,
    context: { queryClient: client },
    defaultStaleReloadMode: "blocking",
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
  return { router, client, requests, user: userEvent.setup() }
}

it("drops cached Recent titles when the team rejects a refresh", async () => {
  const title = "Formerly shared"
  const { client } = start(session.home, article, session, library, [{ ...entry, title }])
  await screen.findAllByText(title, {}, { timeout: 4000 })
  vi.stubGlobal("fetch", async () => new Response(null, { status: 404 }))
  await client.refetchQueries({
    queryKey: [session.userId, session.teamId, session.home + "_/api/v1/recent"],
  })
  await waitFor(() => expect(screen.queryAllByText(title)).toHaveLength(0))
})

it("returns focus to the opened row only after a keyboard open", async () => {
  const { user, router } = start(session.home)
  const rows = await screen.findByRole("region", { name: "Artifact results" })
  within(rows).getByRole("link", { name: entry.title }).focus()
  await user.keyboard("{Enter}")
  await screen.findByText("Review the changes.")
  router.history.back()
  const back = await screen.findByRole("region", { name: "Artifact results" })
  await waitFor(() =>
    expect(document.activeElement).toBe(within(back).getByRole("link", { name: entry.title })),
  )
})

it("keeps repeated types and literal search text through previews, reader, focus and return", async () => {
  const query = "q=001%2B2&sort=title&type=page&type=markdown"
  const { requests, user, router } = start(session.home + "?" + query)
  const rows = await screen.findByRole("region", { name: "Artifact results" })
  expect(requests).toContain("/_/api/v1/session?slug=notes")
  expect(requests).toContain("/t/notes/_/api/v1/library?" + query)
  expect(within(rows).getByRole("link", { name: "Chart" }).getAttribute("href")).toBe(
    "/p/chart--file?from=" + encodeURIComponent(query),
  )
  await user.click(screen.getByRole("button", { name: "Preview" }))
  await user.click(within(rows).getByRole("link", { name: entry.title }))
  await screen.findByText("Review the changes.")
  expect(screen.getAllByRole("heading", { name: entry.title })).toHaveLength(1)
  await user.keyboard("f")
  await screen.findByRole("link", { name: /Exit focus/ })
  expect(router.state.location.search.focus).toBe("1")
  await user.keyboard("{Escape}")
  await user.click(await screen.findByRole("link", { name: "Back to artifacts" }))
  await screen.findByRole("region", { name: "Artifact results" })
  expect(router.state.location.href).toBe(session.home + "?" + query)
  // The device keeps the layout; the address and the request do not carry it.
  expect(screen.getByRole("button", { name: "Preview" }).getAttribute("aria-pressed")).toBe("true")
  expect(requests.filter((path) => path.includes("view="))).toEqual([])
  expect(document.activeElement).toBe(document.body)
  expect(requests.filter((path) => path.startsWith("/_/api/v1/session"))).toEqual([
    "/_/api/v1/session?slug=notes",
    "/_/api/v1/session",
    "/_/api/v1/session?slug=notes",
  ])
})

it("opens previews from an old grid link without remembering them", async () => {
  const { requests, user, router } = start(session.home + "?view=grid")
  await screen.findByRole("region", { name: "Artifact results" })
  const preview = () => screen.getByRole("button", { name: "Preview" }).getAttribute("aria-pressed")
  expect(preview()).toBe("true")
  expect(requests).toContain("/t/notes/_/api/v1/library")
  await user.click(screen.getByRole("button", { name: "Compact" }))
  await waitFor(() => expect(router.state.location.href).toBe(session.home))
  expect(preview()).toBe("false")
})

it.each([true, false])(
  "rechecks deployed sessions, reuses only personal Recent and revalidates Back (local=%s)",
  async (local) => {
    const account = { ...session, teamsEnabled: false, local, teams: [], home: "/" }
    const { requests, user } = start("/", { ...article, home: "/" }, account)
    await user.click(await screen.findByRole("link", { name: entry.title }))
    await screen.findByText("Review the changes.")
    vi.useFakeTimers({ toFake: ["Date"] })
    vi.setSystemTime(Date.now() + settleMs)
    await user.click(await screen.findByRole("link", { name: "Back to artifacts" }))
    await screen.findByRole("region", { name: "Artifact results" })
    expect(requests.filter((path) => path === "/_/api/v1/session")).toHaveLength(local ? 1 : 3)
    expect(requests.filter((path) => path === "/_/api/v1/recent")).toHaveLength(1)
    expect(requests.filter((path) => path === "/_/api/v1/library")).toHaveLength(2)
  },
)

it.each([
  { canEdit: false, canDelete: false },
  { canEdit: false, canDelete: true },
  { canEdit: true, canDelete: true },
])("exposes only permitted actions for $canEdit / $canDelete", async ({ canEdit, canDelete }) => {
  const { user } = start(entry.path, { ...article, canEdit, canDelete, format: "markdown" })
  await user.click(await screen.findByRole("button", { name: "More actions" }))
  const source = await screen.findByRole("link", { name: /View source/ })
  expect(source.getAttribute("href")).toBe(entry.path + "?view=source")
  expect(screen.queryByRole("link", { name: /Revisions/ }) !== null).toBe(canEdit)
  expect(screen.queryByRole("link", { name: /Edit metadata/ }) !== null).toBe(canEdit)
  expect(screen.queryByRole("button", { name: /Delete/ }) !== null).toBe(canDelete)
})

it("accepts HTML explanations and rejects external navigation in the API projection", () => {
  expect(responses.artifact.safeParse({ ...article, format: "html" }).success).toBe(true)
  expect(
    responses.artifact.safeParse({ ...article, downloadUrl: "//elsewhere.invalid/" }).success,
  ).toBe(false)
  expect(responses.session.safeParse({ ...session, home: "//elsewhere.invalid/" }).success).toBe(
    false,
  )
  expect(
    responses.recent.safeParse({ items: [{ ...entry, path: "javascript:alert(1)" }] }).success,
  ).toBe(false)
})

function grouped(...groups: Entry["groups"]) {
  start("/t/notes/?type=page", article, session, { ...library, items: [{ ...entry, groups }] })
  return screen.findByRole("region", { name: "Artifact results" })
}

it("keeps a row's group behind a labelled icon that opens on hover or a press", async () => {
  const user = userEvent.setup()
  const row = within(await grouped({ title: "Go performance", path: "/c/go", part: 0, total: 12 }))
  const toggle = await row.findByRole("button", { name: "In a collection: Go performance" })
  expect(row.queryByText("Go performance")).toBeNull()
  await user.hover(toggle)
  const card = within(await screen.findByRole("dialog", { name: "In a collection" }))
  const link = card.getByRole("link", { name: /Go performance.*12 artifacts/ })
  expect(link.getAttribute("href")).toBe("/c/go?from=type%3Dpage")
  await user.click(toggle)
  await user.unhover(toggle)
  await new Promise((resolve) => setTimeout(resolve, 300))
  expect(screen.getByRole("dialog")).toBeTruthy()
  await user.keyboard("{Escape}")
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
})

it("lists a row's groups in a sheet on a small screen", async () => {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: query === "(max-width: 47.99rem)",
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }))
  const user = userEvent.setup()
  const row = within(
    await grouped(
      { title: "Shipping", path: "/s/abc", part: 2, total: 4 },
      { title: "Database notes", path: "/c/db", part: 0, total: 1 },
    ),
  )
  await user.click(await row.findByRole("button", { name: "In 2 collections and series" }))
  const sheet = within(await screen.findByRole("dialog", { name: "In 2 collections and series" }))
  expect(sheet.getByRole("link", { name: /Shipping.*Part 2 of 4/ }).getAttribute("href")).toBe(
    "/s/abc?from=type%3Dpage",
  )
  expect(sheet.getByRole("link", { name: /Database notes.*1 artifact$/ })).toBeTruthy()
  await user.click(sheet.getByRole("button", { name: "Close" }))
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
})

it("retains the series path and filters on a direct reader visit", async () => {
  const order = {
    groups: [{ title: "Shipping", path: "/s/abc" }],
    items: [
      { title: "Plan", path: "/p/plan--one" },
      { title: article.title, path: article.path },
      { title: "Deliver", path: "/p/deliver--three" },
    ],
    part: 2,
  }
  start(article.path + "?from=type%3Dpage", { ...article, order })
  const series = within(await screen.findByRole("navigation", { name: "Shipping" }))
  expect(series.getByRole("link", { name: /Next.*Deliver/ }).getAttribute("href")).toBe(
    "/p/deliver--three?from=type%3Dpage",
  )
  expect(series.getByRole("link", { name: /Previous.*Plan/ }).getAttribute("href")).toBe(
    "/p/plan--one?from=type%3Dpage",
  )
})

it("opens the group menu on the artifact being read and hops from there", async () => {
  // jsdom has no layout; the arrows skip choices that are not drawn.
  vi.spyOn(Element.prototype, "getClientRects").mockReturnValue(
    Object.assign([new DOMRect()], { item: () => null }),
  )
  const order = {
    groups: [
      { title: "Shipping", path: "/c/abc" },
      { title: "Reviews", path: "/c/def" },
    ],
    items: [
      { title: "Plan", path: "/p/plan--one" },
      { title: article.title, path: article.path },
      { title: "Deliver", path: "/p/deliver--three" },
    ],
    part: 0,
  }
  const { router, user } = start(article.path, { ...article, order })
  const bar = within(await screen.findByRole("navigation", { name: "Artifact controls" }))
  await user.click(bar.getByRole("button", { name: "Shipping" }))
  const menu = within(await screen.findByRole("dialog", { name: "Shipping" }))
  const current = menu.getByRole("link", { name: article.title })
  expect(current.getAttribute("aria-current")).toBe("page")
  await waitFor(() => expect(document.activeElement).toBe(current))
  expect(menu.getByRole("link", { name: "Open collection" }).getAttribute("href")).toBe("/c/abc")
  expect(menu.getByRole("link", { name: "Also in Reviews" }).getAttribute("href")).toBe("/c/def")
  // Not the author's: offered once the details say the member may group it.
  expect(
    (await menu.findByRole("link", { name: "Add to collection or series…" })).getAttribute("href"),
  ).toMatch(/^\/p\/item\/add-to/)
  await user.keyboard("{ArrowUp}")
  expect(document.activeElement).toBe(menu.getByRole("link", { name: "Plan" }))
  await user.keyboard("{ArrowDown}{ArrowDown}{Enter}")
  await waitFor(() => expect(router.state.location.pathname).toBe("/p/deliver--three"))
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "Shipping" })).toBeNull())
})

it("keeps operator-only readers out of team APIs", async () => {
  const operator = { ...session, admin: true, home: "/admin", teams: [], teamId: "" }
  const { requests } = start(entry.path, { ...article, home: operator.home }, operator)
  await screen.findByText("Review the changes.")
  expect(requests).toEqual(["/_/api/v1/session", "/_/api/v1/artifacts/release--item"])
  expect(screen.queryByRole("combobox")).toBeNull()
  expect(screen.getAllByRole("link", { name: "Admin" })[0]?.getAttribute("href")).toBe("/admin")
})

it("uses unscoped local endpoints and offers only local controls", async () => {
  const local = { ...session, teamsEnabled: false, local: true, teams: [], home: "/" }
  const { requests } = start("/", article, local)
  await screen.findByRole("region", { name: "Artifact results" })
  expect(requests).toContain("/_/api/v1/library")
  expect(requests).toContain("/_/api/v1/recent")
  expect(screen.queryByRole("button", { name: "Access" })).toBeNull()
  expect(screen.queryByRole("navigation", { name: "Show" })).toBeNull()
  expect(screen.getByRole("link", { name: "Settings", hidden: true }).getAttribute("href")).toBe(
    "/settings",
  )
})

it("matches library filter labels and collapses duplicate or empty type values", async () => {
  const { requests } = start(
    session.home + "?type=page&type=&type=page&visibility=link&status=published",
  )
  const chips = within(await screen.findByRole("navigation", { name: "Filters in effect" }))
  expect(chips.getByRole("link", { name: "Remove Pages" })).toBeTruthy()
  expect(chips.getByRole("link", { name: "Remove Published" })).toBeTruthy()
  expect(chips.getByRole("link", { name: "Remove Unlisted" })).toBeTruthy()
  expect(requests).toContain("/t/notes/_/api/v1/library?status=published&type=page&visibility=link")
})

it("keeps filters when paging and resets offset after a type change", async () => {
  const { requests, user } = start(
    session.home + "?scope=mine&type=page&offset=2",
    article,
    session,
    {
      ...library,
      offset: 2,
      total: 8,
    },
  )
  await user.click(await screen.findByRole("button", { name: "Next" }))
  await waitFor(() =>
    expect(requests).toContain("/t/notes/_/api/v1/library?offset=4&scope=mine&type=page"),
  )
  await user.click(screen.getByRole("button", { name: "Type: Pages" }))
  await user.click(await screen.findByRole("checkbox", { name: /Markdown/ }))
  await waitFor(() =>
    expect(requests).toContain("/t/notes/_/api/v1/library?scope=mine&type=page&type=markdown"),
  )
})

it("offers the archived filter only where the library shows search results", async () => {
  start(session.home)
  await screen.findByRole("region", { name: "Artifact results" })
  expect(screen.queryByRole("button", { name: "Archived" })).toBeNull()
  cleanup()
  const { requests, user } = start(session.home + "?q=release&archived=include")
  expect(await screen.findByRole("button", { name: "Archived: With archived" })).toBeTruthy()
  expect(requests).toContain("/t/notes/_/api/v1/library?archived=include&q=release")
  await user.click(screen.getByRole("link", { name: "Remove “release”" }))
  await waitFor(() => expect(requests).toContain("/t/notes/_/api/v1/library"))
})

it("offers archived matches when a search finds nothing else", async () => {
  const none = { ...library, items: [], total: 0, archivedTotal: 1 }
  const { requests, user } = start(session.home + "?q=release", article, session, none)
  await screen.findByText("1 archived artifact matches.")
  await user.click(screen.getByRole("link", { name: "Show archived" }))
  await waitFor(() =>
    expect(requests).toContain("/t/notes/_/api/v1/library?archived=include&q=release"),
  )
})

it("mounts interactive content only in the trusted opaque sandbox and restores fallback on teardown", () => {
  const root = document.createElement("div")
  root.innerHTML =
    '<section data-post-component><template class="post-component__payload">{"title":"Sample","version":1,"html":"content"}</template><div class="post-component__mount"></div><div class="post-component__fallback">Explanation</div></section>'
  try {
    document.body.dataset.componentRuntime = "https://elsewhere.invalid/static/interactive.html"
    const invalid = enhance(root)
    expect(root.querySelector("iframe")).toBeNull()
    invalid()
    document.body.dataset.componentRuntime = "/static/interactive.html?v=2"
    const stop = enhance(root)
    expect(root.querySelector("iframe")?.getAttribute("sandbox")).toBe("allow-scripts")
    expect(root.querySelector("details")?.textContent).toContain("Explanation")
    stop()
    expect(root.querySelector("iframe")).toBeNull()
    expect(root.querySelector("details")).toBeNull()
    expect(root.textContent).toBe("Explanation")
  } finally {
    delete document.body.dataset.componentRuntime
  }
})

const original = "/_/files/item/2/original"
const json: Artifact = {
  ...article,
  format: "json",
  bodyHtml: "",
  downloadUrl: original,
  file: {
    format: "json",
    name: "sample.json",
    lines: 2,
    sizeBytes: 20,
    depth: 1,
    originalUrl: original,
    pageUrl: "/_/files/item/2/page",
    workerUrl: "/static/js/json-worker.js?v=123456781234",
    initial: {
      root: { kind: "array", index: 0, entry: 0, start: 0, end: 20, count: 1 },
      rows: [{ kind: "number", index: 0, entry: 1, start: 1, end: 2, preview: "1" }],
    },
  },
}

it("keeps the HTML frame across focus, About and Source, restoring the menu trigger", async () => {
  const html = { ...article, id: "file", path: "/p/chart--file", downloadUrl: "/_/source/file" }
  const { router, user, requests } = start(session.home, { ...html, format: "html" })
  await user.click(await screen.findByRole("link", { name: "Chart" }))
  await screen.findByRole("button", { name: "Close panel" })
  const frame = document.querySelector("main iframe")
  if (!frame) throw new Error("Missing HTML frame")
  expect(requests.some((url) => url.includes("/source"))).toBe(false)
  const tabs = within(screen.getByRole("navigation", { name: "Panel" }))
  await user.click(tabs.getByRole("link", { name: "Details" }))
  await screen.findByRole("region", { name: "Artifact metadata" })
  expect(frame.isConnected).toBe(true)
  await user.click(
    within(screen.getByRole("navigation", { name: "Panel" })).getByRole("link", { name: "About" }),
  )
  await screen.findByRole("complementary", { name: "About" })
  expect(frame.isConnected).toBe(true)
  await user.click(screen.getByRole("button", { name: "Close panel" }))
  await waitFor(() => expect(router.state.location.search.panel).toBe("none"))
  await user.keyboard("f")
  await screen.findByRole("link", { name: /Exit focus/ })
  expect(frame.isConnected).toBe(true)
  await user.keyboard("{Escape}")
  const trigger = await screen.findByRole("button", { name: "More actions" })
  await user.click(trigger)
  await user.click(await screen.findByRole("link", { name: /View source/ }))
  const dialog = await screen.findByRole("dialog", { name: /Source of/ })
  expect(frame.isConnected).toBe(true)
  await user.click(within(dialog).getByRole("button", { name: "Close source" }))
  await waitFor(() => expect(document.activeElement).toBe(trigger))
  expect(router.state.location.search).toEqual({ panel: "none" })
  await user.click(screen.getByRole("button", { name: "About" }))
  await waitFor(() => expect(router.state.location.search.panel).toBe("about"))
  expect(frame.isConnected).toBe(true)
})

it("replaces Source pages and returns to the selected JSON row on Back", async () => {
  const from = "type=json&type=csv"
  const url = entry.path + "?from=" + encodeURIComponent(from)
  const { requests, router, user } = start(url, json)
  const tree = await screen.findByRole("tree")
  const [row, child] = within(tree).getAllByRole("treeitem")
  if (!row || !child) throw new Error("Missing tree rows")
  row.focus()
  await user.keyboard("{ArrowDown}")
  const selected = document.activeElement
  expect(selected).toBe(child)
  await user.keyboard("u")
  await screen.findByText("first line")
  expect(requests).toContain("/_/api/v1/artifacts/item/source?file_version=2")
  await user.click(screen.getByRole("link", { name: "Next page" }))
  await screen.findByText("last line")
  expect(router.state.location.search).toMatchObject({ from, file_version: "2", offset: "11" })
  router.history.back()
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
  expect(router.state.location.href).toBe(url)
  expect(document.activeElement).toBe(selected)
  expect(tree.isConnected).toBe(true)
  router.history.forward()
  await screen.findByText("last line")
  await user.click(screen.getByRole("button", { name: "Close source" }))
  await waitFor(() => expect(router.state.location.href).toBe(url))
  expect(requests.filter((path) => path.includes("/release--item"))).toHaveLength(1)
})

it("checks a deep link's version and keeps Source ahead of Focus", async () => {
  const url = entry.path + "?file_version=2&focus=1&from=type%3Djson&json_view=original&tail=1"
  const { requests, router, user } = start(url, json)
  await screen.findByText("first line")
  expect(requests).toContain("/_/api/v1/artifacts/release--item?file_version=2")
  expect(requests).toContain("/_/api/v1/artifacts/item/source?file_version=2&tail=1")
  expect(screen.queryByRole("link", { name: /Exit focus/ })).toBeNull()
  await user.click(screen.getByRole("button", { name: "Close source" }))
  await screen.findByRole("link", { name: /Exit focus/ })
  expect(router.history.length).toBe(1)
  expect(router.state.location.search).toEqual({ file_version: "2", from: "type=json", focus: "1" })
})

it("offers a clean reload without displaying stale content for a superseded file", async () => {
  start(entry.path + "?file_version=1&view=source&offset=11&from=type%3Djson", json)
  const reload = await screen.findByRole("link", { name: "Reload artifact" })
  expect(reload.getAttribute("href")).toBe(entry.path + "?from=type%3Djson")
  expect(screen.queryByText(article.title)).toBeNull()
})

it("leaves presentation keys to the live deck in the focus dock", async () => {
  const { router, user } = start(entry.path, {
    ...article,
    format: "slides",
    bodyHtml: `<div data-slides>
      <section id="slide-1" class="slide">Agenda</section>
      <section id="slide-2" class="slide">Discussion</section>
    </div>`,
  })
  const slide = await screen.findByText("Agenda")
  await screen.findByRole("complementary", { name: "Slide outline" })
  await user.keyboard("f")
  const dock = await screen.findByRole("navigation", { name: "Focus" })
  const present = within(dock).getByRole("button", { name: "Present" })
  const url = location.href
  try {
    Element.prototype.scrollIntoView = vi.fn()
    await user.click(present)
    await user.keyboard("fu{Control>}k{/Control}{Escape}")
    expect(router.state.location.search).toEqual({ focus: "1" })
    expect(document.activeElement).toBe(present)
    expect(slide.isConnected).toBe(true)
  } finally {
    history.replaceState(null, "", url)
    Reflect.deleteProperty(Element.prototype, "scrollIntoView")
  }
})

it("warns about embedded image metadata and omits text actions", async () => {
  const { user, router } = start(entry.path, {
    ...article,
    format: "image",
    bodyHtml: "",
    canCopy: false,
    hasSource: false,
    downloadUrl: original,
    image: {
      name: "map.png",
      alt: "Map",
      width: 24,
      height: 16,
      animated: false,
      path: "/_/images/item/2",
    },
  })
  await screen.findByRole("img", { name: "Map" })
  await user.keyboard("u")
  expect(router.state.location.href).toBe(entry.path)
  await user.click(screen.getByRole("button", { name: "More actions" }))
  const download = await screen.findByRole("link", { name: "Download" })
  expect(download.getAttribute("href")).toBe(original)
  expect(screen.getByText(/embedded location/)).toBeTruthy()
  expect(screen.queryByRole("link", { name: /View source/ })).toBeNull()
  expect(screen.queryByRole("button", { name: "Copy file" })).toBeNull()
})

it("retains a short artifact address, TXT position and nested filters in Focus", async () => {
  const position = "back=1&end=9&file_version=2&from=type%3Dtxt%26type%3Dlog&line=2&offset=4"
  const { requests, router, user } = start("/p/item?" + position, {
    ...article,
    format: "txt",
    bodyHtml: "",
    hasSource: false,
    downloadUrl: original,
    file: {
      format: "txt",
      name: "sample.txt",
      lines: 2,
      sizeBytes: 9,
      originalUrl: original,
      pageUrl: "/_/files/item/2/page",
      levelsUrl: "",
      workerUrl: "/static/js/file-worker.js?v=123456781234",
    },
  })
  const file = await screen.findByRole("region", { name: "Text file" })
  await user.keyboard("uf")
  await screen.findByRole("link", { name: /Exit focus/ })
  expect(router.state.location.pathname).toBe("/p/item")
  expect(router.state.location.search).toEqual({ ...parseSearch(position), focus: "1" })
  expect(file.isConnected).toBe(true)
  router.history.back()
  const back = await screen.findByRole("link", { name: "Back to artifacts" })
  expect(back.getAttribute("href")).toBe(session.home + "?type=txt&type=log")
  expect(requests.some((request) => request.includes("/source"))).toBe(false)
})

it("removes the mounted reader and actions when Source loses access", async () => {
  const { user } = start(entry.path)
  await screen.findByText("Review the changes.")
  vi.stubGlobal("fetch", async () => new Response(null, { status: 404 }))
  await user.keyboard("u")
  await screen.findByRole("alert")
  await waitFor(() => expect(screen.queryByText("Review the changes.")).toBeNull())
  expect(screen.queryByRole("dialog")).toBeNull()
  expect(screen.queryByRole("button", { name: "More actions" })).toBeNull()
  expect(document.title).not.toContain(article.title)
})

it("requires confirmation before copying or downloading a spreadsheet formula", async () => {
  const confirm = vi.fn(() => false)
  vi.stubGlobal("confirm", confirm)
  const { user, requests } = start(entry.path + "?csv_view=source", {
    ...article,
    format: "csv",
    bodyHtml: "",
    downloadUrl: original,
    file: {
      format: "csv",
      name: "report.csv",
      sizeBytes: 5,
      lines: 1,
      originalUrl: original,
      pageUrl: "/_/files/item/2/page",
      workerUrl: "/static/js/csv-worker.js?v=123456781234",
      hasHeader: false,
      raggedRecords: 0,
      formulaCells: 1,
      sheet: {
        total: 1,
        matched: 1,
        columns: 1,
        hasHeader: false,
        columnStart: 0,
        rowStart: 0,
        headers: null,
        rows: [{ record: 1, cells: [{ text: "=2+2", more: false }] }],
      },
    },
  })
  await screen.findByText("first line")
  await user.click(screen.getByRole("button", { name: "Close source" }))
  await user.click(screen.getByRole("button", { name: "More actions" }))
  await user.click(await screen.findByRole("button", { name: "Copy file" }))
  await user.click(screen.getByRole("link", { name: "Download" }))
  expect(confirm).toHaveBeenCalledTimes(2)
  expect(requests).not.toContain(original)
})

it("retains explicit group and validated library context through panels, Source and Back", async () => {
  const from = "show=series&sort=title"
  const url = article.path + "?from=" + encodeURIComponent(from) + "&group=abc"
  const order = {
    groups: [{ title: "Shipping", path: "/s/abc" }],
    items: [{ title: article.title, path: article.path + "?group=abc" }],
    part: 1,
  }
  const { user, router, requests } = start(url, {
    ...article,
    canEdit: true,
    canDelete: true,
    order,
  })
  await screen.findByText("Review the changes.")
  expect(requests).toContain("/_/api/v1/artifacts/release--item?group=abc")
  expect(screen.getAllByRole("link", { name: "Back to Shipping" })[0]?.getAttribute("href")).toBe(
    "/s/abc?from=" + encodeURIComponent(from),
  )
  await user.keyboard("i")
  const details = within(await screen.findByRole("complementary", { name: "Details" }))
  await details.findByRole("link", { name: "Edit metadata" })
  await user.click(details.getByRole("link", { name: /Revisions/ }))
  const diff = await screen.findByRole("link", { name: "Changes in v2" })
  expect(diff.getAttribute("href")).toBe(
    "/p/item/revisions/2/diff?from=" + encodeURIComponent(from) + "&group=abc",
  )
  expect(screen.queryByRole("link", { name: "Changes in v1" })).toBeNull()
  await user.keyboard("u")
  await screen.findByText("first line")
  expect(router.state.location.search).toMatchObject({
    panel: "revisions",
    group: "abc",
    view: "source",
  })
  router.history.back()
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
  expect(router.state.location.search.panel).toBe("revisions")
  await user.keyboard("{Escape}")
  await waitFor(() => expect(router.state.location.href).toBe(url))
  await user.click(screen.getByRole("link", { name: "Contents" }))
  const contents = within(await screen.findByRole("complementary", { name: "Contents" }))
  expect(contents.getByRole("link", { name: "Build" }).getAttribute("href")).toBe("#step")
  router.history.back()
  await waitFor(() => expect(router.state.location.href).toBe(url))
  expect(requests.filter((p) => p.endsWith("/details"))).toHaveLength(1)
})

it("blocks direct history for team admins while allowing collection membership and confirmed delete", async () => {
  const { user, requests } = start(
    article.path + "?panel=revisions&from=q%3Ddeploy%26next%3Dinvalid",
    { ...article, canDelete: true },
  )
  await screen.findByText("Review the changes.")
  expect(screen.queryByRole("navigation", { name: "Panel" })).toBeNull()
  expect(requests.some((p) => p.endsWith("/details"))).toBe(false)
  await user.click(screen.getByRole("button", { name: "More actions" }))
  await screen.findByRole("link", { name: /Add to collection/ })
  expect(screen.queryByRole("link", { name: /Revisions/ })).toBeNull()
  await user.click(screen.getByRole("button", { name: /Delete/ }))
  const dialog = within(await screen.findByRole("dialog", { name: "Delete this artifact?" }))
  const form = dialog.getByRole("button", { name: "Delete artifact" }).closest("form")
  expect(form?.method).toBe("post")
  expect(form?.getAttribute("action")).toBe("/p/item/delete?from=q%3Ddeploy")
  await user.click(dialog.getByRole("button", { name: "Cancel" }))
  expect(screen.queryByRole("dialog")).toBeNull()
})

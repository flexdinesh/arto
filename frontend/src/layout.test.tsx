// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest"
import { cleanup, render, screen, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { QueryClientProvider } from "@tanstack/react-query"
import { createMemoryHistory, createRouter, RouterProvider } from "@tanstack/react-router"
import { createNavigationClient } from "./api/navigation"
import { routerOptions } from "./router-options"
import { pendingMs } from "./components/pending"
import { settleMs } from "./api/client"
import { routeTree } from "./routeTree.gen"
import type { Artifact, Entry, Library, Session } from "./api/client"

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
  items: [entry],
  total: 1,
  offset: 0,
  limit: 20,
  archivedTotal: 0,
  formats: [{ value: "page", label: "Pages", count: 1 }],
}
const article: Artifact = {
  ...entry,
  format: "page",
  hasSource: true,
  canCopy: true,
  downloadUrl: "/_/source/item",
  home: session.home,
  bodyHtml: "<h1>Release checklist</h1><p>Review the changes.</p>",
  canEdit: false,
  canDelete: false,
  byline: "Written by Dana’s agent",
  version: 2,
  copyUrl: "",
}

type Hold = { path: string; release: () => void }

beforeEach(() => {
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }))
  vi.stubGlobal("scrollTo", vi.fn())
  vi.stubGlobal("scrollBy", vi.fn())
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

// The rail is a closed popover on narrow screens, so queries include hidden nodes.
const hidden = { hidden: true }

// Answers the app's reads. A held path waits until the test releases it.
function start(url: string, artifact = article) {
  const holds: Hold[] = []
  const held = new Set<string>()
  const answers = { library }
  const answer = (path: string) => {
    if (path.startsWith("/_/api/v1/session")) return Response.json(session)
    if (path.startsWith(session.home + "_/api/v1/library")) return Response.json(answers.library)
    if (path === session.home + "_/api/v1/recent") return Response.json({ items: [] })
    if (path.split("?")[0] === "/_/api/v1/artifacts/release--item") return Response.json(artifact)
    return new Response(null, { status: 404 })
  }
  vi.stubGlobal("fetch", async (path: string) => {
    const kind = [...held].find((prefix) => path.startsWith(prefix))
    if (kind) await new Promise<void>((release) => holds.push({ path, release }))
    return answer(path)
  })
  const client = createNavigationClient(() => client.clear())
  const router = createRouter({
    routeTree,
    context: { queryClient: client },
    ...routerOptions,
    history: createMemoryHistory({ initialEntries: [url] }),
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return {
    router,
    answers,
    user: userEvent.setup(),
    hold: (prefix: string) => held.add(prefix),
    release: (prefix: string) => {
      held.delete(prefix)
      for (const hold of holds.splice(0)) hold.release()
    },
  }
}

// The rail around the primary navigation.
function rail(nav: HTMLElement) {
  return nav.closest(".rail")
}

async function primary() {
  return within(await screen.findByRole("navigation", { name: "Primary", ...hidden }))
}

it.each([
  ["/t/notes/", "Artifacts"],
  ["/t/notes/?view=grid", "Artifacts"],
  ["/t/notes/?type=page&view=grid", "Artifacts"],
  ["/t/notes/?q=release", "Artifacts"],
  ["/t/notes/?show=collections", "Collections"],
  ["/t/notes/?show=series", "Series"],
  ["/t/notes/media", "Media"],
])("marks %s as the %s page in the rail", async (url, name) => {
  start(url)
  const nav = await primary()
  expect(nav.getByRole("link", { name, ...hidden }).getAttribute("aria-current")).toBe("page")
  expect(
    nav.getAllByRole("link", hidden).filter((link) => link.hasAttribute("aria-current")),
  ).toHaveLength(1)
})

it.each([
  ["/p/release--item", undefined, "Artifacts"],
  ["/p/release--item?group=abc", [{ title: "Shipping", path: "/s/abc" }], "Series"],
  ["/p/release--item?group=abc", [{ title: "Reading", path: "/c/abc" }], "Collections"],
])("marks where %s was opened from while reading", async (url, groups, name) => {
  const order = groups && { groups, items: [{ title: entry.title, path: entry.path }], part: 1 }
  start(url, { ...article, order })
  await screen.findByText("Review the changes.")
  const nav = await primary()
  expect(nav.getByRole("link", { name, ...hidden }).getAttribute("aria-current")).toBe("true")
})

it("keeps the page and rail until a slow page's skeleton is due", async () => {
  const { user, hold, release } = start("/t/notes/")
  const shell = await screen.findByRole("navigation", { name: "Primary", ...hidden }).then(rail)
  expect(shell).toBeInstanceOf(HTMLElement)
  const results = await screen.findByRole("region", { name: "Artifact results" })

  hold("/_/api/v1/artifacts/")
  const clicked = Date.now()
  await user.click(screen.getByRole("link", { name: entry.title }))
  await new Promise((resolve) => setTimeout(resolve, pendingMs / 3))
  expect(screen.getByRole("region", { name: "Artifact results" })).toBe(results)
  expect(document.querySelector(".reader__title")).toBeNull()
  const pending = await screen.findByText(entry.title, { selector: ".reader__title" })
  expect(Date.now() - clicked).toBeGreaterThanOrEqual(pendingMs - 10)
  expect(pending.closest("main")?.getAttribute("aria-busy")).toBe("true")
  expect(rail(screen.getByRole("navigation", { name: "Primary", ...hidden }))).toBe(shell)
  release("/_/api/v1/artifacts/")
  await screen.findByText("Review the changes.")
  expect(rail(screen.getByRole("navigation", { name: "Primary", ...hidden }))).toBe(shell)
})

it("shows a revisited page at once and updates it in place", async () => {
  const { user, hold, release, answers } = start("/t/notes/")
  await screen.findByRole("region", { name: "Artifact results" })
  await user.click(screen.getByRole("link", { name: entry.title }))
  await screen.findByText("Review the changes.")

  vi.useFakeTimers({ toFake: ["Date"] })
  vi.setSystemTime(Date.now() + settleMs)
  hold(session.home + "_/api/v1/library")
  answers.library = { ...library, items: [{ ...entry, title: "Launch checklist" }] }
  await user.click(screen.getByRole("link", { name: "Back to artifacts" }))
  const row = await screen.findByRole("link", { name: entry.title })
  expect(screen.queryByRole("status")).toBeNull()
  release(session.home + "_/api/v1/library")
  await screen.findByRole("link", { name: "Launch checklist" })
  expect(row.closest("li")?.isConnected).toBe(true)
  vi.useRealTimers()
})

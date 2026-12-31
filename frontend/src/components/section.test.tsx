// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest"
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { QueryClientProvider } from "@tanstack/react-query"
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router"
import type { Session } from "@/api/client"
import { createNavigationClient } from "@/api/navigation"
import { parseSearch, stringifySearch } from "@/urls"
import { Section } from "./section"
import { Shell } from "./shell"

const session: Session = {
  userId: "one",
  displayName: "Reader",
  admin: false,
  local: false,
  home: "/t/docs/",
  teamId: "team",
  teamsEnabled: true,
  teams: [{ id: "team", name: "Docs", slug: "docs", admin: false }],
}
const entry = {
  id: "one",
  title: "Checklist",
  path: "/p/checklist--one",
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

afterEach(() => {
  cleanup()
  delete document.body.dataset.section
  vi.unstubAllGlobals()
})

async function start(path: string, account = session) {
  const area = path.startsWith("/admin")
    ? "admin"
    : path.startsWith("/settings")
      ? "settings"
      : undefined
  if (area) document.body.dataset.section = ""
  vi.stubGlobal("matchMedia", () => ({ addEventListener: vi.fn(), removeEventListener: vi.fn() }))
  vi.stubGlobal("scrollTo", vi.fn())
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => Response.json({ items: [entry], groups: [], total: 1, archivedTotal: 0 })),
  )
  const root = createRootRoute()
  const route = createRoute({
    getParentRoute: () => root,
    path: "$",
    staticData: { nav: area ?? "library" },
    // The layout route mounts the shell; sections render inside it.
    component: () => (
      <Shell session={account}>
        {area ? (
          <Section session={account} area={area} title="Example">
            Content
          </Section>
        ) : (
          <main id="main">Library</main>
        )}
      </Shell>
    ),
  })
  const router = createRouter({
    routeTree: root.addChildren([route]),
    history: createMemoryHistory({ initialEntries: [path] }),
    trailingSlash: "preserve",
    parseSearch,
    stringifySearch,
  })
  render(
    <QueryClientProvider client={createNavigationClient(vi.fn())}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  await screen.findByRole("main")
  return router
}

// Observe the click after React, then suppress jsdom's document navigation.
function nativeClick(link: Element) {
  let intercepted = true
  document.addEventListener(
    "click",
    (event) => {
      intercepted = event.defaultPrevented
      event.preventDefault()
    },
    { once: true },
  )
  fireEvent.click(link)
  expect(intercepted).toBe(false)
}

it("keeps section changes in the router and sends reading links through the browser", async () => {
  const router = await start("/settings/personas/morgan")
  const nav = within(screen.getByRole("navigation", { name: "Settings" }))
  expect(nav.getByRole("link", { current: true }).getAttribute("href")).toBe("/settings/personas")
  const recent = await screen.findByRole("region", { name: "Recent", hidden: true })
  nativeClick(within(recent).getByRole("link", { hidden: true }))
  const primary = screen.getByRole("navigation", { name: "Primary", hidden: true })
  for (const link of within(primary).getAllByRole("link", { hidden: true })) nativeClick(link)
  nativeClick(screen.getByRole("link", { name: "Arto, home", hidden: true }))
  expect(router.state.location.pathname).toBe("/settings/personas/morgan")
  fireEvent.click(nav.getByRole("link", { name: "Docs" }))
  await waitFor(() => expect(router.state.location.pathname).toBe("/t/docs/settings"))
  expect(nav.getByRole("link", { current: "page" }).textContent).toBe("Docs")
})

it("opens Settings and Admin from the library in a new document", async () => {
  await start(session.home, { ...session, admin: true })
  nativeClick(screen.getByRole("link", { name: "Settings", hidden: true }))
  nativeClick(screen.getByRole("link", { name: "Admin", hidden: true }))
})

it("submits search to the library and preserves the query on an artifact result", async () => {
  await start("/settings")
  const form = screen.getAllByRole("search", { hidden: true })[0]
  if (!form) throw new Error("Missing sidebar search")
  const rail = within(form)
  const panel = form.querySelector("[popover]")
  if (!(panel instanceof HTMLElement)) throw new Error("Missing search popover")
  panel.showPopover = vi.fn()
  panel.hidePopover = vi.fn()
  const field = rail.getByRole("combobox", { hidden: true })
  fireEvent.focus(field)
  fireEvent.change(field, { target: { value: "a+b" } })
  const all = await rail.findByText("Search all artifacts")
  const result = await rail.findByRole("option", { hidden: true })
  expect(result.getAttribute("href")).toBe("/p/checklist--one?from=q%3Da%252Bb")
  nativeClick(result)
  expect(all.getAttribute("href")).toBe("/t/docs/?q=a%2Bb")
  nativeClick(all)
  expect(form.getAttribute("action")).toBe(session.home)
  expect(fireEvent.submit(form)).toBe(true)
})

it("keeps teamless admins out of the library and retains logout", async () => {
  await start("/admin/users", { ...session, home: "/admin", admin: true, teams: [], teamId: "" })
  expect(fetch).not.toHaveBeenCalled()
  expect(screen.queryByRole("combobox", { hidden: true })).toBeNull()
  expect(screen.getByText("Log out").closest("form")?.action).toBe(location.origin + "/logout")
  const admin = within(screen.getByRole("navigation", { name: "Admin" }))
  expect(admin.getByRole("link", { current: "page" }).getAttribute("href")).toBe("/admin/users")
  expect(admin.getByRole("link", { name: "Teams" }).getAttribute("href")).toBe("/admin/teams")
})

it("offers the local agent setup without the deployed account menu", async () => {
  await start("/settings", { ...session, local: true, home: "/", teamsEnabled: false, teams: [] })
  const nav = within(screen.getByRole("navigation", { name: "Settings" }))
  expect(nav.getByRole("link", { current: "page" }).textContent).toBe("Appearance")
  expect(nav.getByRole("link", { name: "Agents" }).getAttribute("href")).toBe("/settings/agents")
  expect(screen.queryByText("Log out")).toBeNull()
})

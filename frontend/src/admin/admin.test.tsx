// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest"
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { QueryClientProvider } from "@tanstack/react-query"
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router"
import { createNavigationClient } from "@/api/navigation"
import type { Session } from "@/api/client"
import { TeamDetail } from "./teams"
import { Users } from "./users"

const session: Session = {
  userId: "one",
  displayName: "Root",
  admin: true,
  teamsEnabled: true,
  local: false,
  teams: [],
  teamId: "",
  home: "/admin",
}
const createdAt = "2026-09-01T00:00:00Z"

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

async function start(path: string, data: unknown, component: () => React.JSX.Element) {
  vi.stubGlobal("scrollTo", vi.fn())
  vi.stubGlobal("matchMedia", () => ({ addEventListener: vi.fn(), removeEventListener: vi.fn() }))
  const fetch = vi.fn(async (url: string) => {
    if (url === "/_/api/v1/session") return Response.json(session)
    if (url === "/_/api/v1" + path) return Response.json(data)
    throw Error("Unexpected request to " + url)
  })
  vi.stubGlobal("fetch", fetch)
  const root = createRootRoute()
  const route = createRoute({ getParentRoute: () => root, path: "$", component })
  const router = createRouter({
    routeTree: root.addChildren([route]),
    history: createMemoryHistory({ initialEntries: [path] }),
  })
  render(
    <QueryClientProvider client={createNavigationClient(vi.fn())}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  await screen.findByRole("heading", { level: 1 })
  return fetch
}

it("keeps reset links off the current account and needs confirmation before the native POST", async () => {
  const root = {
    id: "one",
    displayName: "Root",
    email: "root@example.com",
    admin: true,
    disabled: false,
    createdAt,
    teams: 0,
  }
  const member = { ...root, id: "two", displayName: "Lee", email: "lee@example.com", admin: false }
  const fetch = await start("/admin/users", { users: [root, member] }, Users)
  expect(screen.queryByRole("button", { name: "Reset link for Root" })).toBeNull()
  expect(screen.queryByRole("button", { name: "Make link" })).toBeNull()
  // jsdom has no modal dialog implementation.
  const prototype = HTMLDialogElement.prototype
  const original = Object.getOwnPropertyDescriptor(prototype, "showModal")
  Object.defineProperty(prototype, "showModal", {
    configurable: true,
    value(this: HTMLDialogElement) {
      this.open = true
    },
  })
  try {
    fireEvent.click(screen.getByRole("button", { name: "Reset link for Lee" }))
    const dialog = within(screen.getByRole("dialog"))
    const form = dialog.getByRole("button", { name: "Make link" }).closest("form")
    expect(form?.method).toBe("post")
    expect(form?.getAttribute("action")).toBe("/admin/users/two/password-link")
    expect(fetch).toHaveBeenCalledTimes(2)
  } finally {
    if (original) Object.defineProperty(prototype, "showModal", original)
    else Reflect.deleteProperty(prototype, "showModal")
  }
})

it("prefills a pending team's recovery form and keeps invitations scoped to that team", async () => {
  const team = {
    id: "infra",
    name: "Infra",
    slug: "infra",
    installation: false,
    createdAt,
    state: "pending",
    members: 0,
    admins: 0,
    enabledAdmins: 0,
    published: 0,
    artifacts: 0,
  }
  const invite = {
    id: "inv",
    email: "new@example.com",
    createdAt,
    expiresAt: "2026-09-03T00:00:00Z",
    status: "active",
  }
  await start("/admin/teams/infra", { team, canIssue: true, validHours: 48, invite }, () => (
    <TeamDetail id="infra" />
  ))
  const form = screen.getByRole("button", { name: "Issue invitation" }).closest("form")
  expect(form?.getAttribute("action")).toBe("/admin/teams/infra/admin-invite")
  if (!form) throw Error("Missing recovery form")
  expect([...new FormData(form)]).toEqual([["email", invite.email]])
})

// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest"
import { cleanup, render, screen, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router"
import { TeamForms } from "./page"
import { RemovalForm } from "./removal"
import type { TeamSettings } from "./schema"

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

function show(component: () => React.JSX.Element) {
  vi.stubGlobal("scrollTo", vi.fn())
  const router = createRouter({
    routeTree: createRootRoute({ component }),
    history: createMemoryHistory({ initialEntries: ["/"] }),
  })
  render(<RouterProvider router={router} />)
  return userEvent.setup()
}

function formFor(control: HTMLElement) {
  const form = control.closest("form")
  if (!form) throw new Error("Missing native form")
  expect(form.method).toBe("post")
  return form
}

it("removes a member without deleting private artifacts unless explicitly selected", async () => {
  const user = show(() => (
    <RemovalForm
      data={{
        team: "Crew",
        slug: "crew",
        id: "mo",
        name: "Mo",
        email: "mo@example.com",
        private: 2,
      }}
    />
  ))
  const form = formFor(await screen.findByRole("button", { name: "Remove from team" }))
  expect(form.getAttribute("action")).toBe("/t/crew/settings/members/mo/remove")
  expect(new FormData(form).has("delete_private")).toBe(false)
  await user.click(screen.getByRole("checkbox", { name: /delete their 2 private artifacts/ }))
  expect(new FormData(form).get("delete_private")).toBe("yes")
})

it("keeps role changes behind confirmation and posts notification opt-out as an absent field", async () => {
  HTMLDialogElement.prototype.showModal = function () {
    this.open = true
  }
  const data: TeamSettings = {
    slug: "crew",
    name: "Crew",
    lastTeam: false,
    lastAdmin: true,
    notice: "",
    teamDefault: "private",
    override: "",
    choices: [],
    publishPush: true,
    hasDevices: true,
    admin: { site: "arto", validHours: 48, invites: [] },
    members: [
      {
        id: "mo",
        name: "Mo",
        role: "member",
        me: false,
        disabled: false,
        joinedAt: "2026-02-05T00:00:00Z",
        canPromote: true,
        canDemote: false,
        canRemove: true,
      },
    ],
  }
  const user = show(() => <TeamForms data={data} />)
  const toggle = await screen.findByRole("checkbox", { name: /Notify me/ })
  const form = formFor(toggle)
  expect(form.getAttribute("action")).toBe("/t/crew/settings/notifications")
  expect(new FormData(form).get("publish_push")).toBe("on")
  await user.click(toggle)
  expect(new FormData(form).has("publish_push")).toBe(false)
  expect(screen.queryByRole("button", { name: "Leave team" })).toBeNull()
  const change = screen.getByRole("button", { name: /Make admin.*Mo/ })
  expect(change.closest("form")).toBeNull()
  await user.click(change)
  const dialog = within(screen.getByRole("dialog"))
  const role = formFor(dialog.getByRole("button", { name: "Make admin" }))
  expect(role.getAttribute("action")).toBe("/t/crew/settings/members/mo/role")
  expect(new FormData(role).get("role")).toBe("admin")
})

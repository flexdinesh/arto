// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest"
import { cleanup, render, screen, waitFor, within, fireEvent, act } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { QueryClientProvider } from "@tanstack/react-query"
import { createMemoryHistory, createRouter, RouterProvider } from "@tanstack/react-router"
import { createNavigationClient } from "@/api/navigation"
import { routeTree } from "@/routeTree.gen"
import { parseSearch, stringifySearch } from "@/urls"
import type { Session } from "@/api/client"
import type { MediaImage, MediaView } from "./schema"

const one: MediaImage = {
  title: "First",
  id: "a".repeat(24),
  ext: "svg",
  alt: "A diagram",
  path: "/media/" + "a".repeat(24) + ".svg",
  width: 300,
  height: 200,
  createdAt: "2026-08-01T00:00:00Z",
}
const two: MediaImage = {
  ...one,
  title: "Second",
  id: "b".repeat(24),
  path: "/media/" + "b".repeat(24) + ".svg",
}
function start(home: string, initial: string) {
  const session: Session = {
    home,
    teamId: "team",
    userId: "owner",
    local: home === "/",
    teamsEnabled: home !== "/",
    teams: [],
    displayName: "Reader",
    admin: false,
  }
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }))
  vi.stubGlobal("scrollTo", vi.fn())
  HTMLDialogElement.prototype.showModal = function () {
    this.open = true
  }
  HTMLDialogElement.prototype.close = function () {
    this.open = false
  }
  HTMLElement.prototype.scrollIntoView = vi.fn()
  const requests: string[] = []
  vi.stubGlobal("fetch", async (path: string) => {
    requests.push(path)
    if (path.startsWith("/_/api/v1/session")) return Response.json(session)
    if (path === home + "_/api/v1/recent") return Response.json({ items: [] })
    const api = home + "_/api/v1/media"
    if (path === api || path === api + "?offset=1") {
      const offset = Number(path !== api)
      return Response.json({ items: [offset ? two : one], total: 2, limit: 1, offset })
    }
    for (const img of [one, two]) {
      if (path !== api + "/" + img.id) continue
      const first = img === one
      return Response.json({
        image: img,
        position: first ? 1 : 2,
        total: 2,
        offset: first ? 0 : 1,
        size: 2048,
        newer: first ? "" : one.id,
        older: first ? two.id : "",
        uses: [{ path: "/p/guide", title: "Guide", format: "page" }],
        useTotal: 1,
      } satisfies MediaView)
    }
    return new Response(null, { status: 404 })
  })
  const client = createNavigationClient(() => client.clear())
  const history = createMemoryHistory({ initialEntries: [home + initial] })
  const router = createRouter({
    routeTree,
    context: { queryClient: client },
    history,
    parseSearch,
    stringifySearch,
    defaultStaleReloadMode: "blocking",
    trailingSlash: "preserve",
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  )
  return { history, requests, user: userEvent.setup() }
}
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

it("keeps loaded team tiles under a single viewer history entry and restores the last tile", async () => {
  const { history, requests, user } = start("/t/notes/", "media")
  await user.click(await screen.findByRole("button", { name: "Next" }, { timeout: 4000 }))
  const second = await screen.findByRole("link", { name: "Second" })
  expect(second.getAttribute("href")).toBe("/t/notes/media/" + two.id + "/view")
  const row = second.closest("li")
  if (!row) throw new Error("Missing tile")
  vi.spyOn(row, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 0, 100, 100))
  fireEvent.scroll(window)
  await waitFor(() => expect(history.location.href).toBe("/t/notes/media?offset=1"))
  await user.click(second)
  const dialog = await screen.findByRole("dialog", { name: "Image viewer" })
  expect((await within(dialog).findByRole("link", { name: "Guide" })).getAttribute("href")).toBe(
    "/p/guide",
  )
  await user.keyboard("{ArrowLeft}")
  await within(dialog).findByRole("heading", { name: "First" })
  expect(history.location.href).toBe("/t/notes/media/" + one.id + "/view")
  await user.click(within(dialog).getByRole("button", { name: "Delete" }))
  const confirm = within(dialog).getByRole("dialog", { name: "Delete this image?" })
  const form = within(confirm).getByRole("button", { name: "Delete image" }).closest("form")
  expect(form?.method).toBe("post")
  expect(form?.getAttribute("action")).toBe("/t/notes/media/" + one.id + "/delete")
  await user.click(within(confirm).getByRole("button", { name: "Cancel" }))
  act(() => history.back())
  await waitFor(() => expect(dialog.isConnected).toBe(false))
  expect(history.location.href).toBe("/t/notes/media?offset=1")
  expect(document.activeElement).toBe(screen.getByRole("link", { name: "First" }))
  expect(requests.filter((path) => path.includes("/_/api/v1/media?offset=1"))).toHaveLength(1)
  await user.click(second)
  const reopened = await screen.findByRole("dialog", { name: "Image viewer" })
  fireEvent(reopened, new Event("cancel", { cancelable: true }))
  await waitFor(() => expect(reopened.isConnected).toBe(false))
  expect(document.activeElement).toBe(second)
})

it("closes a direct local viewer on Escape to its page and tile", async () => {
  const { history, user } = start("/", "media/" + two.id + "/view")
  await screen.findByRole("heading", { name: "Second" })
  expect(screen.queryByRole("dialog", { name: "Image viewer" })).toBeNull()
  await user.keyboard("{Escape}")
  const tile = await screen.findByRole("link", { name: "Second" })
  expect(history.location.href).toBe("/media?offset=1")
  expect(document.activeElement).toBe(tile)
})

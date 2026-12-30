// @vitest-environment jsdom
import type { ReactNode } from "react"
import { QueryClientProvider } from "@tanstack/react-query"
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { afterEach, expect, it, vi } from "vitest"
import { createNavigationClient } from "@/api/navigation"
import { NotificationsPage } from "."
import type { LocalNotifications, PushDevice, PushNotifications } from "./schema"

vi.mock("@/components/section", () => ({
  Section: ({ children }: { children: ReactNode }) => <main>{children}</main>,
}))

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

function start(settings: LocalNotifications | PushNotifications, post = vi.fn()) {
  const client = createNavigationClient(vi.fn())
  vi.stubGlobal("fetch", async (path: string, options: RequestInit) => {
    if (options.method === "POST") return post(path, options.body)
    if (path === "/_/api/v1/session")
      return Response.json({
        userId: "one",
        displayName: "Reader",
        admin: false,
        home: "/",
        local: settings.mode === "local",
        teamsEnabled: false,
        teams: [],
        teamId: "team",
      })
    if (path === "/_/api/v1/settings/notifications") return Response.json(settings)
    throw new Error(path)
  })
  render(
    <QueryClientProvider client={client}>
      <NotificationsPage />
    </QueryClientProvider>,
  )
}

function pushBrowser(permission: NotificationPermission) {
  const requestPermission = vi.fn(async (): Promise<NotificationPermission> => {
    browser.permission = "granted"
    return browser.permission
  })
  const browser = { permission, requestPermission }
  const json = { endpoint: "https://push.example/device", keys: { auth: "auth", p256dh: "key" } }
  const subscription = { ...json, toJSON: () => json, unsubscribe: vi.fn(async () => true) }
  const pushManager = {
    getSubscription: vi.fn().mockResolvedValue(subscription).mockResolvedValueOnce(null),
    subscribe: vi.fn(async () => subscription),
  }
  vi.stubGlobal("Notification", browser)
  vi.stubGlobal("PushManager", class {})
  vi.stubGlobal("navigator", {
    serviceWorker: { getRegistration: async () => ({}), ready: Promise.resolve({ pushManager }) },
  })
  return { requestPermission, pushManager, json, subscription }
}

const device: PushDevice = {
  id: "phone",
  current: true,
  label: "Phone",
  createdAt: "2026-01-01T12:00:00Z",
}

it("only prompts on a click and refreshes the device list after opt-in and turn-off", async () => {
  const { requestPermission, pushManager, json, subscription } = pushBrowser("default")
  const settings: PushNotifications = {
    mode: "push",
    devices: [],
    notice: "",
    publicKey: "AQI",
    siteName: "arto",
  }
  const post = vi.fn((path: string) => {
    if (path.endsWith("/subscription")) settings.devices = [device]
    if (path.endsWith("/delete")) settings.devices = []
    return new Response(null, { status: 204 })
  })
  start(settings, post)
  const turnOn = await screen.findByRole("button", { name: "Turn on notifications" })
  expect(requestPermission).not.toHaveBeenCalled()
  expect(pushManager.subscribe).not.toHaveBeenCalled()
  fireEvent.click(turnOn)
  expect(requestPermission).toHaveBeenCalledOnce()
  const test = await screen.findByRole("button", { name: "Send test notification" })
  expect(pushManager.subscribe).toHaveBeenCalledWith({
    userVisibleOnly: true,
    applicationServerKey: Uint8Array.of(1, 2),
  })
  expect(post).toHaveBeenCalledWith("/settings/notifications/subscription", JSON.stringify(json))
  expect(screen.getByRole("button", { name: "Remove Phone" })).toBeDefined()
  await waitFor(() => expect(test.hasAttribute("disabled")).toBe(false))
  fireEvent.click(test)
  await waitFor(() => expect(post).toHaveBeenCalledWith("/settings/notifications/test", undefined))
  const off = screen.getByRole("button", { name: "Turn off" })
  await waitFor(() => expect(off.hasAttribute("disabled")).toBe(false))
  fireEvent.click(off)
  await screen.findByRole("button", { name: "Turn on notifications" })
  expect(post).toHaveBeenCalledWith(
    "/settings/notifications/subscription/delete",
    JSON.stringify({ endpoint: json.endpoint }),
  )
  expect(subscription.unsubscribe).toHaveBeenCalledOnce()
  expect(screen.queryByRole("button", { name: "Remove Phone" })).toBeNull()
  expect(requestPermission).toHaveBeenCalledOnce()
})

it("does not subscribe when the user dismisses permission", async () => {
  const { requestPermission, pushManager } = pushBrowser("default")
  requestPermission.mockResolvedValueOnce("default")
  const post = vi.fn()
  start({ mode: "push", devices: [], notice: "", publicKey: "AQI", siteName: "arto" }, post)
  const enable = await screen.findByRole("button", { name: "Turn on notifications" })
  fireEvent.click(enable)
  await waitFor(() => expect(enable.hasAttribute("disabled")).toBe(false))
  expect(requestPermission).toHaveBeenCalledOnce()
  expect(pushManager.subscribe).not.toHaveBeenCalled()
  expect(post).not.toHaveBeenCalled()
})

it("keeps device removal behind confirmation when permission is blocked", async () => {
  const { requestPermission } = pushBrowser("denied")
  start({ mode: "push", devices: [device], notice: "", publicKey: "AQI", siteName: "arto" })
  const remove = await screen.findByRole("button", { name: "Remove Phone" })
  const confirmation = screen.getByRole("dialog", { hidden: true })
  if (!(confirmation instanceof HTMLDialogElement)) throw new Error("Expected a dialog")
  confirmation.showModal = () => {
    confirmation.open = true
  }
  expect(screen.queryByRole("dialog")).toBeNull()
  fireEvent.click(remove)
  const dialog = screen.getByRole("dialog")
  const form = within(dialog).getByRole("button", { name: "Remove device" }).closest("form")
  expect(form?.method).toBe("post")
  expect(form?.getAttribute("action")).toBe("/settings/notifications/devices/phone/remove")
  expect(screen.queryByRole("button", { name: "Turn on notifications" })).toBeNull()
  expect(requestPermission).not.toHaveBeenCalled()
})

it("a pending desktop request can be cancelled or rechecked without prompting again", async () => {
  const { requestPermission } = pushBrowser("default")
  const settings: LocalNotifications = {
    mode: "local",
    available: true,
    label: "Waiting",
    tone: "info",
    help: "",
    enable: false,
    disable: true,
    checkAgain: true,
  }
  start(settings)
  const off = await screen.findByRole("button", { name: "Turn off notifications" })
  expect(off.getAttribute("name")).toBe("action")
  expect(off.getAttribute("value")).toBe("disable")
  expect(off.closest("form")?.method).toBe("post")
  expect(screen.queryByRole("button", { name: "Turn on notifications" })).toBeNull()
  Object.assign(settings, {
    enable: true,
    disable: false,
    checkAgain: false,
    tone: "idle",
    label: "Off",
  })
  fireEvent.click(screen.getByRole("button", { name: "Check again" }))
  const on = await screen.findByRole("button", { name: "Turn on notifications" })
  expect(on.getAttribute("value")).toBe("enable")
  expect(requestPermission).not.toHaveBeenCalled()
})

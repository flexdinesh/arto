import { z } from "zod"
import { RequestError } from "@/api/client"

function needsInstall() {
  const ios =
    /iPad|iPhone|iPod/.test(navigator.userAgent) ||
    (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1)
  return (
    ios &&
    !window.matchMedia("(display-mode: standalone)").matches &&
    !("standalone" in navigator && navigator.standalone === true)
  )
}

// The deployed document registers the worker after load. A click can get here first.
async function pushManager() {
  if (!(await navigator.serviceWorker.getRegistration("/")))
    await navigator.serviceWorker.register("/sw.js", { scope: "/" })
  return (await navigator.serviceWorker.ready).pushManager
}

export async function currentState(current: boolean) {
  if (!("serviceWorker" in navigator && "PushManager" in window && "Notification" in window))
    return needsInstall() ? "install" : "unsupported"
  if (Notification.permission === "denied") return "blocked"
  if (!current || Notification.permission !== "granted") return "off"
  const manager = await pushManager()
  return (await manager.getSubscription()) ? "on" : "off"
}

function keyBytes(key: string) {
  const base64 = key.replace(/-/g, "+").replace(/_/g, "/")
  return Uint8Array.from(atob(base64), (c) => c.charCodeAt(0))
}

export class PushError extends Error {}

async function post(path: string, body?: PushSubscriptionJSON) {
  const response = await fetch("/settings/notifications/" + path, {
    method: "POST",
    credentials: "same-origin",
    mode: "same-origin",
    cache: "no-store",
    redirect: "error",
    headers: body && { "Content-Type": "application/json" },
    body: body && JSON.stringify(body),
  })
  if (response.status === 204) return
  if (response.status === 401) throw new RequestError(401)
  const failure = z.object({ error: z.string() }).parse(await response.json())
  throw new PushError(failure.error)
}

// Begin the permission request in the click handler, before Query schedules its mutation.
export type PushAction = "disable" | "test" | { permission: Promise<NotificationPermission> }

export async function updatePush(action: PushAction, key: string) {
  if (action === "test") {
    await post("test")
    return "Test notification sent. It can take a few seconds to arrive."
  }
  if (action === "disable") {
    const manager = await pushManager()
    const subscription = await manager.getSubscription()
    if (subscription) {
      await post("subscription/delete", { endpoint: subscription.endpoint })
      await subscription.unsubscribe()
    }
    return "Notifications are off for this device."
  }
  if ((await action.permission) !== "granted") return ""
  const manager = await pushManager()
  const subscription =
    (await manager.getSubscription()) ??
    (await manager.subscribe({ userVisibleOnly: true, applicationServerKey: keyBytes(key) }))
  const { endpoint, keys } = subscription.toJSON()
  await post("subscription", { endpoint, keys })
  return "Notifications are on for this device."
}

import { z } from "zod"
import type { components } from "@/api/generated"

type Schema = components["schemas"]
export type LocalNotifications = Schema["LocalNotifications"]
export type PushNotifications = Schema["PushNotifications"]
export type PushDevice = Schema["PushDevice"]

const device = z.strictObject({
  id: z.string().regex(/^[a-z0-9]+$/),
  label: z.string(),
  current: z.boolean(),
  createdAt: z.iso.datetime({ offset: true }),
  lastSuccessAt: z.iso.datetime({ offset: true }).optional(),
})

export const notificationSettings = z.discriminatedUnion("mode", [
  z.strictObject({
    mode: z.literal("local"),
    available: z.boolean(),
    label: z.string(),
    tone: z.enum(["", "ok", "idle", "info", "bad"]),
    help: z.string(),
    enable: z.boolean(),
    disable: z.boolean(),
    checkAgain: z.boolean(),
  }),
  z.strictObject({
    mode: z.literal("push"),
    siteName: z.string(),
    publicKey: z.string(),
    notice: z.string(),
    devices: z.array(device),
  }),
]) satisfies z.ZodType<Schema["NotificationSettings"]>

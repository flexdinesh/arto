import { z } from "zod"
import type { components } from "@/api/generated"

type Schema = components["schemas"]
export type TeamSettings = Schema["TeamSettings"]
export type TeamMember = Schema["TeamSettingsMember"]
export type TeamRemoval = Schema["TeamRemoval"]

const text = z.string()
const flag = z.boolean()
const role = z.enum(["admin", "member"])
const date = z.iso.datetime({ offset: true })
const id = text.regex(/^[a-z0-9]+$/)
const slug = text.regex(/^[a-z0-9-]+$/)

export const teamSettings = z.object({
  name: text,
  slug,
  notice: text,
  members: z.array(
    z.object({
      name: text,
      role,
      me: flag,
      disabled: flag,
      joinedAt: date,
      id: id.optional(),
      email: text.optional(),
      canPromote: flag,
      canDemote: flag,
      canRemove: flag,
    }),
  ),
  admin: z
    .object({
      site: text,
      validHours: z.number().int().positive(),
      invites: z.array(z.object({ id, email: text, role, expiresAt: date, active: flag })),
    })
    .optional(),
  lastAdmin: flag,
  lastTeam: flag,
  teamDefault: z.enum(["private", "team"]),
  override: z.enum(["", "private", "team", "link"]),
  choices: z.array(z.object({ value: text, label: text, hint: text })),
  publishPush: flag,
  hasDevices: flag,
}) satisfies z.ZodType<TeamSettings>

export const teamRemoval = z.object({
  team: text,
  slug,
  id,
  name: text,
  email: text,
  private: z.number().int().nonnegative(),
}) satisfies z.ZodType<TeamRemoval>

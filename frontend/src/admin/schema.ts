import { z } from "zod"
import type { components } from "@/api/generated"

type Schema = components["schemas"]
export const id = z.string().regex(/^[a-z0-9]{1,64}$/)
const count = z.number().int().nonnegative()
const timestamp = z.iso.datetime({ offset: true })
const status = z.enum(["active", "expired", "revoked", "used"])
const validHours = count.positive()
const invite = z.object({
  id,
  email: z.string(),
  status,
  createdAt: timestamp,
  expiresAt: timestamp,
}) satisfies z.ZodType<Schema["AdminInvite"]>
const team = z.object({
  id,
  name: z.string(),
  slug: z.string(),
  state: z.enum(["active", "pending"]),
  installation: z.boolean(),
  members: count,
  admins: count,
  enabledAdmins: count,
  published: count,
  artifacts: count,
  createdAt: timestamp,
  inviteStatus: status.optional(),
}) satisfies z.ZodType<Schema["AdminTeamRow"]>

export type Team = Schema["AdminTeamRow"]
export type Invite = Schema["AdminInvite"]
export type User = Schema["AdminUser"]

export const overview = z.object({
  members: count,
  admins: count,
  active7d: count,
  disabled: count,
  activeInvites: count.optional(),
  published: count,
  posts: count,
  images: count,
  storage: z.string(),
  teamTotal: count,
  teams: z.array(team),
}) satisfies z.ZodType<Schema["AdminOverview"]>

export const users = z.object({
  users: z.array(
    z.object({
      id,
      displayName: z.string(),
      email: z.string(),
      admin: z.boolean(),
      disabled: z.boolean(),
      createdAt: timestamp,
      lastSeenAt: timestamp.optional(),
      teams: count.optional(),
    }),
  ),
}) satisfies z.ZodType<Schema["AdminUsers"]>

export const invites = z.object({
  teamName: z.string(),
  validHours,
  invites: z.array(invite),
}) satisfies z.ZodType<Schema["AdminInvites"]>

export const teams = z.object({ teams: z.array(team), validHours }) satisfies z.ZodType<
  Schema["AdminTeams"]
>

export const detail = z.object({
  team,
  validHours,
  canIssue: z.boolean(),
  invite: invite.optional(),
}) satisfies z.ZodType<Schema["AdminTeam"]>

export const settings = z.object({ passwordSignup: z.boolean() }) satisfies z.ZodType<
  Schema["AdminSettings"]
>

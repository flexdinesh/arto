import { z } from "zod"
import { responses } from "@/api/client"
import type { components } from "@/api/generated"
import { newGroupSearch } from "./search"

type Schema = components["schemas"]
const text = z.string()
const count = z.number().int().nonnegative()
const path = text.regex(/^\/(?!\/)[^\r\n\t\\]*$/)
const groupPath = text.regex(/^\/[cs]\/[a-z0-9]+$/)
const summary = {
  title: text,
  path: groupPath,
  creator: text,
  updatedAt: z.iso.datetime({ offset: true }),
  visibility: z.enum(["private", "team", "link"]),
  count,
}
const common = { kind: newGroupSearch.shape.kind, back: path, backLabel: text }
export const librarySchema = z.object({
  items: z.array(
    z.object({
      ...summary,
      inside: text,
      preview: z.array(z.object({ title: text, format: text })),
    }),
  ),
  total: count,
  offset: count,
  limit: count.positive(),
}) satisfies z.ZodType<Schema["GroupLibrary"]>
export const formSchema = z.object({ ...common, artifact: text }) satisfies z.ZodType<
  Schema["GroupForm"]
>
export const pageSchema = z.object({
  ...summary,
  ...common,
  description: text,
  version: count.positive(),
  canCurate: z.boolean(),
  canShare: z.boolean(),
  canDelete: z.boolean(),
  home: responses.session.shape.home,
  mode: z.enum(["", "add", "edit", "access"]),
  sort: z.enum(["updated", "title", "created", "published"]),
  from: text,
  query: text,
  previous: path.or(z.literal("")),
  next: path.or(z.literal("")),
  items: responses.library.shape.items,
}) satisfies z.ZodType<Schema["GroupPage"]>
export const redirectSchema = z.object({ redirect: path, version: z.number().int().nonnegative() }) satisfies z.ZodType<
  Schema["GroupRedirect"]
>
export type Page = Schema["GroupPage"]
export type GroupForm = Schema["GroupForm"]
export type GroupLibrary = Schema["GroupLibrary"]

import { z } from "zod"
import { filters } from "@/urls"

const from = z.string().optional().catch(undefined)
export const newGroupSearch = z.object({
  kind: z.enum(["series", "collection"]),
  artifact: z.string().optional(),
  group: z.string().optional(),
  from,
})
export const groupSearch = z.object({
  mode: z.enum(["add", "edit", "access"]).optional().catch(undefined),
  q: z.string().optional(),
  offset: filters.shape.offset,
  sort: filters.shape.sort,
  from,
})
export type NewGroupSearch = z.infer<typeof newGroupSearch>
export type GroupSearch = z.infer<typeof groupSearch>

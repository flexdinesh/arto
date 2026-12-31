import { z } from "zod"

export function parseSearch(raw: string) {
  const params = new URLSearchParams(raw)
  return Object.fromEntries(
    Array.from(new Set(params.keys()), (key): [string, string | string[] | null] => [
      key,
      key === "type"
        ? [...new Set(params.getAll(key).filter(Boolean))]
        : key === "from" && params.getAll(key).length > 1
          ? params.getAll(key)
          : params.get(key),
    ]),
  )
}

export function stringifySearch(search: Record<string, unknown>) {
  const params = new URLSearchParams()
  for (const [key, value] of Object.entries(search)) {
    for (const item of Array.isArray(value) ? value : [value]) {
      if (typeof item === "string" && item) params.append(key, item)
    }
  }
  params.sort()
  return params.size ? "?" + params.toString() : ""
}

export const filters = z.object({
  show: z.enum(["series", "collections"]).optional().catch(undefined),
  q: z.string().trim().optional(),
  type: z.array(z.string()).optional(),
  scope: z.literal("mine").optional().catch(undefined),
  sort: z.enum(["title", "created", "published"]).optional().catch(undefined),
  view: z.literal("grid").optional().catch(undefined),
  offset: z.string().regex(/^\d+$/).optional().catch(undefined),
  status: z.enum(["draft", "published"]).optional().catch(undefined),
  visibility: z.enum(["team", "private", "link"]).optional().catch(undefined),
  archived: z.enum(["include", "only"]).optional().catch(undefined),
  origin: z.literal("search").optional().catch(undefined),
})
export type Filters = z.infer<typeof filters>
export const searchFilters = filters.pick({
  q: true,
  type: true,
  scope: true,
  status: true,
  visibility: true,
  archived: true,
})
export type SearchFilters = z.infer<typeof searchFilters>
// Keep file cursors as strings. Go validates each cursor against the original.
export const position = z.object({
  file_version: z.string().optional(),
  line: z.string().optional(),
  offset: z.string().optional(),
  end: z.string().optional(),
  back: z.string().optional(),
  tail: z.string().optional(),
})
// What a design preview shows. js/design-viewer.js owns the values.
export const designView = z.object({
  screen: z.string().optional(),
  option: z.string().optional(),
  width: z.string().optional(),
  theme: z.string().optional(),
  compare: z.string().optional(),
})
export type DesignView = z.infer<typeof designView>
export const reading = position.extend({
  ...designView.shape,
  group: z.string().optional(),
  from: z.union([z.string(), z.array(z.string())]).optional(),
  type: filters.shape.type,
  sort: filters.shape.sort,
  focus: z.literal("1").optional().catch(undefined),
  panel: z.enum(["about", "none", "details", "revisions", "contents"]).optional().catch(undefined),
  view: z.enum(["source", "html"]).optional().catch(undefined),
  json_view: z.literal("original").optional().catch(undefined),
  csv_view: z.literal("source").optional().catch(undefined),
})
export type Reading = z.infer<typeof reading>

export function originFilters({ from, type }: Reading) {
  const query = Array.isArray(from) ? from.join("&") : from
  const parsed = filters.parse({ type, ...parseSearch(query ?? "") })
  return parsed.type?.every(hasReader) === false
    ? { ...parsed, type: undefined }
    : parsed
}
export function hasReader(format: string) {
  return [
    "page",
    "markdown",
    "html",
    "design",
    "slides",
    "mermaid",
    "image",
    "txt",
    "log",
    "json",
    "csv",
  ].includes(format)
}

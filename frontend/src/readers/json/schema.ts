import { z } from "zod"

const index = z.int().nonnegative()
const cursor = z.object({ offset: index, index })
export const row = z.object({
  kind: z.enum(["object", "array", "number", "string", "boolean", "null"]),
  index,
  entry: index,
  start: index,
  end: index,
  count: index.optional(),
  key: z.string().max(2048).optional(),
  keyStart: index.optional(),
  keyEnd: index.optional(),
  keyContinues: z.boolean().optional(),
  preview: z.string().max(2048).optional(),
  continues: z.boolean().optional(),
})
export type Row = z.infer<typeof row>
export type Cursor = z.infer<typeof cursor>

// readJSONPreview supplies only the bounded first page, including the root
// span for scalar files. Later pages come from the same version via ranges.
export const jsonInfo = z
  .object({
    format: z.literal("json"),
    name: z.string(),
    sizeBytes: index.positive(),
    lines: index,
    depth: index.max(256),
    originalUrl: z.string().regex(/^\/_\/files\/[\w-]+\/[1-9]\d*\/original$/),
    pageUrl: z.string().regex(/^\/_\/files\/[\w-]+\/[1-9]\d*\/page$/),
    workerUrl: z.string().regex(/^\/static\/js\/json-worker\.js\?v=[a-f0-9]+$/),
    initial: z.object({ root: row, rows: z.array(row).max(24), next: cursor.optional() }),
  })
  .refine((file) => file.originalUrl === file.pageUrl.slice(0, -4) + "original")
export type JSONInfo = z.infer<typeof jsonInfo>

const children = z.object({ rows: z.array(row).max(200), next: cursor.optional() })
export const branches = children.extend({
  groups: z.array(children.extend({ parentStart: index })).max(2000),
})
const match = z.object({ ordinal: index, offset: index, path: z.array(row).min(1).max(257) })
export const matches = z.object({ count: index, matches: z.array(match).max(17) })
export const representation = z.object({
  text: z.string(),
  withinToken: z.boolean().optional(),
  next: z
    .object({
      offset: index,
      depth: index,
      previous: index,
      quoted: z.boolean(),
      escaped: z.boolean(),
      bare: z.boolean(),
    })
    .optional(),
})
export type ViewCursor = z.infer<typeof representation>["next"]

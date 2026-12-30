import { z } from "zod"

const count = z.int().nonnegative()

export const textInfo = z
  .object({
    format: z.enum(["txt", "log"]),
    name: z.string(),
    sizeBytes: count,
    lines: count,
    originalUrl: z.string().regex(/^\/_\/files\/[a-zA-Z0-9_-]+\/[1-9]\d*\/original$/),
    pageUrl: z.string(),
    levelsUrl: z.string(),
    workerUrl: z.string().regex(/^\/static\/js\/file-worker\.js\?v=[a-f0-9]+$/),
    logCounts: z.array(count).length(7).optional(),
  })
  .refine((file) => {
    const root = file.originalUrl.slice(0, -"original".length)
    return (
      file.pageUrl === root + "page" &&
      file.levelsUrl === (file.format === "log" ? root + "levels" : "")
    )
  })

export type TextInfo = z.infer<typeof textInfo>

const cursor = z.object({
  offset: count,
  line: count.optional(),
  back: count.optional(),
  end: count.optional(),
  from: count.optional(),
  through: count.optional(),
})
export const page = z.object({
  rows: z
    .array(
      z.object({
        line: z.int().positive(),
        offset: count,
        text: z.string().max(4096),
        level: count.max(6),
        continued: z.boolean(),
        partial: z.boolean().optional(),
      }),
    )
    .max(96),
  previous: cursor.optional(),
  next: cursor.optional(),
  continues: z.boolean().optional(),
  starts_inside_line: z.boolean().optional(),
})
export type Page = z.infer<typeof page>
export type Row = Page["rows"][number]
export const bounds = z.object({ start: count, end: count })
export const filtered = z.object({ count, lines: z.array(z.int().positive()).max(12) })
const match = z.object({
  ordinal: z.int().positive(),
  line: z.int().positive(),
  offset: count,
  lineOffset: count,
  length: z.int().positive(),
})
export type Match = z.infer<typeof match>
export const found = z.object({
  count,
  first: match.optional(),
  last: match.optional(),
  matches: z.array(match).max(129),
})
export type Found = z.infer<typeof found>

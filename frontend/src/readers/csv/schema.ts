import { z } from "zod"

export const rowWindow = 32
export const columnWindow = 12
export const count = z.int().nonnegative()
export const preview = z.object({ text: z.string(), more: z.boolean() })
const cells = z
  .array(preview.extend({ pending: z.boolean().optional() }).nullable())
  .max(columnWindow)
export const sheet = z.object({
  total: count,
  matched: count,
  columns: count.positive(),
  hasHeader: z.boolean(),
  columnStart: count,
  rowStart: count,
  headers: cells.nullable(),
  rows: z.array(z.object({ record: count.positive(), cells })).max(rowWindow),
})
export type Page = z.infer<typeof sheet>

export const csvInfo = z
  .object({
    format: z.literal("csv"),
    name: z.string(),
    sizeBytes: z.int().positive(),
    lines: count,
    originalUrl: z.string().regex(/^\/_\/files\/[\w-]+\/[1-9]\d*\/original$/),
    pageUrl: z.string().regex(/^\/_\/files\/[\w-]+\/[1-9]\d*\/page$/),
    workerUrl: z.string().regex(/^\/static\/js\/csv-worker\.js\?v=[a-f0-9]+$/),
    hasHeader: z.boolean(),
    raggedRecords: count,
    formulaCells: count,
    sheet,
  })
  .refine((file) => file.hasHeader === file.sheet.hasHeader)
  .refine((file) => file.pageUrl === file.originalUrl.slice(0, -"original".length) + "page")
export type CSVInfo = z.infer<typeof csvInfo>
